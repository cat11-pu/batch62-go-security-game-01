package task

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Errors reported while activating keys and while sealing or opening payloads.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrKeyExists      = errors.New("key already activated")
	ErrKeyUnknown     = errors.New("key unknown")
	ErrKeyRetired     = errors.New("key generation retired")
	ErrKeyExhausted   = errors.New("key generation encryption cap reached")
	ErrNonceReused    = errors.New("nonce already registered for this key generation")
	ErrInvalidNonce   = errors.New("nonce length not accepted")
	ErrNonceBudget    = errors.New("nonce registry budget exhausted")
	ErrTokenInvalid   = errors.New("ciphertext token invalid")
	ErrBadSnapshot    = errors.New("malformed nonce ledger snapshot")
)

const (
	snapshotVersion = 1
	tokenVersion    = 1
)

// NonceConfig carries the nonce length and the per-generation registry bound.
// A non-positive registry bound means no bound.
type NonceConfig struct {
	NonceSize       int
	MaxNoncesPerKey int
}

// KeyInfo describes the current generation of one key.
type KeyInfo struct {
	KeyID       string
	Generation  int
	Cap         int
	Encryptions int
	Nonces      int
	State       string
}

// SealResult is one accepted encryption request.
type SealResult struct {
	KeyID       string
	Generation  int
	Nonce       string
	Encryptions int
	Token       string
}

// NonceStats reports key, generation, encryption and registry counters.
type NonceStats struct {
	Keys         int
	Generations  int
	Encryptions  int
	Decryptions  int
	NonceEntries int
}

type generationState struct {
	cap         int
	encryptions int
	nonces      map[string]struct{}
}

type keyState struct {
	current     int
	generations map[int]*generationState
}

// AeadNonceLedger owns key generations, registered nonces and the encryption
// cap of each generation.
type AeadNonceLedger struct {
	mu          sync.Mutex
	cfg         NonceConfig
	keys        map[string]*keyState
	decryptions int
	tokenKey    [32]byte
}

