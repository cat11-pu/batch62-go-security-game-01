package task

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Errors reported while registering credentials, running SCRAM exchanges and
// verifying channel binding.
var (
	ErrInvalidRequest         = errors.New("invalid request")
	ErrCredentialExists       = errors.New("credential already registered")
	ErrCredentialUnknown      = errors.New("credential unknown")
	ErrWeakIterations         = errors.New("iteration count below floor")
	ErrBindingRequired        = errors.New("channel binding required")
	ErrBindingTooLarge        = errors.New("channel binding too large")
	ErrExchangeUnknown        = errors.New("exchange unknown")
	ErrExchangeExpired        = errors.New("exchange expired")
	ErrExchangeConsumed       = errors.New("exchange already authenticated")
	ErrMalformedFinal         = errors.New("malformed client-final message")
	ErrChannelBindingMismatch = errors.New("channel binding mismatch")
	ErrNonceMismatch          = errors.New("nonce mismatch")
	ErrProofMismatch          = errors.New("client proof mismatch")
	ErrBadSnapshot            = errors.New("malformed scram snapshot")
)

// ScramConfig carries the iteration floor, the channel binding requirement,
// the exchange lifetime and the binding data budget.
type ScramConfig struct {
	MinIterations         int
	RequireChannelBinding bool
	ExchangeTTL           time.Duration
	MaxBindingBytes       int
}

// ScramCredential is one registered authentication entry. The salted password
// is supplied by the caller; Iterations is the policy value declared for it.
type ScramCredential struct {
	ID             string
	Salt           []byte
	SaltedPassword []byte
	Iterations     int
}

// ServerFirst is the server-first message handed to one client together with
// the exchange handle.
type ServerFirst struct {
	ExchangeID    string
	CredentialID  string
	Salt          []byte
	Iterations    int
	CombinedNonce string
	Message       string
}

// AuthResult is the outcome of a verified client-final message.
type AuthResult struct {
	CredentialID    string
	Authenticated   bool
	ServerSignature []byte
	ChannelBinding  []byte
}

// ScramStats reports credential and exchange occupancy.
type ScramStats struct {
	Credentials   int
	Pending       int
	Authenticated int
	Rejected      int
}

type exchangeState struct {
	ServerFirst     ServerFirst
	ClientFirstBare string
	Binding         []byte
	StartedAt       time.Time
	Authenticated   bool
}

// ScramChannelBinder owns credential registrations and the server side of
// in-memory SCRAM exchanges.
type ScramChannelBinder struct {
	cfg ScramConfig
	now time.Time
	mu  sync.Mutex

	credentials   map[string]ScramCredential
	exchanges     map[string]*exchangeState
	nextSeq       uint64
	pending       int
	authenticated int
	rejected      int
}

// NewScramChannelBinder builds an empty binder with the given policy.
func NewScramChannelBinder(cfg ScramConfig) *ScramChannelBinder {
	return &ScramChannelBinder{
		cfg:         cfg,
		credentials: make(map[string]ScramCredential),
		exchanges:   make(map[string]*exchangeState),
	}
}

