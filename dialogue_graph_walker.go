package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

type dialogueSessionState struct {
	id          string
	nodeID      string
	active      bool
	flags       map[string]struct{}
	visited     []string
	visitedSet  map[string]struct{}
	consumed    []string
	consumedSet map[string]struct{}
	steps       int
	lastPick    int
	lastStep    DialogueStep
	hasLastStep bool
	cycleDepth  int
	budgetLeft  int
	freeBudget  bool
	fallbacks   int
}

// DialogueGraphWalker owns the node graph, consumed one-time lines and the
// per-session traversal state.
type DialogueGraphWalker struct {
	cfg       DialogueConfig
	mu        sync.Mutex
	nodes     map[string]DialogueNode
	nodeOrder []string
	lineIDs   map[string]struct{}
	sessions  map[string]*dialogueSessionState
	consumed  map[string]struct{}
}

// NewDialogueGraphWalker builds an empty walker with the given limits.
func NewDialogueGraphWalker(cfg DialogueConfig) *DialogueGraphWalker {
	return &DialogueGraphWalker{
		cfg:      cfg,
		nodes:    make(map[string]DialogueNode),
		lineIDs:  make(map[string]struct{}),
		sessions: make(map[string]*dialogueSessionState),
		consumed: make(map[string]struct{}),
	}
}

// Config returns the limits the walker was built with.
func (w *DialogueGraphWalker) Config() DialogueConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// AddNode validates and registers one dialogue node.
func (w *DialogueGraphWalker) AddNode(node DialogueNode) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.addNodeLocked(node)
}

func (w *DialogueGraphWalker) addNodeLocked(node DialogueNode) error {
	if isBlank(node.NodeID) {
		return ErrInvalidRequest
	}
	if _, exists := w.nodes[node.NodeID]; exists {
		return ErrNodeExists
	}

	seenLocalLines := make(map[string]struct{})
	for _, line := range node.Lines {
		if isBlank(line.LineID) {
			return ErrInvalidRequest
		}
		if _, exists := w.lineIDs[line.LineID]; exists {
			return ErrInvalidRequest
		}
		if _, exists := seenLocalLines[line.LineID]; exists {
			return ErrInvalidRequest
		}
		seenLocalLines[line.LineID] = struct{}{}
	}
	for _, choice := range node.Choices {
		if isBlank(choice.ChoiceID) || isBlank(choice.Next) {
			return ErrInvalidRequest
		}
	}

	copied := copyNode(node)
	w.nodes[copied.NodeID] = copied
	w.nodeOrder = append(w.nodeOrder, copied.NodeID)
	for _, line := range copied.Lines {
		w.lineIDs[line.LineID] = struct{}{}
	}
	return nil
}

// Node returns one registered node.
func (w *DialogueGraphWalker) Node(nodeID string) (DialogueNode, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	node, ok := w.nodes[nodeID]
	if !ok {
		return DialogueNode{}, false
	}
	return copyNode(node), true
}

// Start opens a session at one node and plays its lines.
func (w *DialogueGraphWalker) Start(sessionID, nodeID string) (DialogueStep, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isBlank(sessionID) || isBlank(nodeID) {
		return DialogueStep{}, ErrInvalidRequest
	}
	if _, used := w.sessions[sessionID]; used {
		return DialogueStep{}, ErrSessionExists
	}
	node, ok := w.nodes[nodeID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}

	session := &dialogueSessionState{
		id:          sessionID,
		flags:       make(map[string]struct{}),
		visitedSet:  make(map[string]struct{}),
		consumedSet: make(map[string]struct{}),
		active:      true,
		freeBudget:  w.cfg.MaxNodesPerSession <= 0,
	}
	if !session.freeBudget {
		session.budgetLeft = w.cfg.MaxNodesPerSession
	}

	if !w.spendBudget(session, 1) {
		w.closeSession(session)
		return DialogueStep{}, ErrNodeBudget
	}
	w.sessions[sessionID] = session
	step := w.enterNode(session, node, 0, false)
	return copyStep(step), nil
}

// Current returns the observable state of one session.
func (w *DialogueGraphWalker) Current(sessionID string) (DialogueSession, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	session, ok := w.sessions[sessionID]
	if !ok {
		return DialogueSession{}, false
	}
	return observableSession(session), true
}

