package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering pending authorizations and verifying
// signed authorization replies.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidKey         = errors.New("invalid signing key")
	ErrUnknownSigningKey  = errors.New("unknown signing key")
	ErrStateExists        = errors.New("authorization state already exists")
	ErrStateUnknown       = errors.New("authorization state unknown")
	ErrStateUsed          = errors.New("authorization state already used")
	ErrPendingBudget      = errors.New("pending authorization budget exhausted")
	ErrBadRequest         = errors.New("malformed callback request")
	ErrPlainParamsMixed   = errors.New("plain authorization parameters mixed with signed reply")
	ErrBadReply           = errors.New("malformed signed reply")
	ErrAlgorithmRejected  = errors.New("signing algorithm rejected")
	ErrBadSignature       = errors.New("bad reply signature")
	ErrIssuerMismatch     = errors.New("issuer mismatch")
	ErrAudienceMismatch   = errors.New("audience mismatch")
	ErrStateMismatch      = errors.New("state mismatch")
	ErrNonceMismatch      = errors.New("nonce mismatch")
	ErrReplyNotYetValid   = errors.New("reply not yet valid")
	ErrReplyExpired       = errors.New("reply expired")
	ErrReplyWindowTooLong = errors.New("reply validity window too long")
	ErrReplyReplay        = replayError("signed reply replay")
	ErrUnknownCode        = errors.New("unknown authorization code")
	ErrCodeConsumed       = errors.New("authorization code already consumed")
	ErrBadSnapshot        = errors.New("malformed reply verifier snapshot")
)

// replayError is the fixed error returned once a pending authorization has
// already been used. It intentionally also satisfies ErrStateUnknown: a
// concurrent loser that looked up the same state after the winner committed
// observes both that the state is no longer pending and that the reply is a
// replay.
type replayError string

func (e replayError) Error() string { return string(e) }

func (e replayError) Is(target error) bool {
	return target == ErrReplyReplay || target == ErrStateUnknown
}

// JarmConfig carries the expected issuer, audience, reply validity window and
// the bound on pending authorizations. A non-positive bound means unlimited.
type JarmConfig struct {
	Issuer     string
	Audience   string
	MaxAge     time.Duration
	MaxPending int
}

// PendingAuthorization is one authorization request waiting for its signed
// reply callback.
type PendingAuthorization struct {
	State     string
	Nonce     string
	CreatedAt time.Time
	Used      bool
	Abandoned bool
}

