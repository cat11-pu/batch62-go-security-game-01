package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building dialogue graphs and advancing sessions.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrNodeExists        = errors.New("node already exists")
	ErrNodeNotFound      = errors.New("node not found")
	ErrSessionExists     = errors.New("session already exists")
	ErrSessionNotFound   = errors.New("session not found")
	ErrSessionEnded      = errors.New("session already ended")
	ErrChoiceUnavailable = errors.New("choice unavailable")
	ErrPickOrder         = errors.New("pick order violation")
	ErrNodeBudget        = errors.New("session node budget exhausted")
	ErrBadSnapshot       = errors.New("malformed dialogue snapshot")
)

// DialogueConfig carries the shared node budget and the cycle depth limit.
// A non-positive budget or depth means no bound.
type DialogueConfig struct {
	MaxNodesPerSession int
	MaxCycleDepth      int
}

// DialogueLine is one spoken line of a node. One-time lines are consumed by
// the first session that plays them.
type DialogueLine struct {
	LineID  string
	Text    string
	OneTime bool
}

// DialogueChoice is one outgoing edge of a node.
type DialogueChoice struct {
	ChoiceID string
	Next     string
	Requires []string
}

// DialogueNode is one graph node with its lines, outgoing choices, granted
// flags and cycle fallback.
type DialogueNode struct {
	NodeID   string
	Lines    []DialogueLine
	Choices  []DialogueChoice
	Grants   []string
	Fallback string
}

// DialoguePick is one submitted branch selection. Number orders the picks of
// one session; Choice is the one-based declaration index of the edge.
type DialoguePick struct {
	Number int
	Choice int
}

// DialogueSession is the observable state of one running dialogue.
type DialogueSession struct {
	SessionID string
	NodeID    string
	Active    bool
	Flags     []string
	Visited   []string
	Consumed  []string
	Steps     int
	LastPick  int
}

// DialogueStep reports the result of entering one node.
type DialogueStep struct {
	SessionID string
	NodeID    string
	Lines     []DialogueLine
	Choices   []DialogueChoice
	Flags     []string
	Ended     bool
	Fallback  bool
}

// DialogueStats reports graph and traversal counters.
type DialogueStats struct {
	Nodes          int
	Sessions       int
	ActiveSessions int
	Steps          int
	ConsumedLines  int
	Fallbacks      int
	EndedSessions  int
}

// DialogueGraphWalker owns the node graph, consumed one-time lines and the
// per-session traversal state.
type DialogueGraphWalker struct {
	cfg DialogueConfig
	mu  sync.Mutex
}

// NewDialogueGraphWalker builds an empty walker with the given limits.
func NewDialogueGraphWalker(cfg DialogueConfig) *DialogueGraphWalker {
	return &DialogueGraphWalker{cfg: cfg}
}

// Config returns the limits the walker was built with.
func (w *DialogueGraphWalker) Config() DialogueConfig {
	return w.cfg
}

// AddNode validates and registers one dialogue node.
func (w *DialogueGraphWalker) AddNode(node DialogueNode) error {
	return errNotImplemented
}

// Node returns one registered node.
func (w *DialogueGraphWalker) Node(nodeID string) (DialogueNode, bool) {
	return DialogueNode{}, false
}

// Start opens a session at one node and plays its lines.
func (w *DialogueGraphWalker) Start(sessionID, nodeID string) (DialogueStep, error) {
	return DialogueStep{}, errNotImplemented
}

// Current returns the observable state of one session.
func (w *DialogueGraphWalker) Current(sessionID string) (DialogueSession, bool) {
	return DialogueSession{}, false
}

// Available lists the satisfied choices of the current node in declaration
// order.
func (w *DialogueGraphWalker) Available(sessionID string) []DialogueChoice {
	return nil
}

// Choose advances through one declared choice selected by its one-based
// index. Repeating the last pick number returns the previous step unchanged.
func (w *DialogueGraphWalker) Choose(sessionID string, pick DialoguePick) (DialogueStep, error) {
	return DialogueStep{}, errNotImplemented
}

// Advance takes the first satisfied choice in declaration order.
func (w *DialogueGraphWalker) Advance(sessionID string) (DialogueStep, error) {
	return DialogueStep{}, errNotImplemented
}

// End closes one session without consuming unplayed lines.
func (w *DialogueGraphWalker) End(sessionID string) error {
	return errNotImplemented
}

// Visited returns the node identifiers a session has entered.
func (w *DialogueGraphWalker) Visited(sessionID string) []string {
	return nil
}

// ConsumedLines returns every one-time line consumed so far.
func (w *DialogueGraphWalker) ConsumedLines() []string {
	return nil
}

// Stats reports graph and traversal counters.
func (w *DialogueGraphWalker) Stats() DialogueStats {
	return DialogueStats{}
}

// Snapshot exports nodes, sessions and consumed one-time lines.
func (w *DialogueGraphWalker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole walker state from a snapshot.
func (w *DialogueGraphWalker) Restore(data []byte) error {
	return errNotImplemented
}