// Available lists the satisfied choices of the current node in declaration
// order.
func (w *DialogueGraphWalker) Available(sessionID string) []DialogueChoice {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, ok := w.sessions[sessionID]
	if !ok || !session.active {
		return nil
	}
	node, ok := w.nodes[session.nodeID]
	if !ok {
		return nil
	}
	return availableChoices(session, node)
}

// Choose advances through one declared choice selected by its one-based
// index. Repeating the last pick number returns the previous step unchanged.
func (w *DialogueGraphWalker) Choose(sessionID string, pick DialoguePick) (DialogueStep, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, ok := w.sessions[sessionID]
	if !ok {
		return DialogueStep{}, ErrSessionNotFound
	}
	if !session.active {
		return DialogueStep{}, ErrSessionEnded
	}

	if pick.Number == session.lastPick {
		if session.hasLastStep {
			return copyStep(session.lastStep), nil
		}
		return DialogueStep{}, ErrPickOrder
	}
	if pick.Number != session.lastPick+1 {
		return DialogueStep{}, ErrPickOrder
	}

	node, ok := w.nodes[session.nodeID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}
	choiceIndex := pick.Choice - 1
	if choiceIndex < 0 || choiceIndex >= len(node.Choices) || !choiceAvailable(session, node.Choices[choiceIndex]) {
		return DialogueStep{}, ErrChoiceUnavailable
	}

	step, err := w.moveToNode(session, node.Choices[choiceIndex].Next, 0)
	if err != nil {
		return DialogueStep{}, err
	}
	session.lastPick = pick.Number
	session.lastStep = copyStep(step)
	session.hasLastStep = true
	return copyStep(step), nil
}

// Advance takes the first satisfied choice in declaration order.
func (w *DialogueGraphWalker) Advance(sessionID string) (DialogueStep, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, ok := w.sessions[sessionID]
	if !ok {
		return DialogueStep{}, ErrSessionNotFound
	}
	if !session.active {
		return DialogueStep{}, ErrSessionEnded
	}

	node, ok := w.nodes[session.nodeID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}

	chosen := -1
	rejected := 0
	for index, choice := range node.Choices {
		if choiceAvailable(session, choice) {
			chosen = index
			break
		}
		rejected++
	}

	if chosen < 0 {
		if !w.spendBudget(session, rejected) {
			w.closeSession(session)
			return DialogueStep{}, ErrNodeBudget
		}
		return DialogueStep{}, ErrChoiceUnavailable
	}

	step, err := w.moveToNode(session, node.Choices[chosen].Next, rejected)
	if err != nil {
		return DialogueStep{}, err
	}
	session.lastPick++
	session.lastStep = copyStep(step)
	session.hasLastStep = true
	return copyStep(step), nil
}

// End closes one session without consuming unplayed lines.
func (w *DialogueGraphWalker) End(sessionID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, ok := w.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	w.closeSession(session)
	return nil
}

// Visited returns the node identifiers a session has entered.
func (w *DialogueGraphWalker) Visited(sessionID string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	session, ok := w.sessions[sessionID]
	if !ok {
		return nil
	}
	return append([]string(nil), session.visited...)
}

// ConsumedLines returns every one-time line consumed so far.
func (w *DialogueGraphWalker) ConsumedLines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return sortedSetKeys(w.consumed)
}

// Stats reports graph and traversal counters.
func (w *DialogueGraphWalker) Stats() DialogueStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.statsLocked()
}

func (w *DialogueGraphWalker) statsLocked() DialogueStats {
	stats := DialogueStats{
		Nodes:         len(w.nodes),
		Sessions:      len(w.sessions),
		ConsumedLines: len(w.consumed),
	}
	for _, session := range w.sessions {
		stats.Steps += session.steps
		stats.Fallbacks += session.fallbacks
		if session.active {
			stats.ActiveSessions++
		} else {
			stats.EndedSessions++
		}
	}
	return stats
}

