package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

	state          string
	associationID  string
	auth           ServerAuth
	cookies        []Cookie
	cookieIndex    map[string]int
	used           map[string]bool
	requestsSent   int
	rejectedReuse  int
	renegotiations int
}

// NewNtsCookieGuard builds an unassociated guard with the given cookie bound.
func NewNtsCookieGuard(cfg NtsConfig) *NtsCookieGuard {
	return &NtsCookieGuard{
		cfg:         cfg,
		state:       NtsUnassociated,
		cookieIndex: map[string]int{},
		used:        map[string]bool{},
	}
}

// Config returns the cookie bound the guard was built with.
func (g *NtsCookieGuard) Config() NtsConfig {
	return g.cfg
}

// BeginKeyExchange moves the guard into the negotiating state.
func (g *NtsCookieGuard) BeginKeyExchange(associationID string) error {
	if strings.TrimSpace(associationID) == "" {
		return ErrInvalidAssociation
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state == NtsAssociated {
		g.renegotiations++
	}
	g.state = NtsNegotiating
	g.associationID = associationID
	g.auth = ServerAuth{}
	g.cookies = nil
	g.cookieIndex = map[string]int{}
	g.used = map[string]bool{}
	return nil
}

// CompleteKeyExchange installs the server authentication and cookie set.
func (g *NtsCookieGuard) CompleteKeyExchange(associationID string, auth ServerAuth, cookies []Cookie) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != NtsNegotiating || associationID != g.associationID {
		return ErrNotNegotiating
	}
	if strings.TrimSpace(auth.KeyID) == "" || strings.TrimSpace(auth.Proof) == "" {
		return ErrServerAuth
	}
	if err := validateCookieBatch(cookies, nil, g.cfg.MaxCookies); err != nil {
		return err
	}
	installed := append([]Cookie(nil), cookies...)
	index := make(map[string]int, len(installed))
	for i, cookie := range installed {
		index[cookie.ID] = i
	}
	g.auth = auth
	g.cookies = installed
	g.cookieIndex = index
	g.used = map[string]bool{}
	g.state = NtsAssociated
	return nil
}

// CookieCount returns the number of unused cookies held.
func (g *NtsCookieGuard) CookieCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.cookies) - len(g.used)
}

// RotateCookies appends a fresh batch of cookies.
func (g *NtsCookieGuard) RotateCookies(cookies []Cookie) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != NtsAssociated {
		return ErrNotAssociated
	}
	if err := validateCookieBatch(cookies, g.cookieIndex, g.cfg.MaxCookies); err != nil {
		return err
	}
	for _, cookie := range cookies {
		g.cookieIndex[cookie.ID] = len(g.cookies)
		g.cookies = append(g.cookies, cookie)
	}
	return nil
}

// TimeRequest consumes one cookie and returns the served request record.
func (g *NtsCookieGuard) TimeRequest(associationID, cookieID string, auth ServerAuth) (TimeRequest, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.state != NtsAssociated || associationID != g.associationID {
		return TimeRequest{}, ErrNotAssociated
	}
	if auth != g.auth {
		return TimeRequest{}, ErrServerAuth
	}
	if g.used[cookieID] {
		g.rejectedReuse++
		return TimeRequest{}, ErrCookieReused
	}
	if _, ok := g.cookieIndex[cookieID]; !ok {
		if len(g.cookies)-len(g.used) == 0 {
			g.state = NtsNegotiating
			return TimeRequest{}, ErrNoCookies
		}
		return TimeRequest{}, ErrCookieUnknown
	}
	cookie := g.cookies[g.cookieIndex[cookieID]]
	g.used[cookieID] = true
	g.requestsSent++
	return TimeRequest{
		AssociationID: associationID,
		CookieID:      cookieID,
		Sequence:      cookie.Sequence,
		Sent:          true,
	}, nil
}

// AssociationState returns one of the association state constants.
func (g *NtsCookieGuard) AssociationState() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

