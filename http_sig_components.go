package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering keys and verifying message signatures.
var (
	ErrInvalidKey            = errors.New("invalid signing key")
	ErrKeyExists             = errors.New("signing key already exists")
	ErrKeyUnknown            = errors.New("signing key unknown")
	ErrInvalidComponent      = errors.New("invalid covered component")
	ErrCoveredEmpty          = errors.New("covered component list is empty")
	ErrCoveredBudget         = errors.New("covered component budget exhausted")
	ErrCoveredDuplicate      = errors.New("duplicate covered component")
	ErrComponentMissing      = errors.New("covered component missing from request")
	ErrCoverageMissingDigest = errors.New("request body is not bound to a covered content digest")
	ErrDigestMismatch        = errors.New("content digest does not match the body")
	ErrSignatureMismatch     = errors.New("message signature mismatch")
	ErrCoverageViolation     = errors.New("covered content digest does not match the body")
	ErrBadSnapshot           = errors.New("malformed signature snapshot")
)

// SigConfig carries the bound on covered components per signature.
type SigConfig struct {
	MaxCovered int
}

// SignedRequest is one HTTP message offered for signing or verification.
type SignedRequest struct {
	Method    string
	TargetURI string
	Headers   map[string][]string
	Body      []byte
}

// Signature carries the key id, the covered components and the
// authentication code.
type Signature struct {
	KeyID   string
	Covered []string
	Value   string
}

// SigVerdict records one verification outcome.
type SigVerdict struct {
	Allowed   bool
	Covered   int
	BodyBound bool
}

// SigStats reports key and verification counters.
type SigStats struct {
	Keys              int
	Verified          int
	Allowed           int
	Rejected          int
	DigestChecks      int
	MissingComponents int
}

// HttpSigComponents owns signing keys, the covered component rules and the
// content digest binding.
type HttpSigComponents struct {
	cfg SigConfig
	mu  sync.Mutex
	// keys maps registered key identifiers to their secrets.
	keys map[string]string
	// stats keeps verification counters. Keys is derived from the key map.
	stats SigStats
}

// NewHttpSigComponents builds an empty signature guard.
func NewHttpSigComponents(cfg SigConfig) *HttpSigComponents {
	return &HttpSigComponents{
		cfg:  cfg,
		keys: make(map[string]string),
	}
}

// Config returns the configuration the guard was built with.
func (g *HttpSigComponents) Config() SigConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// AddKey registers one signing key and its secret.
func (g *HttpSigComponents) AddKey(keyID, secret string) error {
	if strings.TrimSpace(keyID) == "" || strings.TrimSpace(secret) == "" {
		return ErrInvalidKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.keys == nil {
		g.keys = make(map[string]string)
	}
	if _, exists := g.keys[keyID]; exists {
		return ErrKeyExists
	}
	g.keys[keyID] = secret
	return nil
}

// RemoveKey drops one signing key.
func (g *HttpSigComponents) RemoveKey(keyID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.keys[keyID]; !exists {
		return ErrKeyUnknown
	}
	delete(g.keys, keyID)
	return nil
}

// Digest returns the content digest text for one body.
func (g *HttpSigComponents) Digest(body []byte) string {
	return digestBody(body)
}

// BaseString rebuilds the signature base string from the covered components.
func (g *HttpSigComponents) BaseString(req SignedRequest, covered []string) (string, error) {
	if err := validateCovered(covered, g.Config().MaxCovered); err != nil {
		return "", err
	}
	return baseString(req, covered)
}

// Coverage validates the covered component list and the content digest
// binding.
func (g *HttpSigComponents) Coverage(req SignedRequest, covered []string) error {
	if err := validateCovered(covered, g.Config().MaxCovered); err != nil {
		return err
	}

	hasDigest := coversContentDigest(covered)
	if len(req.Body) > 0 && !hasDigest {
		return ErrCoverageMissingDigest
	}

	// Rebuilding the base string here also enforces that every covered
	// component exists in the request.
	if _, err := baseString(req, covered); err != nil {
		return err
	}
	if hasDigest && digestMismatch(req) {
		return ErrDigestMismatch
	}
	return nil
}

// Sign produces one message signature.
func (g *HttpSigComponents) Sign(keyID string, req SignedRequest, covered []string) (Signature, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	secret, exists := g.keys[keyID]
	if !exists {
		return Signature{}, ErrKeyUnknown
	}
	if err := validateCovered(covered, g.cfg.MaxCovered); err != nil {
		return Signature{}, err
	}

	hasDigest := coversContentDigest(covered)
	if len(req.Body) > 0 && !hasDigest {
		return Signature{}, ErrCoverageMissingDigest
	}

	base, err := baseString(req, covered)
	if err != nil {
		return Signature{}, err
	}
	if hasDigest && digestMismatch(req) {
		return Signature{}, ErrDigestMismatch
	}

	return Signature{
		KeyID:   keyID,
		Covered: append([]string(nil), covered...),
		Value:   signBase(secret, base),
	}, nil
}

// Verify checks one message signature and its coverage rules.
func (g *HttpSigComponents) Verify(req SignedRequest, sig Signature) (SigVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.stats.Verified++
	verdict := SigVerdict{
		Covered:   len(sig.Covered),
		BodyBound: coversContentDigest(sig.Covered),
	}

	secret, exists := g.keys[sig.KeyID]
	if !exists {
		g.stats.Rejected++
		return verdict, ErrKeyUnknown
	}

	if err := validateCovered(sig.Covered, g.cfg.MaxCovered); err != nil {
		g.stats.Rejected++
		return verdict, err
	}

	hasDigest := coversContentDigest(sig.Covered)
	if len(req.Body) > 0 && !hasDigest {
		g.stats.Rejected++
		return verdict, ErrCoverageMissingDigest
	}

	base, err := baseString(req, sig.Covered)
	if err != nil {
		g.stats.Rejected++
		if errors.Is(err, ErrComponentMissing) {
			g.stats.MissingComponents++
		}
		return verdict, err
	}

	if hasDigest {
		g.stats.DigestChecks++
		if digestMismatch(req) {
			g.stats.Rejected++
			return verdict, ErrCoverageViolation
		}
	}

	if !hmac.Equal([]byte(sig.Value), []byte(signBase(secret, base))) {
		g.stats.Rejected++
		return verdict, ErrSignatureMismatch
	}

	g.stats.Allowed++
	verdict.Allowed = true
	return verdict, nil
}

// Stats reports key and verification counters.
func (g *HttpSigComponents) Stats() SigStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.Keys = len(g.keys)
	return stats
}

