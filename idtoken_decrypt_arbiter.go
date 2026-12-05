package task

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while selecting keys, decrypting tokens and validating
// claims.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidToken   = errors.New("invalid token envelope")
	ErrPolicy         = errors.New("token policy violation")
	ErrContentType    = errors.New("unsupported token content type")
	ErrUnknownKey     = errors.New("decryption key not found")
	ErrRetiredKey     = errors.New("decryption key retired")
	ErrKeyMismatch    = errors.New("decryption key parameters mismatch")
	ErrKeyExists      = errors.New("decryption key already exists")
	ErrDecrypt        = errors.New("token decryption failed")
	ErrClaims         = errors.New("invalid token claims")
	ErrExpired        = errors.New("token expired")
	ErrNestedLimit    = errors.New("token nesting limit exceeded")
	ErrBadSnapshot    = errors.New("malformed decrypt arbiter snapshot")
)

// Key states used by the decrypt arbiter.
const (
	KeyActive   = "active"
	KeyRetiring = "retiring"
	KeyRetired  = "retired"
)

// Content types understood by the decrypt arbiter.
const (
	ContentTypeClaims = "application/json"
	ContentTypeNested = "application/jwt"
)

// snapshotVersion tags the on-disk snapshot format.
const snapshotVersion = 1

// DecryptPolicy carries the header allowlists, expected audience, nesting
// bound and token size bound.
type DecryptPolicy struct {
	AllowedAlgs         []string `json:"allowedAlgs"`
	AllowedEncs         []string `json:"allowedEncs"`
	AllowedContentTypes []string `json:"allowedContentTypes"`
	ExpectedAudience    string   `json:"expectedAudience"`
	MaxNesting          int      `json:"maxNesting"`
	MaxTokenBytes       int      `json:"maxTokenBytes"`
}

// TokenHeader is the cleartext header of an encrypted ID token.
type TokenHeader struct {
	KID         string `json:"kid"`
	Alg         string `json:"alg"`
	Enc         string `json:"enc"`
	ContentType string `json:"contentType"`
}

// TokenEnvelope is one encrypted token layer.
type TokenEnvelope struct {
	Header     TokenHeader `json:"header"`
	Nonce      []byte      `json:"nonce"`
	Ciphertext []byte      `json:"ciphertext"`
}

// TokenClaims is the claim set carried by a plain token layer.
type TokenClaims struct {
	Subject   string `json:"subject"`
	Audience  string `json:"audience"`
	Issuer    string `json:"issuer"`
	ExpiresAt int64  `json:"expiresAt"`
	Nonce     string `json:"nonce"`
}

// DecryptedToken is the result of a successful decrypt.
type DecryptedToken struct {
	Claims TokenClaims `json:"claims"`
	KID    string      `json:"kid"`
	Layers int         `json:"layers"`
}

// KeyInfo describes one registered decryption key without its secret.
type KeyInfo struct {
	KID    string `json:"kid"`
	Alg    string `json:"alg"`
	Enc    string `json:"enc"`
	Status string `json:"status"`
}

// DecryptStats reports accepted and rejected decrypt attempts.
type DecryptStats struct {
	Accepted        int `json:"accepted"`
	Rejected        int `json:"rejected"`
	RejectedPolicy  int `json:"rejectedPolicy"`
	RejectedKey     int `json:"rejectedKey"`
	RejectedNested  int `json:"rejectedNested"`
	RejectedClaims  int `json:"rejectedClaims"`
	RejectedDecrypt int `json:"rejectedDecrypt"`
}

type decryptKey struct {
	KID    string `json:"kid"`
	Alg    string `json:"alg"`
	Enc    string `json:"enc"`
	Secret []byte `json:"secret"`
	Status string `json:"status"`
}

// IdTokenDecryptArbiter owns the decrypt policy, the key ring and counters.
type IdTokenDecryptArbiter struct {
	policy   DecryptPolicy
	keys     map[string]decryptKey
	now      int64
	nonceSeq uint64
	stats    DecryptStats
	mu       sync.Mutex
}

// NewIdTokenDecryptArbiter builds an arbiter with the given policy.
func NewIdTokenDecryptArbiter(policy DecryptPolicy) *IdTokenDecryptArbiter {
	return &IdTokenDecryptArbiter{
		policy: policy,
		keys:   make(map[string]decryptKey),
	}
}