type tokenEnvelope struct {
	Version    int    `json:"version"`
	KeyID      string `json:"key_id"`
	Generation int    `json:"generation"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type snapshotEnvelope struct {
	Version         int           `json:"version"`
	NonceSize       int           `json:"nonce_size"`
	MaxNoncesPerKey int           `json:"max_nonces_per_key"`
	Decryptions     int           `json:"decryptions"`
	TokenKey        []byte        `json:"token_key"`
	Keys            []snapshotKey `json:"keys"`
}

type snapshotKey struct {
	KeyID       string               `json:"key_id"`
	Generations []snapshotGeneration `json:"generations"`
}

type snapshotGeneration struct {
	Generation  int      `json:"generation"`
	Cap         int      `json:"cap"`
	Encryptions int      `json:"encryptions"`
	Nonces      []string `json:"nonces"`
}

// NewAeadNonceLedger builds an empty ledger with the given limits.
func NewAeadNonceLedger(cfg NonceConfig) *AeadNonceLedger {
	l := &AeadNonceLedger{
		cfg:  cfg,
		keys: make(map[string]*keyState),
	}
	if _, err := rand.Read(l.tokenKey[:]); err != nil {
		// The API has no error return. A deterministic fallback still keeps
		// snapshot round trips working if the platform RNG is unavailable.
		fallback := sha256.Sum256([]byte("gsb/aead-nonce-ledger/token-key-fallback"))
		l.tokenKey = fallback
	}
	return l
}

// Config returns the limits the ledger was built with.
func (l *AeadNonceLedger) Config() NonceConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// ActivateKey starts generation 1 of one key with the given encryption cap.
func (l *AeadNonceLedger) ActivateKey(keyID string, cap int) error {
	if strings.TrimSpace(keyID) == "" || cap <= 0 {
		return ErrInvalidRequest
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.keys[keyID]; exists {
		return ErrKeyExists
	}
	l.keys[keyID] = &keyState{
		current: 1,
		generations: map[int]*generationState{
			1: {cap: cap, nonces: make(map[string]struct{})},
		},
	}
	return nil
}

// RotateKey retires the current generation and starts the next one.
func (l *AeadNonceLedger) RotateKey(keyID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key, ok := l.keys[keyID]
	if !ok {
		return 0, ErrKeyUnknown
	}

	next := key.current + 1
	cap := key.generations[key.current].cap
	key.current = next
	key.generations[next] = &generationState{
		cap:    cap,
		nonces: make(map[string]struct{}),
	}
	return next, nil
}

// KeyInfo returns the current generation of one key.
func (l *AeadNonceLedger) KeyInfo(keyID string) (KeyInfo, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key, ok := l.keys[keyID]
	if !ok {
		return KeyInfo{}, false
	}
	return keyInfoLocked(keyID, key), true
}

// Keys returns the current generation of every key in key order.
func (l *AeadNonceLedger) Keys() []KeyInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	keyIDs := sortedKeyIDs(l.keys)
	result := make([]KeyInfo, 0, len(keyIDs))
	for _, keyID := range keyIDs {
		result = append(result, keyInfoLocked(keyID, l.keys[keyID]))
	}
	return result
}

// Encrypt registers one nonce and seals one payload under the given
// generation.
func (l *AeadNonceLedger) Encrypt(keyID string, generation int, nonce string, plaintext []byte) (SealResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	key, ok := l.keys[keyID]
	if !ok {
		return SealResult{}, ErrKeyUnknown
	}
	if generation != key.current {
		return SealResult{}, ErrKeyRetired
	}
	if !l.validNonceLocked(nonce) {
		return SealResult{}, ErrInvalidNonce
	}

	state := key.generations[generation]
	if state.encryptions >= state.cap {
		return SealResult{}, ErrKeyExhausted
	}
	if _, exists := state.nonces[nonce]; exists {
		return SealResult{}, ErrNonceReused
	}
	if l.cfg.MaxNoncesPerKey > 0 && len(state.nonces) >= l.cfg.MaxNoncesPerKey {
		return SealResult{}, ErrNonceBudget
	}

	token, err := l.sealToken(keyID, generation, nonce, plaintext)
	if err != nil {
		return SealResult{}, ErrTokenInvalid
	}

	state.nonces[nonce] = struct{}{}
	state.encryptions++
	return SealResult{
		KeyID:       keyID,
		Generation:  generation,
		Nonce:       nonce,
		Encryptions: state.encryptions,
		Token:       token,
	}, nil
}

// Decrypt opens one token under the given key and nonce.
func (l *AeadNonceLedger) Decrypt(keyID, nonce, token string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	key, ok := l.keys[keyID]
	if !ok {
		return nil, ErrKeyUnknown
	}
	plaintext, generation, err := l.openToken(keyID, nonce, token)
	if err != nil {
		return nil, ErrTokenInvalid
	}
	if _, ok := key.generations[generation]; !ok {
		return nil, ErrTokenInvalid
	}
	l.decryptions++
	return plaintext, nil
}

// Stats reports key, generation, encryption and registry counters.
func (l *AeadNonceLedger) Stats() NonceStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	stats := NonceStats{
		Keys:        len(l.keys),
		Decryptions: l.decryptions,
	}
	for _, key := range l.keys {
		stats.Generations += len(key.generations)
		for _, state := range key.generations {
			stats.Encryptions += state.encryptions
			stats.NonceEntries += len(state.nonces)
		}
	}
	return stats
}

// Snapshot exports keys, generations, registered nonces and counters.
func (l *AeadNonceLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	envelope := snapshotEnvelope{
		Version:         snapshotVersion,
		NonceSize:       l.cfg.NonceSize,
		MaxNoncesPerKey: l.cfg.MaxNoncesPerKey,
		Decryptions:     l.decryptions,
		TokenKey:        append([]byte(nil), l.tokenKey[:]...),
		Keys:            make([]snapshotKey, 0, len(l.keys)),
	}
	for _, keyID := range sortedKeyIDs(l.keys) {
		key := l.keys[keyID]
		outKey := snapshotKey{
			KeyID:       keyID,
			Generations: make([]snapshotGeneration, 0, len(key.generations)),
		}
		for generation := 1; generation <= key.current; generation++ {
			state := key.generations[generation]
			nonces := make([]string, 0, len(state.nonces))
			for nonce := range state.nonces {
				nonces = append(nonces, nonce)
			}
			sort.Strings(nonces)
			outKey.Generations = append(outKey.Generations, snapshotGeneration{
				Generation:  generation,
				Cap:         state.cap,
				Encryptions: state.encryptions,
				Nonces:      nonces,
			})
		}
		envelope.Keys = append(envelope.Keys, outKey)
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole ledger state from a snapshot.
func (l *AeadNonceLedger) Restore(data []byte) error {
	envelope, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	cfg, keys, decryptions, tokenKey, err := validateSnapshot(envelope)
	if err != nil {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = cfg
	l.keys = keys
	l.decryptions = decryptions
	l.tokenKey = tokenKey
	return nil
}

func keyInfoLocked(keyID string, key *keyState) KeyInfo {
	state := key.generations[key.current]
	info := KeyInfo{
		KeyID:       keyID,
		Generation:  key.current,
		Cap:         state.cap,
		Encryptions: state.encryptions,
		Nonces:      len(state.nonces),
		State:       "active",
	}
	if state.encryptions >= state.cap {
		info.State = "exhausted"
	}
	return info
}

func sortedKeyIDs(keys map[string]*keyState) []string {
	keyIDs := make([]string, 0, len(keys))
	for keyID := range keys {
		keyIDs = append(keyIDs, keyID)
	}
	sort.Strings(keyIDs)
	return keyIDs
}

func (l *AeadNonceLedger) validNonceLocked(nonce string) bool {
	if l.cfg.NonceSize > 0 {
		return len(nonce) == l.cfg.NonceSize
	}
	return nonce != ""
}

func bindingBytes(keyID string, generation int, nonce string) []byte {
	parts := []string{keyID, strconv.Itoa(generation), nonce}
	var bound strings.Builder
	for _, part := range parts {
		bound.WriteString(strconv.Itoa(len(part)))
		bound.WriteByte(':')
		bound.WriteString(part)
	}
	return []byte(bound.String())
}

func (l *AeadNonceLedger) tokenAEAD(keyID string, generation int) (cipher.AEAD, error) {
	material := make([]byte, 0, len(l.tokenKey)+32)
	material = append(material, l.tokenKey[:]...)
	material = append(material, bindingBytes(keyID, generation, "")...)
	digest := sha256.Sum256(material)
	block, err := aes.NewCipher(digest[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (l *AeadNonceLedger) streamNonce(keyID string, generation int, nonce string) []byte {
	material := make([]byte, 0, len(l.tokenKey)+64)
	material = append(material, l.tokenKey[:]...)
	material = append(material, []byte("stream-nonce:")...)
	material = append(material, bindingBytes(keyID, generation, nonce)...)
	digest := sha256.Sum256(material)
	return digest[:12]
}

func (l *AeadNonceLedger) sealToken(keyID string, generation int, nonce string, plaintext []byte) (string, error) {
	aead, err := l.tokenAEAD(keyID, generation)
	if err != nil {
		return "", err
	}
	sealed := aead.Seal(nil, l.streamNonce(keyID, generation, nonce), plaintext, bindingBytes(keyID, generation, nonce))
	envelope := tokenEnvelope{
		Version:    tokenVersion,
		KeyID:      keyID,
		Generation: generation,
		Nonce:      nonce,
		Ciphertext: base64.RawURLEncoding.EncodeToString(sealed),
	}
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(encoded), nil
}

func (l *AeadNonceLedger) openToken(keyID, nonce, token string) ([]byte, int, error) {
	rawEnvelope, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, 0, err
	}
	envelope, err := decodeToken(rawEnvelope)
	if err != nil {
		return nil, 0, err
	}
	if envelope.Version != tokenVersion || envelope.KeyID != keyID || envelope.Nonce != nonce || envelope.Generation < 1 {
		return nil, 0, ErrTokenInvalid
	}
	sealed, err := base64.RawURLEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return nil, 0, err
	}
	aead, err := l.tokenAEAD(envelope.KeyID, envelope.Generation)
	if err != nil {
		return nil, 0, err
	}
	plaintext, err := aead.Open(nil, l.streamNonce(envelope.KeyID, envelope.Generation, envelope.Nonce), sealed, bindingBytes(envelope.KeyID, envelope.Generation, envelope.Nonce))
	if err != nil {
		return nil, 0, err
	}
	return plaintext, envelope.Generation, nil
}

func decodeToken(data []byte) (tokenEnvelope, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var envelope tokenEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return tokenEnvelope{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return tokenEnvelope{}, ErrTokenInvalid
	}
	return envelope, nil
}

func decodeSnapshot(data []byte) (snapshotEnvelope, error) {
	if len(data) == 0 {
		return snapshotEnvelope{}, ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var envelope snapshotEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return snapshotEnvelope{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return snapshotEnvelope{}, ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion {
		return snapshotEnvelope{}, ErrBadSnapshot
	}
	return envelope, nil
}

func validateSnapshot(envelope snapshotEnvelope) (NonceConfig, map[string]*keyState, int, [32]byte, error) {
	var tokenKey [32]byte
	if envelope.Version != snapshotVersion || len(envelope.TokenKey) != len(tokenKey) || envelope.Decryptions < 0 {
		return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
	}
	copy(tokenKey[:], envelope.TokenKey)

	cfg := NonceConfig{
		NonceSize:       envelope.NonceSize,
		MaxNoncesPerKey: envelope.MaxNoncesPerKey,
	}
	keys := make(map[string]*keyState, len(envelope.Keys))
	for _, snapshotKey := range envelope.Keys {
		if strings.TrimSpace(snapshotKey.KeyID) == "" || len(snapshotKey.Generations) == 0 {
			return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
		}
		if _, exists := keys[snapshotKey.KeyID]; exists {
			return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
		}

		generations := make([]snapshotGeneration, len(snapshotKey.Generations))
		copy(generations, snapshotKey.Generations)
		sort.Slice(generations, func(i, j int) bool {
			return generations[i].Generation < generations[j].Generation
		})

		key := &keyState{
			current:     len(generations),
			generations: make(map[int]*generationState, len(generations)),
		}
		cap := generations[0].Cap
		if cap <= 0 {
			return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
		}
		for index, generation := range generations {
			expected := index + 1
			if generation.Generation != expected || generation.Cap != cap {
				return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
			}
			if generation.Encryptions < 0 || generation.Encryptions > cap || len(generation.Nonces) != generation.Encryptions {
				return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
			}
			if cfg.MaxNoncesPerKey > 0 && len(generation.Nonces) > cfg.MaxNoncesPerKey {
				return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
			}

			nonces := make(map[string]struct{}, len(generation.Nonces))
			for _, nonce := range generation.Nonces {
				if (cfg.NonceSize > 0 && len(nonce) != cfg.NonceSize) || (cfg.NonceSize <= 0 && nonce == "") {
					return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
				}
				if _, exists := nonces[nonce]; exists {
					return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
				}
				nonces[nonce] = struct{}{}
			}
			key.generations[expected] = &generationState{
				cap:         generation.Cap,
				encryptions: generation.Encryptions,
				nonces:      nonces,
			}
		}
		keys[snapshotKey.KeyID] = key
	}

	totalEncryptions := 0
	for _, key := range keys {
		for _, generation := range key.generations {
			totalEncryptions += generation.encryptions
		}
	}
	if envelope.Decryptions > 0 && totalEncryptions == 0 {
		return NonceConfig{}, nil, 0, tokenKey, ErrBadSnapshot
	}
	return cfg, keys, envelope.Decryptions, tokenKey, nil
}