// Snapshot exports keys, configuration and counters.
func (g *HttpSigComponents) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	keys := make(map[string]string, len(g.keys))
	for keyID, secret := range g.keys {
		keys[keyID] = secret
	}
	stats := g.stats
	stats.Keys = len(keys)

	return json.Marshal(sigSnapshot{
		Version: sigSnapshotVersion,
		Config:  g.cfg,
		Keys:    keys,
		Stats:   stats,
	})
}

// Restore replaces the whole signature guard state from a snapshot.
func (g *HttpSigComponents) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap sigSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != sigSnapshotVersion || snap.Keys == nil {
		return ErrBadSnapshot
	}
	if snap.Stats.Verified < 0 ||
		snap.Stats.Allowed < 0 ||
		snap.Stats.Rejected < 0 ||
		snap.Stats.DigestChecks < 0 ||
		snap.Stats.MissingComponents < 0 ||
		snap.Stats.Keys < 0 {
		return ErrBadSnapshot
	}

	keys := make(map[string]string, len(snap.Keys))
	for keyID, secret := range snap.Keys {
		if strings.TrimSpace(keyID) == "" || strings.TrimSpace(secret) == "" {
			return ErrBadSnapshot
		}
		keys[keyID] = secret
	}

	stats := snap.Stats
	stats.Keys = len(keys)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.keys = keys
	g.stats = stats
	return nil
}

const sigSnapshotVersion = "http-sig-components/v1"

type sigSnapshot struct {
	Version string            `json:"version"`
	Config  SigConfig         `json:"config"`
	Keys    map[string]string `json:"keys"`
	Stats   SigStats          `json:"stats"`
}

func validateCovered(covered []string, maxCovered int) error {
	if len(covered) == 0 {
		return ErrCoveredEmpty
	}
	if len(covered) > maxCovered {
		return ErrCoveredBudget
	}

	seen := make(map[string]struct{}, len(covered))
	for _, component := range covered {
		normalized := normalizeComponent(component)
		if normalized == "" {
			return ErrInvalidComponent
		}
		if strings.HasPrefix(normalized, "@") &&
			normalized != "@method" &&
			normalized != "@target-uri" {
			return ErrInvalidComponent
		}
		if _, exists := seen[normalized]; exists {
			return ErrCoveredDuplicate
		}
		seen[normalized] = struct{}{}
	}
	return nil
}

func normalizeComponent(component string) string {
	return strings.ToLower(strings.TrimSpace(component))
}

func coversContentDigest(covered []string) bool {
	for _, component := range covered {
		if normalizeComponent(component) == "content-digest" {
			return true
		}
	}
	return false
}

func baseString(req SignedRequest, covered []string) (string, error) {
	lines := make([]string, 0, len(covered))
	for _, component := range covered {
		switch normalized := normalizeComponent(component); normalized {
		case "@method":
			if strings.TrimSpace(req.Method) == "" {
				return "", ErrComponentMissing
			}
			lines = append(lines, req.Method)
		case "@target-uri":
			if strings.TrimSpace(req.TargetURI) == "" {
				return "", ErrComponentMissing
			}
			lines = append(lines, req.TargetURI)
		default:
			values, ok := headerValues(req.Headers, normalized)
			if !ok {
				return "", ErrComponentMissing
			}
			lines = append(lines, strings.Join(values, ", "))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func headerValues(headers map[string][]string, normalizedName string) ([]string, bool) {
	if len(headers) == 0 {
		return nil, false
	}

	matchingKeys := make([]string, 0, 1)
	for key := range headers {
		if normalizeComponent(key) == normalizedName {
			matchingKeys = append(matchingKeys, key)
		}
	}
	if len(matchingKeys) == 0 {
		return nil, false
	}

	// Map iteration is not ordered. Prefer the already-normalized key when it
	// exists, then order case variants deterministically.
	sort.Slice(matchingKeys, func(i, j int) bool {
		leftExact := matchingKeys[i] == normalizedName
		rightExact := matchingKeys[j] == normalizedName
		if leftExact != rightExact {
			return leftExact
		}
		return matchingKeys[i] < matchingKeys[j]
	})

	values := make([]string, 0)
	for _, key := range matchingKeys {
		values = append(values, headers[key]...)
	}
	if len(values) == 0 {
		return nil, false
	}
	return values, true
}

func digestMismatch(req SignedRequest) bool {
	values, ok := headerValues(req.Headers, "content-digest")
	if !ok {
		return true
	}

	expected := digestBody(req.Body)
	for _, value := range values {
		if value != expected {
			return true
		}
	}
	return false
}

func digestBody(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"
}

func signBase(secret, base string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(base))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
