package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Errors reported while issuing and redeeming bound credentials.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrTokenRequired   = errors.New("token required")
	ErrTokenUnknown    = errors.New("token unknown")
	ErrTokenRedeemed   = errors.New("token already redeemed")
	ErrBindingMismatch = errors.New("binding mismatch")
	ErrOriginRejected  = errors.New("origin rejected")
	ErrTokenBudget     = errors.New("token budget exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// CsrfConfig carries the per-session token bound and allowed origins.
type CsrfConfig struct {
	MaxTokensPerSession int
	AllowedOrigins      []string
}

// TokenBinding is the identity a credential is bound to.
type TokenBinding struct {
	SessionID string
	FormID    string
	Operation string
}

// TokenRecord is one issued credential and its redemption state.
type TokenRecord struct {
	Token     string
	SessionID string
	FormID    string
	Operation string
	IssuedAt  time.Time
	Redeemed  bool
}

// RequestContext describes one request that presents a credential.
type RequestContext struct {
	Method    string
	SessionID string
	FormID    string
	Operation string
	Token     string
	Origin    string
	SameSite  bool
	Sensitive bool
}

// CsrfStats reports issuance and redemption counters.
type CsrfStats struct {
	Issued    int
	Redeemed  int
	Rejected  int
	Fallbacks int
}

// CsrfBindingArbiter issues bound credentials and arbitrates state-changing
// requests.
type CsrfBindingArbiter struct {
	cfg    CsrfConfig
	now    time.Time
	seq    int
	tokens map[string]TokenRecord
	stats  CsrfStats
	mu     sync.Mutex
}

// NewCsrfBindingArbiter builds an arbiter with the given configuration.
func NewCsrfBindingArbiter(cfg CsrfConfig) *CsrfBindingArbiter {
	return &CsrfBindingArbiter{cfg: cfg, tokens: make(map[string]TokenRecord)}
}

// Config returns the configuration the arbiter was built with.
func (a *CsrfBindingArbiter) Config() CsrfConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for issuance records.
func (a *CsrfBindingArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// Issue creates one credential bound to a session, form instance and
// operation.
func (a *CsrfBindingArbiter) Issue(binding TokenBinding) (string, error) {
	if binding.SessionID == "" || binding.FormID == "" || binding.Operation == "" {
		return "", ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tokens == nil {
		a.tokens = make(map[string]TokenRecord)
	}
	if a.cfg.MaxTokensPerSession > 0 {
		active := 0
		for _, record := range a.tokens {
			if record.SessionID == binding.SessionID && !record.Redeemed {
				active++
			}
		}
		if active >= a.cfg.MaxTokensPerSession {
			return "", ErrTokenBudget
		}
	}
	a.seq++
	token := fmt.Sprintf("csrf-%d-%s", a.seq, randomSuffix())
	a.tokens[token] = TokenRecord{
		Token:     token,
		SessionID: binding.SessionID,
		FormID:    binding.FormID,
		Operation: binding.Operation,
		IssuedAt:  a.now,
	}
	a.stats.Issued++
	return token, nil
}

func randomSuffix() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "static"
	}
	return hex.EncodeToString(buf)
}

var safeMethods = map[string]bool{
	"GET":     true,
	"HEAD":    true,
	"OPTIONS": true,
	"TRACE":   true,
}

// Redeem checks a request and consumes its credential when required.
func (a *CsrfBindingArbiter) Redeem(ctx RequestContext) error {
	return a.arbitrate(ctx, true)
}

// Validate checks a request without consuming its credential.
func (a *CsrfBindingArbiter) Validate(ctx RequestContext) error {
	return a.arbitrate(ctx, false)
}

func (a *CsrfBindingArbiter) arbitrate(ctx RequestContext, consume bool) error {
	method := strings.ToUpper(strings.TrimSpace(ctx.Method))
	if safeMethods[method] {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Token != "" {
		record, ok := a.tokens[ctx.Token]
		if !ok {
			if consume {
				a.stats.Rejected++
			}
			return ErrTokenUnknown
		}
		if record.Redeemed {
			if consume {
				a.stats.Rejected++
			}
			return ErrTokenRedeemed
		}
		if record.SessionID != ctx.SessionID || record.FormID != ctx.FormID || record.Operation != ctx.Operation {
			if consume {
				a.stats.Rejected++
			}
			return ErrBindingMismatch
		}
		if consume {
			record.Redeemed = true
			a.tokens[ctx.Token] = record
			a.stats.Redeemed++
		}
		return nil
	}
	if ctx.Sensitive {
		if consume {
			a.stats.Rejected++
		}
		return ErrTokenRequired
	}
	if !ctx.SameSite {
		if consume {
			a.stats.Rejected++
		}
		return ErrTokenRequired
	}
	if !a.originAllowedLocked(ctx.Origin) {
		if consume {
			a.stats.Rejected++
		}
		return ErrOriginRejected
	}
	if consume {
		a.stats.Fallbacks++
	}
	return nil
}

func (a *CsrfBindingArbiter) originAllowedLocked(origin string) bool {
	if origin == "" {
		return false
	}
	for _, allowed := range a.cfg.AllowedOrigins {
		if strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

// Lookup returns one credential record.
func (a *CsrfBindingArbiter) Lookup(token string) (TokenRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	record, ok := a.tokens[token]
	return record, ok
}

// RevokeSession removes every credential of one session and reports how many
// records were removed.
func (a *CsrfBindingArbiter) RevokeSession(sessionID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	removed := 0
	for token, record := range a.tokens {
		if record.SessionID == sessionID {
			delete(a.tokens, token)
			removed++
		}
	}
	return removed
}

// ActiveTokens reports unredeemed credentials of one session.
func (a *CsrfBindingArbiter) ActiveTokens(sessionID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := 0
	for _, record := range a.tokens {
		if record.SessionID == sessionID && !record.Redeemed {
			active++
		}
	}
	return active
}

// Stats reports issuance and redemption counters.
func (a *CsrfBindingArbiter) Stats() CsrfStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

const snapshotKind = "csrf-binding-arbiter/v1"

type snapshotPayload struct {
	Kind   string        `json:"kind"`
	Config CsrfConfig    `json:"config"`
	Seq    int           `json:"seq"`
	Tokens []TokenRecord `json:"tokens"`
	Stats  CsrfStats     `json:"stats"`
}

// Snapshot exports configuration, sequence, records and counters.
func (a *CsrfBindingArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	payload := snapshotPayload{
		Kind:   snapshotKind,
		Config: a.cfg,
		Seq:    a.seq,
		Stats:  a.stats,
		Tokens: make([]TokenRecord, 0, len(a.tokens)),
	}
	for _, record := range a.tokens {
		payload.Tokens = append(payload.Tokens, record)
	}
	return json.Marshal(payload)
}

// Restore replaces configuration, sequence, records and counters.
func (a *CsrfBindingArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Kind != snapshotKind {
		return ErrBadSnapshot
	}
	tokens := make(map[string]TokenRecord, len(payload.Tokens))
	for _, record := range payload.Tokens {
		if record.Token == "" {
			return ErrBadSnapshot
		}
		tokens[record.Token] = record
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = payload.Config
	a.seq = payload.Seq
	a.tokens = tokens
	a.stats = payload.Stats
	return nil
}

// Reset clears every credential and counter.
func (a *CsrfBindingArbiter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.seq = 0
	a.tokens = make(map[string]TokenRecord)
	a.stats = CsrfStats{}
}