// Policy returns the policy the arbiter was built with.
func (a *IdTokenDecryptArbiter) Policy() DecryptPolicy {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.policy
}

// SetNow sets the logical time used for claim expiry checks.
func (a *IdTokenDecryptArbiter) SetNow(now int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

func validSecretLength(length int) bool {
	return length == 16 || length == 24 || length == 32
}

func validKeyStatus(status string) bool {
	return status == KeyActive || status == KeyRetiring || status == KeyRetired
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// envelopeByteSize bounds the cleartext material of one token layer.
func envelopeByteSize(env TokenEnvelope) int {
	header := env.Header
	return len(header.KID) + len(header.Alg) + len(header.Enc) + len(header.ContentType) +
		len(env.Nonce) + len(env.Ciphertext)
}

// newGCM builds the standard-library AES-GCM AEAD for a registered secret.
// Secret lengths 16/24/32 select AES-128/192/256 automatically.
func newGCM(secret []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// sealLocked encrypts plaintext into one layer. The nonce is derived
// deterministically from the monotonic sealing sequence so that identical
// policy/key/sequence inputs yield identical envelopes without wall clock or
// external entropy. The caller must hold a.mu.
func (a *IdTokenDecryptArbiter) sealLocked(plaintext []byte, key decryptKey, contentType string) (TokenEnvelope, error) {
	gcm, err := newGCM(key.Secret)
	if err != nil {
		return TokenEnvelope{}, ErrInvalidRequest
	}
	sequence := a.nonceSeq
	a.nonceSeq++

	nonce := make([]byte, gcm.NonceSize())
	binary.BigEndian.PutUint64(nonce[len(nonce)-8:], sequence)

	sealed := gcm.Seal(nil, nonce, plaintext, nil)
	return TokenEnvelope{
		Header: TokenHeader{
			KID:         key.KID,
			Alg:         key.Alg,
			Enc:         key.Enc,
			ContentType: contentType,
		},
		Nonce:      nonce,
		Ciphertext: sealed,
	}, nil
}

// RegisterKey adds one decryption key with its alg, enc and state.
func (a *IdTokenDecryptArbiter) RegisterKey(kid, alg, enc string, secret []byte, status string) error {
	if kid == "" || alg == "" || enc == "" || !validSecretLength(len(secret)) || !validKeyStatus(status) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.keys[kid]; exists {
		return ErrKeyExists
	}
	a.keys[kid] = decryptKey{
		KID:    kid,
		Alg:    alg,
		Enc:    enc,
		Secret: append([]byte(nil), secret...),
		Status: status,
	}
	return nil
}

// RetireKey marks one key as retired. Retiring an already retired key is
// idempotent; retired keys are never revived.
func (a *IdTokenDecryptArbiter) RetireKey(kid string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	key, ok := a.keys[kid]
	if !ok {
		return ErrUnknownKey
	}
	if key.Status == KeyRetired {
		return nil
	}
	key.Status = KeyRetired
	a.keys[kid] = key
	return nil
}

// KeyInfo returns the metadata of one key.
func (a *IdTokenDecryptArbiter) KeyInfo(kid string) (KeyInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key, ok := a.keys[kid]
	if !ok {
		return KeyInfo{}, false
	}
	return KeyInfo{KID: key.KID, Alg: key.Alg, Enc: key.Enc, Status: key.Status}, true
}

func (a *IdTokenDecryptArbiter) keyForSealLocked(kid string) (decryptKey, error) {
	key, ok := a.keys[kid]
	if !ok {
		return decryptKey{}, ErrUnknownKey
	}
	return key, nil
}

// Seal encrypts claims into one token layer using the given key.
func (a *IdTokenDecryptArbiter) Seal(claims TokenClaims, kid string) (TokenEnvelope, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	key, err := a.keyForSealLocked(kid)
	if err != nil {
		return TokenEnvelope{}, err
	}
	plaintext, err := json.Marshal(claims)
	if err != nil {
		return TokenEnvelope{}, ErrInvalidRequest
	}
	return a.sealLocked(plaintext, key, ContentTypeClaims)
}

// SealNested wraps an existing token layer inside one new token layer.
func (a *IdTokenDecryptArbiter) SealNested(inner TokenEnvelope, kid string) (TokenEnvelope, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	key, err := a.keyForSealLocked(kid)
	if err != nil {
		return TokenEnvelope{}, err
	}
	payload, err := json.Marshal(inner)
	if err != nil {
		return TokenEnvelope{}, ErrInvalidRequest
	}
	return a.sealLocked(payload, key, ContentTypeNested)
}

// validateClaimsLocked checks subject, issuer, audience and expiry against the
// policy and the logical clock. The caller must hold a.mu.
func (a *IdTokenDecryptArbiter) validateClaimsLocked(claims TokenClaims) error {
	if claims.Subject == "" || claims.Issuer == "" || claims.Audience != a.policy.ExpectedAudience {
		return ErrClaims
	}
	if claims.ExpiresAt <= a.now {
		return ErrExpired
	}
	return nil
}

// ValidateClaims checks subject, issuer, audience and expiry.
func (a *IdTokenDecryptArbiter) ValidateClaims(claims TokenClaims) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.validateClaimsLocked(claims)
}

// openLayer authenticates and decrypts one envelope layer with the standard
// library AEAD. Nonce-length and authentication failures are both reported as
// ErrDecrypt and never expose a partial plaintext.
func openLayer(key decryptKey, env TokenEnvelope) ([]byte, error) {
	gcm, err := newGCM(key.Secret)
	if err != nil {
		return nil, ErrDecrypt
	}
	if len(env.Nonce) != gcm.NonceSize() {
		return nil, ErrDecrypt
	}
	plaintext, err := gcm.Open(nil, env.Nonce, env.Ciphertext, nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

// decryptLocked runs the header policy, key selection, layered decryption
// and claims validation for one presented envelope. nestedCount counts the
// nested-content wrappers already peeled before this layer. The whole
// adjudication runs under a.mu so policy/key decisions and stats are atomic.
func (a *IdTokenDecryptArbiter) decryptLocked(env TokenEnvelope, nestedCount int) (DecryptedToken, error) {
	header := env.Header

	// Stage 1: structural header fields, non-empty ciphertext and the hard
	// token-size budget. Empty content type is rejected here, never treated
	// as a nested token.
	if header.KID == "" || header.Alg == "" || header.Enc == "" || header.ContentType == "" {
		return DecryptedToken{}, ErrInvalidToken
	}
	if len(env.Ciphertext) == 0 {
		return DecryptedToken{}, ErrInvalidToken
	}
	if a.policy.MaxTokenBytes > 0 && envelopeByteSize(env) > a.policy.MaxTokenBytes {
		return DecryptedToken{}, ErrInvalidToken
	}

	// Stage 2: policy allowlists. These rejects never reach key selection or
	// the authenticated decryption routine.
	if !containsString(a.policy.AllowedAlgs, header.Alg) {
		return DecryptedToken{}, ErrPolicy
	}
	if !containsString(a.policy.AllowedEncs, header.Enc) {
		return DecryptedToken{}, ErrPolicy
	}
	if !containsString(a.policy.AllowedContentTypes, header.ContentType) {
		return DecryptedToken{}, ErrContentType
	}

	// Stage 3: key lookup and lifecycle/parameter adjudication. Active and
	// retiring keys both participate during the overlap window; retired keys
	// are always refused.
	key, ok := a.keys[header.KID]
	if !ok {
		return DecryptedToken{}, ErrUnknownKey
	}
	if key.Status == KeyRetired {
		return DecryptedToken{}, ErrRetiredKey
	}
	if key.Alg != header.Alg || key.Enc != header.Enc {
		return DecryptedToken{}, ErrKeyMismatch
	}

	// Stage 4: authenticated symmetric decryption of this layer.
	plaintext, err := openLayer(key, env)
	if err != nil {
		return DecryptedToken{}, ErrDecrypt
	}

	// Stage 5: dispatch on the declared content type.
	switch header.ContentType {
	case ContentTypeClaims:
		var claims TokenClaims
		if err := json.Unmarshal(plaintext, &claims); err != nil {
			return DecryptedToken{}, ErrInvalidToken
		}
		if err := a.validateClaimsLocked(claims); err != nil {
			return DecryptedToken{}, err
		}
		return DecryptedToken{
			Claims: claims,
			KID:    header.KID,
			Layers: nestedCount + 1,
		}, nil

	case ContentTypeNested:
		// This layer is the (nestedCount+1)-th nested wrapper. With
		// MaxNesting == 1 the outermost wrapper is allowed; a second nested
		// layer (the middle envelope of a two-level nesting) trips the budget
		// here and the innermost claims layer is never decrypted.
		if a.policy.MaxNesting < 1 || nestedCount+1 > a.policy.MaxNesting {
			return DecryptedToken{}, ErrNestedLimit
		}
		var inner TokenEnvelope
		if err := json.Unmarshal(plaintext, &inner); err != nil {
			return DecryptedToken{}, ErrInvalidToken
		}
		return a.decryptLocked(inner, nestedCount+1)

	default:
		// The content-type allowlist above covers this, but keep a closed
		// default for safety.
		return DecryptedToken{}, ErrContentType
	}
}

// rejectionBucket classifies a Decrypt failure into one of the five counters.
func rejectionBucket(err error) int {
	switch {
	case errors.Is(err, ErrPolicy), errors.Is(err, ErrContentType), errors.Is(err, ErrInvalidToken):
		return 0 // RejectedPolicy / header adjudication
	case errors.Is(err, ErrUnknownKey), errors.Is(err, ErrRetiredKey), errors.Is(err, ErrKeyMismatch):
		return 1 // RejectedKey
	case errors.Is(err, ErrNestedLimit):
		return 2 // RejectedNested
	case errors.Is(err, ErrClaims), errors.Is(err, ErrExpired):
		return 3 // RejectedClaims
	case errors.Is(err, ErrDecrypt):
		return 4 // RejectedDecrypt
	default:
		return 0
	}
}

// Decrypt selects a key, decrypts the layers and validates the claims.
func (a *IdTokenDecryptArbiter) Decrypt(env TokenEnvelope) (DecryptedToken, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	result, err := a.decryptLocked(env, 0)
	if err != nil {
		a.stats.Rejected++
		switch rejectionBucket(err) {
		case 0:
			a.stats.RejectedPolicy++
		case 1:
			a.stats.RejectedKey++
		case 2:
			a.stats.RejectedNested++
		case 3:
			a.stats.RejectedClaims++
		case 4:
			a.stats.RejectedDecrypt++
		}
		return DecryptedToken{}, err
	}

	a.stats.Accepted++
	return result, nil
}

// Stats returns the accepted and rejected decrypt counters.
func (a *IdTokenDecryptArbiter) Stats() DecryptStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Reset clears keys and counters but keeps the policy and logical time. The
// sealing sequence stays monotonic so deterministic nonces are never reused.
func (a *IdTokenDecryptArbiter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.keys = make(map[string]decryptKey)
	a.stats = DecryptStats{}
}

type snapshotDoc struct {
	Version int           `json:"version"`
	Policy  DecryptPolicy `json:"policy"`
	Seq     uint64        `json:"seq"`
	Stats   DecryptStats  `json:"stats"`
	Keys    []decryptKey  `json:"keys"`
}

// Snapshot exports policy, key material and status, counters and the sealing
// sequence as a versioned JSON payload.
func (a *IdTokenDecryptArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	keys := make([]decryptKey, 0, len(a.keys))
	for _, key := range a.keys {
		key.Secret = append([]byte(nil), key.Secret...)
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].KID < keys[j].KID })

	doc := snapshotDoc{
		Version: snapshotVersion,
		Policy:  a.policy,
		Seq:     a.nonceSeq,
		Stats:   a.stats,
		Keys:    keys,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces policy, keys, counters and sealing sequence from a
// snapshot. Empty or unrecognisable payloads return ErrBadSnapshot and leave
// the current state untouched. The logical clock is intentionally preserved.
func (a *IdTokenDecryptArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if doc.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, doc.Version)
	}

	seen := make(map[string]struct{}, len(doc.Keys))
	for _, key := range doc.Keys {
		if key.KID == "" || key.Alg == "" || key.Enc == "" ||
			!validSecretLength(len(key.Secret)) || !validKeyStatus(key.Status) {
			return fmt.Errorf("%w: invalid key entry", ErrBadSnapshot)
		}
		if _, duplicate := seen[key.KID]; duplicate {
			return fmt.Errorf("%w: duplicate key entry %q", ErrBadSnapshot, key.KID)
		}
		seen[key.KID] = struct{}{}
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	keys := make(map[string]decryptKey, len(doc.Keys))
	for _, key := range doc.Keys {
		key.Secret = append([]byte(nil), key.Secret...)
		keys[key.KID] = key
	}
	a.policy = doc.Policy
	a.keys = keys
	a.stats = doc.Stats
	a.nonceSeq = doc.Seq
	return nil
}