// AuthGrant is the result of a verified signed reply.
type AuthGrant struct {
	Code      string
	Issuer    string
	Subject   string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// TokenSet is the result of exchanging a one-time authorization code.
type TokenSet struct {
	Subject  string
	Issuer   string
	IssuedAt time.Time
}

// JarmStats reports verifier occupancy and accounting.
type JarmStats struct {
	SigningKeys     int
	Pending         int
	ConsumedReplies int
	ConsumedCodes   int
	Rejections      int
}

type codeRecord struct {
	token    TokenSet
	consumed bool
}

// JarmReplyVerifier owns signing keys, pending authorizations, consumed reply
// identifiers and one-time authorization codes.
type JarmReplyVerifier struct {
	cfg JarmConfig
	now time.Time

	mu             sync.Mutex
	keys           map[string][]byte
	authorizations map[string]PendingAuthorization
	consumedJTIs   map[string]struct{}
	codes          map[string]codeRecord
	rejections     int
}

// NewJarmReplyVerifier builds an empty verifier with the given config.
func NewJarmReplyVerifier(cfg JarmConfig) *JarmReplyVerifier {
	return &JarmReplyVerifier{
		cfg:            cfg,
		now:            time.Now(),
		keys:           make(map[string][]byte),
		authorizations: make(map[string]PendingAuthorization),
		consumedJTIs:   make(map[string]struct{}),
		codes:          make(map[string]codeRecord),
	}
}

// Config returns the expectations the verifier was built with.
func (v *JarmReplyVerifier) Config() JarmConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// SetNow moves the module clock used for reply validity checks.
func (v *JarmReplyVerifier) SetNow(now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = now
}

// RegisterSigningKey adds or atomically replaces one signing key.
func (v *JarmReplyVerifier) RegisterSigningKey(keyID, secret string) error {
	if strings.TrimSpace(keyID) == "" || len(secret) < 16 {
		return ErrInvalidKey
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	v.keys[keyID] = []byte(secret)
	return nil
}

// RevokeSigningKey removes one signing key.
func (v *JarmReplyVerifier) RevokeSigningKey(keyID string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	if _, ok := v.keys[keyID]; !ok {
		return ErrUnknownSigningKey
	}
	delete(v.keys, keyID)
	return nil
}

// BeginAuthorization records one pending authorization request.
func (v *JarmReplyVerifier) BeginAuthorization(state, nonce string) (PendingAuthorization, error) {
	if isBlank(state) || isBlank(nonce) {
		return PendingAuthorization{}, ErrInvalidRequest
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	if _, ok := v.authorizations[state]; ok {
		return PendingAuthorization{}, ErrStateExists
	}
	if v.cfg.MaxPending > 0 && v.pendingLocked() >= v.cfg.MaxPending {
		return PendingAuthorization{}, ErrPendingBudget
	}
	pending := PendingAuthorization{
		State:     state,
		Nonce:     nonce,
		CreatedAt: v.now,
	}
	v.authorizations[state] = pending
	return pending, nil
}

// AbandonAuthorization releases one pending authorization.
func (v *JarmReplyVerifier) AbandonAuthorization(state string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	pending, ok := v.authorizations[state]
	if !ok {
		return ErrStateUnknown
	}
	if pending.Used {
		return ErrStateUsed
	}
	if pending.Abandoned {
		return nil
	}
	pending.Abandoned = true
	v.authorizations[state] = pending
	return nil
}

// LookupAuthorization returns one pending authorization.
func (v *JarmReplyVerifier) LookupAuthorization(state string) (PendingAuthorization, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	pending, ok := v.authorizations[state]
	return pending, ok
}

// HandleCallback verifies one signed reply callback and returns an
// authorization code.
func (v *JarmReplyVerifier) HandleCallback(rawQuery string) (AuthGrant, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()

	grant, err := v.handleCallbackLocked(rawQuery)
	if err != nil {
		v.rejections++
	}
	return grant, err
}

func (v *JarmReplyVerifier) handleCallbackLocked(rawQuery string) (AuthGrant, error) {
	query, state, err := parseCallbackQuery(rawQuery)
	if err != nil {
		return AuthGrant{}, err
	}
	reply := query["reply"][0]

	parts, header, payload, signature, err := parseCompactReply(reply)
	if err != nil {
		return AuthGrant{}, err
	}
	if header.Alg != "HS256" {
		return AuthGrant{}, ErrAlgorithmRejected
	}
	if isBlank(header.Kid) {
		return AuthGrant{}, ErrUnknownSigningKey
	}
	secret, ok := v.keys[header.Kid]
	if !ok {
		return AuthGrant{}, ErrUnknownSigningKey
	}

	// The signing input is exactly header + "." + payload. Compare the MAC
	// in constant time before inspecting any state-changing data.
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(mac.Sum(nil), signature) {
		return AuthGrant{}, ErrBadSignature
	}

	claims, err := parseClaims(payload)
	if err != nil {
		return AuthGrant{}, err
	}
	if claims.state != state {
		return AuthGrant{}, ErrStateMismatch
	}

	pending, ok := v.authorizations[state]
	if !ok {
		return AuthGrant{}, ErrStateUnknown
	}
	if pending.Used {
		return AuthGrant{}, ErrReplyReplay
	}
	if pending.Abandoned {
		return AuthGrant{}, ErrStateUnknown
	}
	if pending.State != claims.state {
		return AuthGrant{}, ErrStateMismatch
	}
	if pending.Nonce != claims.nonce {
		return AuthGrant{}, ErrNonceMismatch
	}
	if _, replayed := v.consumedJTIs[claims.jti]; replayed {
		return AuthGrant{}, ErrReplyReplay
	}

	if err := v.validateClaimsLocked(claims); err != nil {
		return AuthGrant{}, err
	}

	code, err := v.newCodeLocked()
	if err != nil {
		return AuthGrant{}, err
	}

	pending.Used = true
	v.authorizations[state] = pending
	v.consumedJTIs[claims.jti] = struct{}{}
	v.codes[code] = codeRecord{token: TokenSet{
		Subject:  claims.subject,
		Issuer:   claims.issuer,
		IssuedAt: claims.issuedAt,
	}}

	return AuthGrant{
		Code:      code,
		Issuer:    claims.issuer,
		Subject:   claims.subject,
		IssuedAt:  claims.issuedAt,
		ExpiresAt: claims.expiresAt,
	}, nil
}

// ConsumeCode exchanges one authorization code for a token set exactly once.
func (v *JarmReplyVerifier) ConsumeCode(code string) (TokenSet, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	record, ok := v.codes[code]
	if !ok {
		return TokenSet{}, ErrUnknownCode
	}
	if record.consumed {
		return TokenSet{}, ErrCodeConsumed
	}
	record.consumed = true
	v.codes[code] = record
	return record.token, nil
}

// Stats reports pending authorizations, consumed replies and rejections.
func (v *JarmReplyVerifier) Stats() JarmStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()
	return JarmStats{
		SigningKeys:     len(v.keys),
		Pending:         v.pendingLocked(),
		ConsumedReplies: len(v.consumedJTIs),
		ConsumedCodes:   v.consumedCodesLocked(),
		Rejections:      v.rejections,
	}
}

type snapshotAuthorization struct {
	State     string    `json:"state"`
	Nonce     string    `json:"nonce"`
	CreatedAt time.Time `json:"created_at"`
	Used      bool      `json:"used"`
	Abandoned bool      `json:"abandoned"`
}

type snapshotCode struct {
	Code     string    `json:"code"`
	Subject  string    `json:"subject"`
	Issuer   string    `json:"issuer"`
	IssuedAt time.Time `json:"issued_at"`
	Consumed bool      `json:"consumed"`
}

type verifierSnapshot struct {
	Format          string                  `json:"format"`
	Version         int                     `json:"version"`
	Config          JarmConfig              `json:"config"`
	Authorizations  []snapshotAuthorization `json:"authorizations"`
	ConsumedReplies []string                `json:"consumed_replies"`
	Codes           []snapshotCode          `json:"codes"`
	Rejections      int                     `json:"rejections"`
}

const (
	verifierSnapshotFormat  = "gsb/jarm-reply-verifier"
	verifierSnapshotVersion = 1
)

// Snapshot exports pending authorizations, consumed identifiers and codes.
// Signing keys are deliberately omitted and must be registered again after a
// restore.
func (v *JarmReplyVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureLocked()

	snapshot := verifierSnapshot{
		Format:     verifierSnapshotFormat,
		Version:    verifierSnapshotVersion,
		Config:     v.cfg,
		Rejections: v.rejections,
	}

	states := make([]string, 0, len(v.authorizations))
	for state := range v.authorizations {
		states = append(states, state)
	}
	sort.Strings(states)
	for _, state := range states {
		pending := v.authorizations[state]
		snapshot.Authorizations = append(snapshot.Authorizations, snapshotAuthorization{
			State:     pending.State,
			Nonce:     pending.Nonce,
			CreatedAt: pending.CreatedAt,
			Used:      pending.Used,
			Abandoned: pending.Abandoned,
		})
	}

	for jti := range v.consumedJTIs {
		snapshot.ConsumedReplies = append(snapshot.ConsumedReplies, jti)
	}
	sort.Strings(snapshot.ConsumedReplies)

	codes := make([]string, 0, len(v.codes))
	for code := range v.codes {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		record := v.codes[code]
		snapshot.Codes = append(snapshot.Codes, snapshotCode{
			Code:     code,
			Subject:  record.token.Subject,
			Issuer:   record.token.Issuer,
			IssuedAt: record.token.IssuedAt,
			Consumed: record.consumed,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole verifier state from a snapshot.
func (v *JarmReplyVerifier) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot verifierSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != verifierSnapshotFormat || snapshot.Version != verifierSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Rejections < 0 {
		return ErrBadSnapshot
	}

	authorizations := make(map[string]PendingAuthorization, len(snapshot.Authorizations))
	pendingCount := 0
	for _, item := range snapshot.Authorizations {
		if isBlank(item.State) || isBlank(item.Nonce) {
			return ErrBadSnapshot
		}
		if item.Used && item.Abandoned {
			return ErrBadSnapshot
		}
		if _, exists := authorizations[item.State]; exists {
			return ErrBadSnapshot
		}
		pending := PendingAuthorization{
			State:     item.State,
			Nonce:     item.Nonce,
			CreatedAt: item.CreatedAt,
			Used:      item.Used,
			Abandoned: item.Abandoned,
		}
		authorizations[item.State] = pending
		if !pending.Used && !pending.Abandoned {
			pendingCount++
		}
	}
	if snapshot.Config.MaxPending > 0 && pendingCount > snapshot.Config.MaxPending {
		return ErrBadSnapshot
	}

	consumedJTIs := make(map[string]struct{}, len(snapshot.ConsumedReplies))
	for _, jti := range snapshot.ConsumedReplies {
		if isBlank(jti) {
			return ErrBadSnapshot
		}
		if _, exists := consumedJTIs[jti]; exists {
			return ErrBadSnapshot
		}
		consumedJTIs[jti] = struct{}{}
	}

	codes := make(map[string]codeRecord, len(snapshot.Codes))
	for _, item := range snapshot.Codes {
		if isBlank(item.Code) || isBlank(item.Subject) || isBlank(item.Issuer) {
			return ErrBadSnapshot
		}
		if _, exists := codes[item.Code]; exists {
			return ErrBadSnapshot
		}
		codes[item.Code] = codeRecord{
			token: TokenSet{
				Subject:  item.Subject,
				Issuer:   item.Issuer,
				IssuedAt: item.IssuedAt,
			},
			consumed: item.Consumed,
		}
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.cfg = snapshot.Config
	v.keys = make(map[string][]byte)
	v.authorizations = authorizations
	v.consumedJTIs = consumedJTIs
	v.codes = codes
	v.rejections = snapshot.Rejections
	return nil
}

func (v *JarmReplyVerifier) ensureLocked() {
	if v.keys == nil {
		v.keys = make(map[string][]byte)
	}
	if v.authorizations == nil {
		v.authorizations = make(map[string]PendingAuthorization)
	}
	if v.consumedJTIs == nil {
		v.consumedJTIs = make(map[string]struct{})
	}
	if v.codes == nil {
		v.codes = make(map[string]codeRecord)
	}
}

func (v *JarmReplyVerifier) pendingLocked() int {
	count := 0
	for _, pending := range v.authorizations {
		if !pending.Used && !pending.Abandoned {
			count++
		}
	}
	return count
}

func (v *JarmReplyVerifier) consumedCodesLocked() int {
	count := 0
	for _, record := range v.codes {
		if record.consumed {
			count++
		}
	}
	return count
}

func (v *JarmReplyVerifier) newCodeLocked() (string, error) {
	var raw [32]byte
	for {
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		code := base64.RawURLEncoding.EncodeToString(raw[:])
		if _, exists := v.codes[code]; !exists {
			return code, nil
		}
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func parseCallbackQuery(rawQuery string) (url.Values, string, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, "", ErrBadRequest
	}
	if hasPlainCallbackParams(query) {
		return nil, "", ErrPlainParamsMixed
	}
	for key := range query {
		if key != "reply" && key != "state" {
			return nil, "", ErrBadRequest
		}
	}
	replies, hasReply := query["reply"]
	states, hasState := query["state"]
	if !hasReply || !hasState || len(replies) != 1 || len(states) != 1 {
		return nil, "", ErrBadRequest
	}
	if isBlank(replies[0]) {
		return nil, "", ErrBadReply
	}
	if isBlank(states[0]) {
		return nil, "", ErrBadRequest
	}
	return query, states[0], nil
}

func hasPlainCallbackParams(query url.Values) bool {
	for _, key := range []string{
		"code",
		"auth_code",
		"authorization_code",
		"plain_code",
		"token",
		"plain_token",
		"access_token",
		"refresh_token",
		"id_token",
		"error",
		"error_code",
		"error_description",
		"error_uri",
	} {
		if _, ok := query[key]; ok {
			return true
		}
	}
	return false
}

type replyHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

func parseCompactReply(reply string) ([]string, replyHeader, []byte, []byte, error) {
	parts := strings.Split(reply, ".")
	if len(parts) != 3 {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	headerBytes, err := decodeCompactSegment(parts[0])
	if err != nil {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	payloadBytes, err := decodeCompactSegment(parts[1])
	if err != nil {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	signature, err := decodeCompactSegment(parts[2])
	if err != nil {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	headerJSON := bytes.TrimSpace(headerBytes)
	if len(headerJSON) == 0 || headerJSON[0] != '{' {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	var header replyHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, replyHeader{}, nil, nil, ErrBadReply
	}
	return parts, header, payloadBytes, signature, nil
}

func decodeCompactSegment(segment string) ([]byte, error) {
	if segment == "" {
		return nil, errors.New("empty compact segment")
	}
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return nil, errors.New("non-compact base64")
	}
	return base64.RawURLEncoding.Strict().DecodeString(segment)
}

type replyClaims struct {
	issuer    string
	audience  string
	subject   string
	issuedAt  time.Time
	expiresAt time.Time
	jti       string
	nonce     string
	state     string
}

func parseClaims(payload []byte) (replyClaims, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(payload, &values); err != nil || values == nil {
		return replyClaims{}, ErrBadReply
	}

	issuer, err := requiredClaimString(values, "iss")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	audience, err := requiredAudience(values, "aud")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	subject, err := requiredClaimString(values, "sub")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	jti, err := requiredClaimString(values, "jti")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	nonce, err := requiredClaimString(values, "nonce")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	state, err := requiredClaimString(values, "state")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	issuedAt, err := requiredClaimTime(values, "iat")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}
	expiresAt, err := requiredClaimTime(values, "exp")
	if err != nil {
		return replyClaims{}, ErrBadReply
	}

	return replyClaims{
		issuer:    issuer,
		audience:  audience,
		subject:   subject,
		issuedAt:  issuedAt,
		expiresAt: expiresAt,
		jti:       jti,
		nonce:     nonce,
		state:     state,
	}, nil
}

func requiredClaimString(values map[string]json.RawMessage, name string) (string, error) {
	raw, ok := values[name]
	if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", errors.New("missing claim")
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || isBlank(value) {
		return "", errors.New("invalid claim")
	}
	return value, nil
}

func requiredAudience(values map[string]json.RawMessage, name string) (string, error) {
	raw, ok := values[name]
	if !ok || len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", errors.New("missing audience")
	}
	var value string
	if err := json.Unmarshal(raw, &value); err == nil {
		if isBlank(value) {
			return "", errors.New("invalid audience")
		}
		return value, nil
	}
	var valuesList []string
	if err := json.Unmarshal(raw, &valuesList); err != nil || len(valuesList) == 0 {
		return "", errors.New("invalid audience")
	}
	for _, candidate := range valuesList {
		if isBlank(candidate) {
			return "", errors.New("invalid audience")
		}
	}
	// Keep all audience values so the configured audience can be checked as a
	// member of a standard JWT audience array.
	return strings.Join(valuesList, "\x00"), nil
}

func requiredClaimTime(values map[string]json.RawMessage, name string) (time.Time, error) {
	raw, ok := values[name]
	trimmed := bytes.TrimSpace(raw)
	if !ok || len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || trimmed[0] == '"' {
		return time.Time{}, errors.New("missing time claim")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var number json.Number
	if err := decoder.Decode(&number); err != nil {
		return time.Time{}, errors.New("invalid time claim")
	}
	seconds, err := number.Float64()
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return time.Time{}, errors.New("invalid time claim")
	}
	whole := int64(seconds)
	fraction := seconds - float64(whole)
	nanos := int64(fraction * float64(time.Second))
	return time.Unix(whole, nanos).UTC(), nil
}

func (v *JarmReplyVerifier) validateClaimsLocked(claims replyClaims) error {
	if claims.expiresAt.Before(claims.issuedAt) || claims.expiresAt.Equal(claims.issuedAt) {
		return ErrBadReply
	}
	if v.cfg.MaxAge > 0 && claims.expiresAt.Sub(claims.issuedAt) > v.cfg.MaxAge {
		return ErrReplyWindowTooLong
	}
	if v.now.Before(claims.issuedAt) {
		return ErrReplyNotYetValid
	}
	if !v.now.Before(claims.expiresAt) {
		return ErrReplyExpired
	}
	if claims.issuer != v.cfg.Issuer {
		return ErrIssuerMismatch
	}
	if !audienceMatches(claims.audience, v.cfg.Audience) {
		return ErrAudienceMismatch
	}
	return nil
}

func audienceMatches(claimValue, expected string) bool {
	if claimValue == expected {
		return true
	}
	if !strings.Contains(claimValue, "\x00") {
		return false
	}
	for _, candidate := range strings.Split(claimValue, "\x00") {
		if candidate == expected {
			return true
		}
	}
	return false
}