// PendingCookies returns the unused cookies in deterministic order.
func (g *NtsCookieGuard) PendingCookies() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	pending := make([]Cookie, 0, len(g.cookies)-len(g.used))
	for _, cookie := range g.cookies {
		if !g.used[cookie.ID] {
			pending = append(pending, cookie)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Sequence != pending[j].Sequence {
			return pending[i].Sequence < pending[j].Sequence
		}
		return pending[i].ID < pending[j].ID
	})
	ids := make([]string, len(pending))
	for i, cookie := range pending {
		ids[i] = cookie.ID
	}
	return ids
}

// RevokeAssociation clears the association and every cookie.
func (g *NtsCookieGuard) RevokeAssociation() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = NtsUnassociated
	g.associationID = ""
	g.auth = ServerAuth{}
	g.cookies = nil
	g.cookieIndex = map[string]int{}
	g.used = map[string]bool{}
	g.requestsSent = 0
	g.rejectedReuse = 0
	g.renegotiations = 0
	return nil
}

// Stats reports cookie and request counters.
func (g *NtsCookieGuard) Stats() NtsStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return NtsStats{
		CookiesHeld:     len(g.cookies) - len(g.used),
		RequestsSent:    g.requestsSent,
		CookiesConsumed: len(g.used),
		RejectedReuse:   g.rejectedReuse,
		Renegotiations:  g.renegotiations,
	}
}

// Snapshot exports the association, cookies and consumed markers.
func (g *NtsCookieGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	usedIDs := make([]string, 0, len(g.used))
	for id := range g.used {
		usedIDs = append(usedIDs, id)
	}
	sort.Strings(usedIDs)
	snap := ntsSnapshot{
		Version:        ntsSnapshotVersion,
		State:          g.state,
		AssociationID:  g.associationID,
		Auth:           g.auth,
		Cookies:        append([]Cookie(nil), g.cookies...),
		Used:           usedIDs,
		RequestsSent:   g.requestsSent,
		RejectedReuse:  g.rejectedReuse,
		Renegotiations: g.renegotiations,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *NtsCookieGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap ntsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != ntsSnapshotVersion {
		return ErrBadSnapshot
	}
	switch snap.State {
	case NtsUnassociated, NtsNegotiating, NtsAssociated:
	default:
		return ErrBadSnapshot
	}
	if snap.State != NtsUnassociated && strings.TrimSpace(snap.AssociationID) == "" {
		return ErrBadSnapshot
	}
	index := make(map[string]int, len(snap.Cookies))
	for i, cookie := range snap.Cookies {
		if _, ok := index[cookie.ID]; ok {
			return ErrBadSnapshot
		}
		index[cookie.ID] = i
	}
	used := make(map[string]bool, len(snap.Used))
	for _, id := range snap.Used {
		if _, ok := index[id]; !ok {
			return ErrBadSnapshot
		}
		used[id] = true
	}
	if snap.RequestsSent < 0 || snap.RejectedReuse < 0 || snap.Renegotiations < 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = snap.State
	g.associationID = snap.AssociationID
	g.auth = snap.Auth
	g.cookies = append([]Cookie(nil), snap.Cookies...)
	g.cookieIndex = index
	g.used = used
	g.requestsSent = snap.RequestsSent
	g.rejectedReuse = snap.RejectedReuse
	g.renegotiations = snap.Renegotiations
	return nil
}

const ntsSnapshotVersion = 1

type ntsSnapshot struct {
	Version        int        `json:"version"`
	State          string     `json:"state"`
	AssociationID  string     `json:"association_id"`
	Auth           ServerAuth `json:"auth"`
	Cookies        []Cookie   `json:"cookies"`
	Used           []string   `json:"used"`
	RequestsSent   int        `json:"requests_sent"`
	RejectedReuse  int        `json:"rejected_reuse"`
	Renegotiations int        `json:"renegotiations"`
}

func validateCookieBatch(cookies []Cookie, known map[string]int, budget int) error {
	if len(cookies) == 0 {
		return ErrNoCookies
	}
	if len(known)+len(cookies) > budget {
		return ErrCookieBudget
	}
	seen := make(map[string]bool, len(cookies))
	for _, cookie := range cookies {
		if seen[cookie.ID] {
			return ErrCookieDuplicate
		}
		if _, ok := known[cookie.ID]; ok {
			return ErrCookieDuplicate
		}
		seen[cookie.ID] = true
	}
	return nil
}