// Config returns the policy the binder was built with.
func (b *ScramChannelBinder) Config() ScramConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the module clock used for exchange expiry.
func (b *ScramChannelBinder) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// RegisterCredential registers one salted credential.
func (b *ScramChannelBinder) RegisterCredential(cred ScramCredential) error {
	if cred.ID == "" || len(cred.Salt) == 0 || len(cred.SaltedPassword) == 0 || cred.Iterations <= 0 {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.credentials == nil {
		b.credentials = make(map[string]ScramCredential)
	}
	if _, exists := b.credentials[cred.ID]; exists {
		return ErrCredentialExists
	}
	b.credentials[cred.ID] = copyCredential(cred)
	return nil
}

// Credential returns one registered credential.
func (b *ScramChannelBinder) Credential(id string) (ScramCredential, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cred, ok := b.credentials[id]
	if !ok {
		return ScramCredential{}, false
	}
	return copyCredential(cred), true
}

// Begin issues a server-first message for one credential and records the
// channel binding expected in the client-final message.
func (b *ScramChannelBinder) Begin(credentialID, clientFirstBare, clientNonce string, channelBinding []byte) (ServerFirst, error) {
	if clientFirstBare == "" || clientNonce == "" {
		return ServerFirst{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	cred, ok := b.credentials[credentialID]
	if !ok {
		return ServerFirst{}, ErrCredentialUnknown
	}
	if cred.Iterations < b.cfg.MinIterations {
		return ServerFirst{}, ErrWeakIterations
	}
	if len(channelBinding) == 0 && b.cfg.RequireChannelBinding {
		return ServerFirst{}, ErrBindingRequired
	}
	if len(channelBinding) > b.cfg.MaxBindingBytes {
		return ServerFirst{}, ErrBindingTooLarge
	}

	seq := b.nextSeq
	b.nextSeq++
	exchangeID := "scram-" + strconv.FormatUint(seq, 10)
	serverMaterial := makeServerNonce(seq)
	combinedNonce := clientNonce + serverMaterial

	sf := ServerFirst{
		ExchangeID:    exchangeID,
		CredentialID:  cred.ID,
		Salt:          append([]byte(nil), cred.Salt...),
		Iterations:    cred.Iterations,
		CombinedNonce: combinedNonce,
		Message:       "r=" + combinedNonce + ",s=" + base64.StdEncoding.EncodeToString(cred.Salt) + ",i=" + strconv.Itoa(cred.Iterations),
	}

	if b.exchanges == nil {
		b.exchanges = make(map[string]*exchangeState)
	}
	ex := &exchangeState{
		ServerFirst:     sf,
		ClientFirstBare: clientFirstBare,
		Binding:         append([]byte(nil), channelBinding...),
		StartedAt:       b.clockLocked(),
	}
	b.exchanges[exchangeID] = ex
	b.pending++

	return copyServerFirst(sf), nil
}

// Finish validates one client-final message, verifies the proof and returns
// the server signature.
func (b *ScramChannelBinder) Finish(exchangeID, clientFinal string) (AuthResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if exchangeID == "" {
		b.rejected++
		return AuthResult{}, ErrInvalidRequest
	}
	ex, ok := b.exchanges[exchangeID]
	if !ok {
		b.rejected++
		return AuthResult{}, ErrExchangeUnknown
	}
	if ex.Authenticated {
		b.rejected++
		return AuthResult{}, ErrExchangeConsumed
	}
	if b.exchangeExpiredLocked(ex, b.clockLocked()) {
		delete(b.exchanges, exchangeID)
		b.pending--
		b.rejected++
		return AuthResult{}, ErrExchangeExpired
	}

	finalWithoutProof, cValue, rValue, pValue, err := parseClientFinal(clientFinal)
	if err != nil {
		b.rejected++
		return AuthResult{}, ErrMalformedFinal
	}

	decodedBinding, err := base64.StdEncoding.DecodeString(cValue)
	if err != nil {
		b.rejected++
		return AuthResult{}, ErrMalformedFinal
	}
	if !bytes.Equal(decodedBinding, ex.Binding) {
		b.rejected++
		return AuthResult{}, ErrChannelBindingMismatch
	}
	if rValue != ex.ServerFirst.CombinedNonce {
		b.rejected++
		return AuthResult{}, ErrNonceMismatch
	}

	proof, err := base64.StdEncoding.DecodeString(pValue)
	if err != nil {
		b.rejected++
		return AuthResult{}, ErrProofMismatch
	}
	authMessage := ex.ClientFirstBare + "," + ex.ServerFirst.Message + "," + finalWithoutProof
	cred, ok := b.credentials[ex.ServerFirst.CredentialID]
	if !ok {
		b.rejected++
		return AuthResult{}, ErrCredentialUnknown
	}
	if !verifyClientProof(cred.SaltedPassword, authMessage, proof) {
		b.rejected++
		return AuthResult{}, ErrProofMismatch
	}

	serverSignature := computeServerSignature(cred.SaltedPassword, authMessage)
	ex.Authenticated = true
	b.pending--
	b.authenticated++

	return AuthResult{
		CredentialID:    cred.ID,
		Authenticated:   true,
		ServerSignature: serverSignature,
		ChannelBinding:  append([]byte(nil), ex.Binding...),
	}, nil
}

// Lookup returns the server-first message recorded for one exchange.
func (b *ScramChannelBinder) Lookup(exchangeID string) (ServerFirst, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ex, ok := b.exchanges[exchangeID]
	if !ok {
		return ServerFirst{}, false
	}
	return copyServerFirst(ex.ServerFirst), true
}

// Abort retires one unfinished exchange.
func (b *ScramChannelBinder) Abort(exchangeID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if exchangeID == "" {
		return ErrExchangeUnknown
	}
	ex, ok := b.exchanges[exchangeID]
	if !ok {
		return ErrExchangeUnknown
	}
	if ex.Authenticated {
		return ErrExchangeConsumed
	}
	if b.exchangeExpiredLocked(ex, b.clockLocked()) {
		delete(b.exchanges, exchangeID)
		b.pending--
		return ErrExchangeUnknown
	}
	delete(b.exchanges, exchangeID)
	b.pending--
	return nil
}

// Stats reports credentials, pending exchanges, authenticated exchanges and
// rejected attempts.
func (b *ScramChannelBinder) Stats() ScramStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return ScramStats{
		Credentials:   len(b.credentials),
		Pending:       b.pending,
		Authenticated: b.authenticated,
		Rejected:      b.rejected,
	}
}

const (
	snapshotPrefix  = "SCSB1|"
	snapshotVersion = 1
)

type snapshotExchange struct {
	ExchangeID     string `json:"exchange_id"`
	CredentialID   string `json:"credential_id"`
	Salt           []byte `json:"salt"`
	Iterations     int    `json:"iterations"`
	CombinedNonce  string `json:"combined_nonce"`
	Message        string `json:"message"`
	ClientFirst    string `json:"client_first_bare"`
	Binding        []byte `json:"binding"`
	StartedAtNanos int64  `json:"started_at_nanos"`
	Authenticated  bool   `json:"authenticated"`
}

type snapshotState struct {
	Config      ScramConfig        `json:"config"`
	Credentials []ScramCredential  `json:"credentials"`
	Exchanges   []snapshotExchange `json:"exchanges"`
	NextSeq     uint64             `json:"next_seq"`
	Rejected    int                `json:"rejected"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

// Snapshot exports credentials and exchange states.
func (b *ScramChannelBinder) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	state := snapshotState{
		Config:   b.cfg,
		NextSeq:  b.nextSeq,
		Rejected: b.rejected,
	}

	ids := make([]string, 0, len(b.credentials))
	for id := range b.credentials {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		state.Credentials = append(state.Credentials, copyCredential(b.credentials[id]))
	}

	exchanges := make([]string, 0, len(b.exchanges))
	for id := range b.exchanges {
		exchanges = append(exchanges, id)
	}
	sort.Strings(exchanges)
	for _, id := range exchanges {
		ex := b.exchanges[id]
		state.Exchanges = append(state.Exchanges, snapshotExchange{
			ExchangeID:     id,
			CredentialID:   ex.ServerFirst.CredentialID,
			Salt:           append([]byte(nil), ex.ServerFirst.Salt...),
			Iterations:     ex.ServerFirst.Iterations,
			CombinedNonce:  ex.ServerFirst.CombinedNonce,
			Message:        ex.ServerFirst.Message,
			ClientFirst:    ex.ClientFirstBare,
			Binding:        append([]byte(nil), ex.Binding...),
			StartedAtNanos: ex.StartedAt.UnixNano(),
			Authenticated:  ex.Authenticated,
		})
	}

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(digest[:]),
		State:    payload,
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotPrefix), body...), nil
}

// Restore replaces the whole binder state from a snapshot.
func (b *ScramChannelBinder) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotPrefix)) {
		return ErrBadSnapshot
	}
	body := data[len(snapshotPrefix):]
	var envelope snapshotEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.State) == 0 {
		return ErrBadSnapshot
	}
	digest, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(digest) != sha256.Size {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	if !hmac.Equal(digest, sum[:]) {
		return ErrBadSnapshot
	}
	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Rejected < 0 {
		return ErrBadSnapshot
	}

	credentials := make(map[string]ScramCredential, len(state.Credentials))
	for _, cred := range state.Credentials {
		if cred.ID == "" || len(cred.Salt) == 0 || len(cred.SaltedPassword) == 0 || cred.Iterations <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := credentials[cred.ID]; exists {
			return ErrBadSnapshot
		}
		credentials[cred.ID] = copyCredential(cred)
	}

	exchanges := make(map[string]*exchangeState, len(state.Exchanges))
	pending, authenticated := 0, 0
	maxSeq, foundSeq := maxSeqFromState(state)
	nextSeq := state.NextSeq
	if foundSeq && maxSeq+1 > nextSeq {
		nextSeq = maxSeq + 1
	}
	for _, se := range state.Exchanges {
		if se.ExchangeID == "" || se.CredentialID == "" || se.CombinedNonce == "" || se.Message == "" {
			return ErrBadSnapshot
		}
		if _, exists := exchanges[se.ExchangeID]; exists {
			return ErrBadSnapshot
		}
		if _, ok := credentials[se.CredentialID]; !ok {
			return ErrBadSnapshot
		}
		if se.Iterations <= 0 {
			return ErrBadSnapshot
		}
		if se.Authenticated {
			authenticated++
		} else {
			pending++
		}
		exchanges[se.ExchangeID] = &exchangeState{
			ServerFirst: ServerFirst{
				ExchangeID:    se.ExchangeID,
				CredentialID:  se.CredentialID,
				Salt:          append([]byte(nil), se.Salt...),
				Iterations:    se.Iterations,
				CombinedNonce: se.CombinedNonce,
				Message:       se.Message,
			},
			ClientFirstBare: se.ClientFirst,
			Binding:         append([]byte(nil), se.Binding...),
			StartedAt:       time.Unix(0, se.StartedAtNanos),
			Authenticated:   se.Authenticated,
		}
	}

	b.mu.Lock()
	if b.nextSeq > nextSeq {
		nextSeq = b.nextSeq
	}
	b.cfg = state.Config
	b.credentials = credentials
	b.exchanges = exchanges
	b.nextSeq = nextSeq
	b.pending = pending
	b.authenticated = authenticated
	b.rejected = state.Rejected
	b.mu.Unlock()
	return nil
}

func maxSeqFromState(state snapshotState) (uint64, bool) {
	var max uint64
	found := false
	for _, se := range state.Exchanges {
		if seq, ok := exchangeSequence(se.ExchangeID); ok {
			found = true
			if seq > max {
				max = seq
			}
		}
	}
	return max, found
}

func exchangeSequence(id string) (uint64, bool) {
	seq, err := strconv.ParseUint(strings.TrimPrefix(id, "scram-"), 10, 64)
	return seq, err == nil
}

func (b *ScramChannelBinder) clockLocked() time.Time {
	if b.now.IsZero() {
		return time.Now()
	}
	return b.now
}

func (b *ScramChannelBinder) exchangeExpiredLocked(ex *exchangeState, now time.Time) bool {
	if b.cfg.ExchangeTTL <= 0 {
		return false
	}
	return !now.Before(ex.StartedAt.Add(b.cfg.ExchangeTTL))
}

func copyCredential(cred ScramCredential) ScramCredential {
	cred.Salt = append([]byte(nil), cred.Salt...)
	cred.SaltedPassword = append([]byte(nil), cred.SaltedPassword...)
	return cred
}

func copyServerFirst(sf ServerFirst) ServerFirst {
	sf.Salt = append([]byte(nil), sf.Salt...)
	return sf
}

func makeServerNonce(seq uint64) string {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("scram-server-nonce-%d-%d", time.Now().UnixNano(), seq)))
		return hex.EncodeToString(sum[:]) + "." + strconv.FormatUint(seq, 10)
	}
	return hex.EncodeToString(random[:]) + "." + strconv.FormatUint(seq, 10)
}

func parseClientFinal(msg string) (finalWithoutProof, cValue, rValue, pValue string, err error) {
	if msg == "" {
		return "", "", "", "", ErrMalformedFinal
	}
	parts := strings.Split(msg, ",")
	cSet, rSet, pSet := false, false, false
	pIndex := -1
	for i, part := range parts {
		if part == "" {
			return "", "", "", "", ErrMalformedFinal
		}
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			return "", "", "", "", ErrMalformedFinal
		}
		key, value := part[:eq], part[eq+1:]
		switch key {
		case "c":
			if cSet {
				return "", "", "", "", ErrMalformedFinal
			}
			cSet = true
			cValue = value
		case "r":
			if rSet {
				return "", "", "", "", ErrMalformedFinal
			}
			rSet = true
			rValue = value
		case "p":
			if pSet {
				return "", "", "", "", ErrMalformedFinal
			}
			pSet = true
			pValue = value
			pIndex = i
		default:
			if value == "" {
				return "", "", "", "", ErrMalformedFinal
			}
		}
	}
	if !cSet || !rSet || !pSet || rValue == "" || pValue == "" {
		return "", "", "", "", ErrMalformedFinal
	}
	withoutProof := make([]string, 0, len(parts)-1)
	withoutProof = append(withoutProof, parts[:pIndex]...)
	withoutProof = append(withoutProof, parts[pIndex+1:]...)
	return strings.Join(withoutProof, ","), cValue, rValue, pValue, nil
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func verifyClientProof(saltedPassword []byte, authMessage string, proof []byte) bool {
	clientKey := hmacSHA256(saltedPassword, []byte("Client Key"))
	storedKey := sha256.Sum256(clientKey)
	clientSignature := hmacSHA256(storedKey[:], []byte(authMessage))
	if len(proof) != len(clientKey) {
		return false
	}
	expectedProof := make([]byte, len(clientKey))
	for i := range expectedProof {
		expectedProof[i] = clientKey[i] ^ clientSignature[i]
	}
	return hmac.Equal(expectedProof, proof)
}

func computeServerSignature(saltedPassword []byte, authMessage string) []byte {
	serverKey := hmacSHA256(saltedPassword, []byte("Server Key"))
	return hmacSHA256(serverKey, []byte(authMessage))
}
