package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Association states reported by AssociationState.
const (
	NtsUnassociated = "unassociated"
	NtsNegotiating  = "negotiating"
	NtsAssociated   = "associated"
)

// Errors reported while negotiating an association and consuming cookies.
var (
	ErrInvalidAssociation = errors.New("invalid association")
	ErrNotNegotiating     = errors.New("association is not negotiating")
	ErrServerAuth         = errors.New("server authentication mismatch")
	ErrCookieBudget       = errors.New("cookie budget exhausted")
	ErrNoCookies          = errors.New("no cookies held")
	ErrCookieDuplicate    = errors.New("duplicate cookie")
	ErrCookieUnknown      = errors.New("cookie unknown")
	ErrCookieReused       = errors.New("cookie already used")
	ErrNotAssociated      = errors.New("association is not established")
	ErrBadSnapshot        = errors.New("malformed nts snapshot")
)

// NtsConfig carries the bound on cookies held for one association.
type NtsConfig struct {
	MaxCookies int
}

// Cookie is one single-use credential handed out by the server.
type Cookie struct {
	ID       string
	Sequence uint64
}

// ServerAuth is the server authentication material checked on every time
// request.
type ServerAuth struct {
	KeyID string
	Proof string
}

// TimeRequest records one served time request.
type TimeRequest struct {
	AssociationID string
	CookieID      string
	Sequence      uint64
	Sent          bool
}

// NtsStats reports cookie and request occupancy.
type NtsStats struct {
	CookiesHeld     int
	RequestsSent    int
	CookiesConsumed int
	RejectedReuse   int
	Renegotiations  int
}

// NtsCookieGuard owns the association state, the single-use cookie set and the
// server authentication material.
type NtsCookieGuard struct {
	cfg NtsConfig
	mu  sync.Mutex
}

// NewNtsCookieGuard builds an unassociated guard with the given cookie bound.
func NewNtsCookieGuard(cfg NtsConfig) *NtsCookieGuard {
	return &NtsCookieGuard{cfg: cfg}
}

// Config returns the cookie bound the guard was built with.
func (g *NtsCookieGuard) Config() NtsConfig {
	return g.cfg
}

// BeginKeyExchange moves the guard into the negotiating state.
func (g *NtsCookieGuard) BeginKeyExchange(associationID string) error {
	return errNotImplemented
}

// CompleteKeyExchange installs the server authentication and cookie set.
func (g *NtsCookieGuard) CompleteKeyExchange(associationID string, auth ServerAuth, cookies []Cookie) error {
	return errNotImplemented
}

// CookieCount returns the number of unused cookies held.
func (g *NtsCookieGuard) CookieCount() int {
	return 0
}

// RotateCookies appends a fresh batch of cookies.
func (g *NtsCookieGuard) RotateCookies(cookies []Cookie) error {
	return errNotImplemented
}

// TimeRequest consumes one cookie and returns the served request record.
func (g *NtsCookieGuard) TimeRequest(associationID, cookieID string, auth ServerAuth) (TimeRequest, error) {
	return TimeRequest{}, errNotImplemented
}

// AssociationState returns one of the association state constants.
func (g *NtsCookieGuard) AssociationState() string {
	return ""
}

// PendingCookies returns the unused cookies in deterministic order.
func (g *NtsCookieGuard) PendingCookies() []string {
	return nil
}

// RevokeAssociation clears the association and every cookie.
func (g *NtsCookieGuard) RevokeAssociation() error {
	return errNotImplemented
}

// Stats reports cookie and request counters.
func (g *NtsCookieGuard) Stats() NtsStats {
	return NtsStats{}
}

// Snapshot exports the association, cookies and consumed markers.
func (g *NtsCookieGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *NtsCookieGuard) Restore(data []byte) error {
	return errNotImplemented
}
