package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while parsing streams and adjudicating reachability.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrBadStream          = errors.New("malformed deserialization stream")
	ErrUnknownType        = errors.New("type descriptor unknown")
	ErrTypeNotAllowed     = errors.New("type not allowed")
	ErrDuplicateObject    = errors.New("object id already defined")
	ErrBadReference       = errors.New("reference does not point to an earlier object")
	ErrUnknownField       = errors.New("field not declared by its type")
	ErrEntryMissing       = errors.New("entry object missing")
	ErrObjectBudget       = errors.New("object budget exhausted")
	ErrReferenceBudget    = errors.New("reference budget exhausted")
	ErrDepthBudget        = errors.New("reference depth budget exhausted")
	ErrDangerousReachable = errors.New("dangerous type reachable from entry")
	ErrBadSnapshot        = errors.New("malformed arbiter snapshot")
)

// DeserConfig carries the type policy and the graph bounds.
type DeserConfig struct {
	AllowedTypes   []string
	DangerousTypes []string
	MaxObjects     int
	MaxReferences  int
	MaxDepth       int
}

// DeserTypeField is one declared field of a type descriptor.
type DeserTypeField struct {
	Name string
	Type string
}

// DeserType is one type descriptor of a stream.
type DeserType struct {
	Name   string
	Fields []DeserTypeField
}

// DeserLink binds one declared field of an object to an earlier object.
type DeserLink struct {
	Field  string
	Target int
}

// DeserObject is one object of a stream in declaration order.
type DeserObject struct {
	ID    int
	Type  string
	Links []DeserLink
}

// DeserStream is one candidate deserialization stream.
type DeserStream struct {
	Types   []DeserType
	Objects []DeserObject
	Entry   int
}

// DeserVerdict is the admission decision for one stream.
type DeserVerdict struct {
	Accepted bool
	Entry    int
	Objects  int
	Edges    int
	Path     []string
	Reason   string
}

// DeserStats reports stream and graph counters.
type DeserStats struct {
	Streams     int
	Accepted    int
	Rejected    int
	LastObjects int
	LastEdges   int
}

// DeserGraphArbiter owns the type policy and the stream counters.
type DeserGraphArbiter struct {
	cfg DeserConfig
	mu  sync.Mutex
}

// NewDeserGraphArbiter builds an empty arbiter with the given policy.
func NewDeserGraphArbiter(cfg DeserConfig) *DeserGraphArbiter {
	return &DeserGraphArbiter{cfg: cfg}
}

// Config returns the policy the arbiter was built with.
func (a *DeserGraphArbiter) Config() DeserConfig {
	return a.cfg
}

// AllowedTypes returns the sorted whitelist.
func (a *DeserGraphArbiter) AllowedTypes() []string {
	return nil
}

// DangerousTypes returns the sorted dangerous type list.
func (a *DeserGraphArbiter) DangerousTypes() []string {
	return nil
}

// LookupType reports whether one type is whitelisted and whether it is
// dangerous.
func (a *DeserGraphArbiter) LookupType(name string) (allowed bool, dangerous bool) {
	return false, false
}

// CheckReferences validates type admission, object ids, field names and
// backward references.
func (a *DeserGraphArbiter) CheckReferences(stream DeserStream) (int, error) {
	return 0, errNotImplemented
}

// Reachable returns the reachable object ids in declaration order.
func (a *DeserGraphArbiter) Reachable(stream DeserStream) ([]int, error) {
	return nil, errNotImplemented
}

// Adjudicate decides whether one stream may be constructed.
func (a *DeserGraphArbiter) Adjudicate(stream DeserStream) (DeserVerdict, error) {
	return DeserVerdict{}, errNotImplemented
}

// Stats reports stream and graph counters.
func (a *DeserGraphArbiter) Stats() DeserStats {
	return DeserStats{}
}

// Snapshot exports the policy and counters.
func (a *DeserGraphArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DeserGraphArbiter) Restore(data []byte) error {
	return errNotImplemented
}