// Snapshot exports nodes, sessions and consumed one-time lines.
func (w *DialogueGraphWalker) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	snapshot := dialogueSnapshot{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   w.cfg,
		Nodes:    make([]DialogueNode, 0, len(w.nodeOrder)),
		Sessions: make([]dialogueSessionSnapshot, 0, len(w.sessions)),
		Consumed: sortedSetKeys(w.consumed),
		Stats:    w.statsLocked(),
	}
	for _, nodeID := range w.nodeOrder {
		node, ok := w.nodes[nodeID]
		if ok {
			snapshot.Nodes = append(snapshot.Nodes, copyNode(node))
		}
	}

	sessionIDs := make([]string, 0, len(w.sessions))
	for sessionID := range w.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)
	for _, sessionID := range sessionIDs {
		session := w.sessions[sessionID]
		snapshot.Sessions = append(snapshot.Sessions, dialogueSessionSnapshot{
			SessionID:   session.id,
			NodeID:      session.nodeID,
			Active:      session.active,
			Flags:       sortedSetKeys(session.flags),
			Visited:     append([]string(nil), session.visited...),
			Consumed:    sortedSetKeys(session.consumedSet),
			Steps:       session.steps,
			LastPick:    session.lastPick,
			LastStep:    copyStep(session.lastStep),
			HasLastStep: session.hasLastStep,
			CycleDepth:  session.cycleDepth,
			BudgetLeft:  session.budgetLeft,
			FreeBudget:  session.freeBudget,
			Fallbacks:   session.fallbacks,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the whole walker state from a snapshot.
func (w *DialogueGraphWalker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot dialogueSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored, err := buildRestoredWalker(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = restored.cfg
	w.nodes = restored.nodes
	w.nodeOrder = restored.nodeOrder
	w.lineIDs = restored.lineIDs
	w.sessions = restored.sessions
	w.consumed = restored.consumed
	return nil
}

const (
	snapshotFormat  = "dialogue-graph-walker"
	snapshotVersion = 1
)

type dialogueSnapshot struct {
	Format   string                    `json:"format"`
	Version  int                       `json:"version"`
	Config   DialogueConfig            `json:"config"`
	Nodes    []DialogueNode            `json:"nodes"`
	Sessions []dialogueSessionSnapshot `json:"sessions"`
	Consumed []string                  `json:"consumed"`
	Stats    DialogueStats             `json:"stats"`
}

type dialogueSessionSnapshot struct {
	SessionID   string       `json:"session_id"`
	NodeID      string       `json:"node_id"`
	Active      bool         `json:"active"`
	Flags       []string     `json:"flags"`
	Visited     []string     `json:"visited"`
	Consumed    []string     `json:"consumed"`
	Steps       int          `json:"steps"`
	LastPick    int          `json:"last_pick"`
	LastStep    DialogueStep `json:"last_step"`
	HasLastStep bool         `json:"has_last_step"`
	CycleDepth  int          `json:"cycle_depth"`
	BudgetLeft  int          `json:"budget_left"`
	FreeBudget  bool         `json:"free_budget"`
	Fallbacks   int          `json:"fallbacks"`
}

func buildRestoredWalker(snapshot dialogueSnapshot) (*DialogueGraphWalker, error) {
	restored := NewDialogueGraphWalker(snapshot.Config)
	lineOneTime := make(map[string]bool)

	for _, node := range snapshot.Nodes {
		if err := restored.addNodeLocked(node); err != nil {
			return nil, err
		}
		stored := restored.nodes[node.NodeID]
		for _, line := range stored.Lines {
			lineOneTime[line.LineID] = line.OneTime
		}
	}

	for _, lineID := range snapshot.Consumed {
		if isBlank(lineID) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := restored.consumed[lineID]; duplicate {
			return nil, ErrBadSnapshot
		}
		oneTime, ok := lineOneTime[lineID]
		if !ok || !oneTime {
			return nil, ErrBadSnapshot
		}
		restored.consumed[lineID] = struct{}{}
	}

	for _, source := range snapshot.Sessions {
		if isBlank(source.SessionID) {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := restored.sessions[source.SessionID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.nodes[source.NodeID]; !ok {
			return nil, ErrBadSnapshot
		}
		if source.Steps < 0 || source.LastPick < 0 || source.CycleDepth < 0 || source.BudgetLeft < 0 || source.Fallbacks < 0 {
			return nil, ErrBadSnapshot
		}
		if snapshot.Config.MaxNodesPerSession <= 0 {
			if source.BudgetLeft != 0 || source.FreeBudget != true {
				return nil, ErrBadSnapshot
			}
		} else {
			if source.BudgetLeft > snapshot.Config.MaxNodesPerSession {
				return nil, ErrBadSnapshot
			}
			if source.FreeBudget {
				return nil, ErrBadSnapshot
			}
		}

		session := &dialogueSessionState{
			id:          source.SessionID,
			nodeID:      source.NodeID,
			active:      source.Active,
			flags:       make(map[string]struct{}, len(source.Flags)),
			visited:     make([]string, 0, len(source.Visited)),
			visitedSet:  make(map[string]struct{}, len(source.Visited)),
			consumedSet: make(map[string]struct{}, len(source.Consumed)),
			steps:       source.Steps,
			lastPick:    source.LastPick,
			lastStep:    copyStep(source.LastStep),
			hasLastStep: source.HasLastStep,
			cycleDepth:  source.CycleDepth,
			budgetLeft:  source.BudgetLeft,
			freeBudget:  source.FreeBudget,
			fallbacks:   source.Fallbacks,
		}
		for _, flag := range source.Flags {
			session.flags[flag] = struct{}{}
		}
		for _, nodeID := range source.Visited {
			if isBlank(nodeID) {
				return nil, ErrBadSnapshot
			}
			if _, ok := restored.nodes[nodeID]; !ok {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := session.visitedSet[nodeID]; duplicate {
				return nil, ErrBadSnapshot
			}
			session.visitedSet[nodeID] = struct{}{}
			session.visited = append(session.visited, nodeID)
		}
		for _, lineID := range source.Consumed {
			if isBlank(lineID) {
				return nil, ErrBadSnapshot
			}
			if _, ok := restored.consumed[lineID]; !ok {
				return nil, ErrBadSnapshot
			}
			if _, duplicate := session.consumedSet[lineID]; duplicate {
				return nil, ErrBadSnapshot
			}
			session.consumedSet[lineID] = struct{}{}
		}
		restored.sessions[session.id] = session
	}

	if snapshot.Stats != restored.statsLocked() {
		return nil, ErrBadSnapshot
	}
	return restored, nil
}

func (w *DialogueGraphWalker) moveToNode(session *dialogueSessionState, targetID string, rejected int) (DialogueStep, error) {
	current, ok := w.nodes[session.nodeID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}
	target, ok := w.nodes[targetID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}

	depth := 0
	if _, seen := session.visitedSet[targetID]; seen {
		depth = session.cycleDepth + 1
	}
	exceedsDepth := w.cfg.MaxCycleDepth > 0 && depth > w.cfg.MaxCycleDepth

	if !exceedsDepth {
		if !w.spendBudget(session, rejected+1) {
			w.closeSession(session)
			return DialogueStep{}, ErrNodeBudget
		}
		return w.enterNode(session, target, depth, false), nil
	}

	fallbackID := current.Fallback
	if isBlank(fallbackID) {
		if !w.spendBudget(session, rejected) {
			w.closeSession(session)
			return DialogueStep{}, ErrNodeBudget
		}
		session.fallbacks++
		endStep := w.stepWithoutEntry(session, true)
		w.closeSession(session)
		endStep.Ended = true
		return endStep, nil
	}
	fallback, ok := w.nodes[fallbackID]
	if !ok {
		return DialogueStep{}, ErrNodeNotFound
	}
	if _, seen := session.visitedSet[fallbackID]; seen {
		if !w.spendBudget(session, rejected) {
			w.closeSession(session)
			return DialogueStep{}, ErrNodeBudget
		}
		session.fallbacks++
		endStep := w.stepWithoutEntry(session, true)
		w.closeSession(session)
		endStep.Ended = true
		return endStep, nil
	}

	if !w.spendBudget(session, rejected+1) {
		w.closeSession(session)
		return DialogueStep{}, ErrNodeBudget
	}
	session.fallbacks++
	return w.enterNode(session, fallback, 0, true), nil
}

func (w *DialogueGraphWalker) enterNode(session *dialogueSessionState, node DialogueNode, depth int, fallback bool) DialogueStep {
	session.nodeID = node.NodeID
	session.cycleDepth = depth
	if _, seen := session.visitedSet[node.NodeID]; !seen {
		session.visitedSet[node.NodeID] = struct{}{}
		session.visited = append(session.visited, node.NodeID)
	}
	for _, flag := range node.Grants {
		session.flags[flag] = struct{}{}
	}

	lines := make([]DialogueLine, 0, len(node.Lines))
	for _, line := range node.Lines {
		if line.OneTime {
			if _, consumed := w.consumed[line.LineID]; consumed {
				continue
			}
			w.consumed[line.LineID] = struct{}{}
			session.consumedSet[line.LineID] = struct{}{}
		}
		lines = append(lines, copyLine(line))
	}

	session.steps++
	step := DialogueStep{
		SessionID: session.id,
		NodeID:    node.NodeID,
		Lines:     lines,
		Choices:   availableChoices(session, node),
		Flags:     sortedSetKeys(session.flags),
		Fallback:  fallback,
	}
	if len(node.Choices) == 0 {
		w.closeSession(session)
		step.Ended = true
	} else {
		step.Ended = !session.active
	}
	return copyStep(step)
}

func (w *DialogueGraphWalker) stepWithoutEntry(session *dialogueSessionState, fallback bool) DialogueStep {
	return DialogueStep{
		SessionID: session.id,
		NodeID:    session.nodeID,
		Flags:     sortedSetKeys(session.flags),
		Ended:     !session.active,
		Fallback:  fallback,
	}
}

func (w *DialogueGraphWalker) spendBudget(session *dialogueSessionState, points int) bool {
	if points < 0 {
		return false
	}
	if session.freeBudget {
		return true
	}
	if points > session.budgetLeft {
		session.budgetLeft = 0
		return false
	}
	session.budgetLeft -= points
	return true
}

func (w *DialogueGraphWalker) closeSession(session *dialogueSessionState) {
	session.active = false
}

func availableChoices(session *dialogueSessionState, node DialogueNode) []DialogueChoice {
	var choices []DialogueChoice
	for _, choice := range node.Choices {
		if choiceAvailable(session, choice) {
			choices = append(choices, copyChoice(choice))
		}
	}
	return choices
}

func choiceAvailable(session *dialogueSessionState, choice DialogueChoice) bool {
	for _, flag := range choice.Requires {
		if _, ok := session.flags[flag]; !ok {
			return false
		}
	}
	return true
}

func observableSession(session *dialogueSessionState) DialogueSession {
	return DialogueSession{
		SessionID: session.id,
		NodeID:    session.nodeID,
		Active:    session.active,
		Flags:     sortedSetKeys(session.flags),
		Visited:   append([]string(nil), session.visited...),
		Consumed:  sortedSetKeys(session.consumedSet),
		Steps:     session.steps,
		LastPick:  session.lastPick,
	}
}

func sortedSetKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func copyNode(node DialogueNode) DialogueNode {
	var lines []DialogueLine
	if node.Lines != nil {
		lines = make([]DialogueLine, len(node.Lines))
		for index, line := range node.Lines {
			lines[index] = copyLine(line)
		}
	}
	var choices []DialogueChoice
	if node.Choices != nil {
		choices = make([]DialogueChoice, len(node.Choices))
		for index, choice := range node.Choices {
			choices[index] = copyChoice(choice)
		}
	}
	return DialogueNode{
		NodeID:   node.NodeID,
		Lines:    lines,
		Choices:  choices,
		Grants:   append([]string(nil), node.Grants...),
		Fallback: node.Fallback,
	}
}

func copyLine(line DialogueLine) DialogueLine {
	return line
}

func copyChoice(choice DialogueChoice) DialogueChoice {
	return DialogueChoice{
		ChoiceID: choice.ChoiceID,
		Next:     choice.Next,
		Requires: append([]string(nil), choice.Requires...),
	}
}

func copyStep(step DialogueStep) DialogueStep {
	var lines []DialogueLine
	if step.Lines != nil {
		lines = make([]DialogueLine, len(step.Lines))
		for index, line := range step.Lines {
			lines[index] = copyLine(line)
		}
	}
	var choices []DialogueChoice
	if step.Choices != nil {
		choices = make([]DialogueChoice, len(step.Choices))
		for index, choice := range step.Choices {
			choices[index] = copyChoice(choice)
		}
	}
	return DialogueStep{
		SessionID: step.SessionID,
		NodeID:    step.NodeID,
		Lines:     lines,
		Choices:   choices,
		Flags:     append([]string(nil), step.Flags...),
		Ended:     step.Ended,
		Fallback:  step.Fallback,
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
