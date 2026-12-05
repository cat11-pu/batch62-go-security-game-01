package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-08"
)

func newDialogueWalker(cfg impl.DialogueConfig) *impl.DialogueGraphWalker {
	return impl.NewDialogueGraphWalker(cfg)
}

func dialogueLimits() impl.DialogueConfig {
	return impl.DialogueConfig{MaxNodesPerSession: 20, MaxCycleDepth: 2}
}

func mustAddDialogueNode(t *testing.T, w *impl.DialogueGraphWalker, node impl.DialogueNode) {
	t.Helper()
	if err := w.AddNode(node); err != nil {
		t.Fatalf("AddNode(%q) failed: %v", node.NodeID, err)
	}
}

func mustStartDialogue(t *testing.T, w *impl.DialogueGraphWalker, sessionID, nodeID string) impl.DialogueStep {
	t.Helper()
	step, err := w.Start(sessionID, nodeID)
	if err != nil {
		t.Fatalf("Start(%q, %q) failed: %v", sessionID, nodeID, err)
	}
	return step
}

func mustChooseBranch(t *testing.T, w *impl.DialogueGraphWalker, sessionID string, number, choice int) impl.DialogueStep {
	t.Helper()
	step, err := w.Choose(sessionID, impl.DialoguePick{Number: number, Choice: choice})
	if err != nil {
		t.Fatalf("Choose(%q, %d, %d) failed: %v", sessionID, number, choice, err)
	}
	return step
}

func mustDialogueSession(t *testing.T, w *impl.DialogueGraphWalker, sessionID string) impl.DialogueSession {
	t.Helper()
	session, ok := w.Current(sessionID)
	if !ok {
		t.Fatalf("Current(%q) reported a missing session", sessionID)
	}
	return session
}

func containsIdentifier(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func choiceIDs(choices []impl.DialogueChoice) []string {
	ids := make([]string, 0, len(choices))
	for _, choice := range choices {
		ids = append(ids, choice.ChoiceID)
	}
	return ids
}

func TestAddNodeValidatesAndRejectsDuplicates(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	if err := w.AddNode(impl.DialogueNode{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	if err := w.AddNode(impl.DialogueNode{
		NodeID: "node-a",
		Lines:  []impl.DialogueLine{{LineID: "", Text: "hello"}},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank line error = %v, want ErrInvalidRequest", err)
	}
	if err := w.AddNode(impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: ""}},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank next error = %v, want ErrInvalidRequest", err)
	}
	node := impl.DialogueNode{
		NodeID:  "node-a",
		Lines:   []impl.DialogueLine{{LineID: "line-a", Text: "start"}},
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	}
	mustAddDialogueNode(t, w, node)
	if err := w.AddNode(node); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node error = %v, want ErrNodeExists", err)
	}
	if err := w.AddNode(impl.DialogueNode{
		NodeID: "node-b",
		Lines:  []impl.DialogueLine{{LineID: "line-a", Text: "duplicate"}},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("reused line error = %v, want ErrInvalidRequest", err)
	}
	stored, ok := w.Node("node-a")
	if !ok || len(stored.Choices) != 1 || stored.Choices[0].Next != "node-b" {
		t.Fatalf("Node(node-a) = %+v/%v, want the registered node", stored, ok)
	}
	if _, ok := w.Node("node-ghost"); ok {
		t.Fatal("Node reported a missing node")
	}
}

func TestStartValidatesAndOpensSession(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-end"})
	if _, err := w.Start("", "node-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Start("s1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank node error = %v, want ErrInvalidRequest", err)
	}
	if _, err := w.Start("s1", "node-ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node error = %v, want ErrNodeNotFound", err)
	}
	step := mustStartDialogue(t, w, "s1", "node-a")
	if step.NodeID != "node-a" || step.Ended {
		t.Fatalf("start step = %+v, want an open node-a step", step)
	}
	session := mustDialogueSession(t, w, "s1")
	if !session.Active || session.NodeID != "node-a" || session.Steps != 1 || session.LastPick != 0 {
		t.Fatalf("session = %+v, want an active first step", session)
	}
	if !reflect.DeepEqual(session.Visited, []string{"node-a"}) {
		t.Fatalf("visited = %v, want node-a", session.Visited)
	}
	if _, err := w.Start("s1", "node-a"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	endStep := mustStartDialogue(t, w, "s2", "node-end")
	if !endStep.Ended {
		t.Fatalf("terminal start = %+v, want an ended step", endStep)
	}
	if session := mustDialogueSession(t, w, "s2"); session.Active {
		t.Fatalf("terminal session = %+v, want inactive", session)
	}
	if stats := w.Stats(); stats.Sessions != 2 {
		t.Fatalf("sessions = %d, want 2", stats.Sessions)
	}
}

func TestStartConsumesOneTimeLines(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID: "node-a",
		Lines: []impl.DialogueLine{
			{LineID: "line-plain", Text: "again"},
			{LineID: "line-once", Text: "only once", OneTime: true},
		},
	})
	first := mustStartDialogue(t, w, "s1", "node-a")
	if len(first.Lines) != 2 {
		t.Fatalf("first lines = %+v, want both lines", first.Lines)
	}
	if consumed := w.ConsumedLines(); !reflect.DeepEqual(consumed, []string{"line-once"}) {
		t.Fatalf("consumed lines = %v, want line-once", consumed)
	}
	second := mustStartDialogue(t, w, "s2", "node-a")
	if len(second.Lines) != 1 || second.Lines[0].LineID != "line-plain" {
		t.Fatalf("second lines = %+v, want only the repeatable line", second.Lines)
	}
	if consumed := w.ConsumedLines(); len(consumed) != 1 {
		t.Fatalf("consumed lines after replay = %v, want one", consumed)
	}
	session := mustDialogueSession(t, w, "s2")
	if len(session.Consumed) != 0 {
		t.Fatalf("session consumed = %v, want none for the second session", session.Consumed)
	}
}

func TestAvailableFiltersByFlagsInDeclarationOrder(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-b"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID: "node-a",
		Grants: []string{"key"},
		Choices: []impl.DialogueChoice{
			{ChoiceID: "c1", Next: "node-b", Requires: []string{"key"}},
			{ChoiceID: "c2", Next: "node-b", Requires: []string{"other"}},
			{ChoiceID: "c3", Next: "node-b"},
		},
	})
	step := mustStartDialogue(t, w, "s1", "node-a")
	if got := choiceIDs(step.Choices); !reflect.DeepEqual(got, []string{"c1", "c3"}) {
		t.Fatalf("step choices = %v, want c1 and c3", got)
	}
	if got := choiceIDs(w.Available("s1")); !reflect.DeepEqual(got, []string{"c1", "c3"}) {
		t.Fatalf("available choices = %v, want c1 and c3", got)
	}
	session := mustDialogueSession(t, w, "s1")
	if !containsIdentifier(session.Flags, "key") {
		t.Fatalf("flags = %v, want key", session.Flags)
	}
}

func TestChooseAdvancesAndGrantsFlags(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-c"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-b",
		Lines:   []impl.DialogueLine{{LineID: "line-b", Text: "branch"}},
		Grants:  []string{"b-flag"},
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-c"}},
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Grants:  []string{"key"},
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	step := mustChooseBranch(t, w, "s1", 1, 1)
	if step.NodeID != "node-b" || step.Ended || step.Fallback {
		t.Fatalf("chosen step = %+v, want an open node-b step", step)
	}
	if len(step.Lines) != 1 || step.Lines[0].LineID != "line-b" {
		t.Fatalf("chosen lines = %+v, want line-b", step.Lines)
	}
	if !containsIdentifier(step.Flags, "key") || !containsIdentifier(step.Flags, "b-flag") {
		t.Fatalf("flags = %v, want key and b-flag", step.Flags)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.NodeID != "node-b" || session.Steps != 2 || session.LastPick != 1 {
		t.Fatalf("session = %+v, want node-b after one pick", session)
	}
	if !reflect.DeepEqual(session.Visited, []string{"node-a", "node-b"}) {
		t.Fatalf("visited = %v, want node-a and node-b", session.Visited)
	}
}

func TestChooseRejectsUnavailableChoices(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-b"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID: "node-a",
		Grants: []string{"key"},
		Choices: []impl.DialogueChoice{
			{ChoiceID: "c1", Next: "node-b", Requires: []string{"key"}},
			{ChoiceID: "c2", Next: "node-b", Requires: []string{"other"}},
		},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	if _, err := w.Choose("s1", impl.DialoguePick{Number: 1, Choice: 2}); !errors.Is(err, impl.ErrChoiceUnavailable) {
		t.Fatalf("locked choice error = %v, want ErrChoiceUnavailable", err)
	}
	if _, err := w.Choose("s1", impl.DialoguePick{Number: 1, Choice: 3}); !errors.Is(err, impl.ErrChoiceUnavailable) {
		t.Fatalf("out of range choice error = %v, want ErrChoiceUnavailable", err)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.NodeID != "node-a" || session.Steps != 1 || session.LastPick != 0 {
		t.Fatalf("session after rejected choices = %+v, want no progress", session)
	}
}

func TestChooseIsIdempotentByPickNumber(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-c"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-b",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-c"}},
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	first := mustChooseBranch(t, w, "s1", 1, 1)
	if first.NodeID != "node-b" {
		t.Fatalf("first pick = %+v, want node-b", first)
	}
	again := mustChooseBranch(t, w, "s1", 1, 1)
	if again.NodeID != "node-b" {
		t.Fatalf("repeated pick = %+v, want the cached node-b step", again)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.NodeID != "node-b" || session.Steps != 2 || session.LastPick != 1 {
		t.Fatalf("session after repeated pick = %+v, want no extra advance", session)
	}
	if _, err := w.Choose("s1", impl.DialoguePick{Number: 3, Choice: 1}); !errors.Is(err, impl.ErrPickOrder) {
		t.Fatalf("skipped pick error = %v, want ErrPickOrder", err)
	}
	next := mustChooseBranch(t, w, "s1", 2, 1)
	if next.NodeID != "node-c" || !next.Ended {
		t.Fatalf("second pick = %+v, want the terminal node-c step", next)
	}
}

func TestAdvanceSelectsFirstSatisfiedChoice(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-b"})
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-c"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID: "node-a",
		Grants: []string{"key"},
		Choices: []impl.DialogueChoice{
			{ChoiceID: "c1", Next: "node-c", Requires: []string{"other"}},
			{ChoiceID: "c2", Next: "node-b", Requires: []string{"key"}},
			{ChoiceID: "c3", Next: "node-c"},
		},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	step, err := w.Advance("s1")
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if step.NodeID != "node-b" {
		t.Fatalf("advanced to %q, want node-b from the first satisfied edge", step.NodeID)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.LastPick != 1 || session.Steps != 2 {
		t.Fatalf("session = %+v, want one automatic pick", session)
	}
}

func TestCycleDepthRedirectsToFallback(t *testing.T) {
	cfg := dialogueLimits()
	cfg.MaxCycleDepth = 1
	w := newDialogueWalker(cfg)
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-fallback"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:   "node-b",
		Choices:  []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-a"}},
		Fallback: "node-fallback",
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:   "node-a",
		Choices:  []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
		Fallback: "node-fallback",
	})
	mustStartDialogue(t, w, "s1", "node-a")
	mustChooseBranch(t, w, "s1", 1, 1)
	mustChooseBranch(t, w, "s1", 2, 1)
	step := mustChooseBranch(t, w, "s1", 3, 1)
	if !step.Fallback || step.NodeID != "node-fallback" {
		t.Fatalf("cycle step = %+v, want the fallback node", step)
	}
	if !step.Ended {
		t.Fatalf("fallback step = %+v, want an ended session", step)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.Active {
		t.Fatalf("session = %+v, want inactive after fallback", session)
	}
	if stats := w.Stats(); stats.Fallbacks != 1 {
		t.Fatalf("fallback count = %d, want 1", stats.Fallbacks)
	}
}

func TestNodeBudgetEndsSession(t *testing.T) {
	cfg := dialogueLimits()
	cfg.MaxNodesPerSession = 2
	w := newDialogueWalker(cfg)
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-c"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-b",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-c"}},
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	mustChooseBranch(t, w, "s1", 1, 1)
	if _, err := w.Choose("s1", impl.DialoguePick{Number: 2, Choice: 1}); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("over budget error = %v, want ErrNodeBudget", err)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.NodeID != "node-b" || session.Active {
		t.Fatalf("session = %+v, want node-b and inactive", session)
	}
	if stats := w.Stats(); stats.EndedSessions != 1 {
		t.Fatalf("ended sessions = %d, want 1", stats.EndedSessions)
	}
}

func TestEndClosesSessionWithoutReopening(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-b"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	if err := w.End("s1"); err != nil {
		t.Fatalf("End(s1) failed: %v", err)
	}
	if session := mustDialogueSession(t, w, "s1"); session.Active {
		t.Fatalf("session = %+v, want inactive", session)
	}
	if _, err := w.Choose("s1", impl.DialoguePick{Number: 1, Choice: 1}); !errors.Is(err, impl.ErrSessionEnded) {
		t.Fatalf("choose after end error = %v, want ErrSessionEnded", err)
	}
	if err := w.End("s1"); err != nil {
		t.Fatalf("second End(s1) failed: %v", err)
	}
	if _, err := w.Start("s1", "node-a"); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("restart error = %v, want ErrSessionExists", err)
	}
}

func TestSnapshotRestorePreservesSession(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-c"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-b",
		Grants:  []string{"b-flag"},
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-c"}},
	})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Lines:   []impl.DialogueLine{{LineID: "line-once", Text: "once", OneTime: true}},
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	mustChooseBranch(t, w, "s1", 1, 1)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDialogueWalker(impl.DialogueConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != w.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), w.Config())
	}
	if restored.Stats() != w.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), w.Stats())
	}
	if _, ok := restored.Node("node-b"); !ok {
		t.Fatal("restored walker lost node-b")
	}
	if consumed := restored.ConsumedLines(); !reflect.DeepEqual(consumed, []string{"line-once"}) {
		t.Fatalf("restored consumed lines = %v, want line-once", consumed)
	}
	session := mustDialogueSession(t, restored, "s1")
	if session.NodeID != "node-b" || session.LastPick != 1 || session.Steps != 2 {
		t.Fatalf("restored session = %+v, want node-b after one pick", session)
	}
	if !containsIdentifier(session.Flags, "b-flag") {
		t.Fatalf("restored flags = %v, want b-flag", session.Flags)
	}
	step := mustChooseBranch(t, restored, "s1", 2, 1)
	if step.NodeID != "node-c" || !step.Ended {
		t.Fatalf("step after restore = %+v, want node-c", step)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty restore error = %v, want ErrBadSnapshot", err)
	}
	session := mustDialogueSession(t, w, "s1")
	if session.NodeID != "node-a" || session.Steps != 1 {
		t.Fatalf("session after bad restore = %+v, want the original state", session)
	}
	if _, ok := w.Node("node-a"); !ok {
		t.Fatal("node lost after bad restore")
	}
}

func TestStatsCountsDialogueProgress(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-b"})
	mustAddDialogueNode(t, w, impl.DialogueNode{
		NodeID:  "node-a",
		Choices: []impl.DialogueChoice{{ChoiceID: "c1", Next: "node-b"}},
	})
	mustStartDialogue(t, w, "s1", "node-a")
	mustChooseBranch(t, w, "s1", 1, 1)
	mustStartDialogue(t, w, "s2", "node-a")
	stats := w.Stats()
	if stats.Nodes != 2 || stats.Sessions != 2 || stats.ActiveSessions != 1 {
		t.Fatalf("stats = %+v, want two nodes, two sessions and one active", stats)
	}
	if stats.Steps != 3 || stats.EndedSessions != 1 || stats.Fallbacks != 0 {
		t.Fatalf("progress stats = %+v, want three steps and one ended session", stats)
	}
}

func TestConcurrentStartOpensOneSession(t *testing.T) {
	w := newDialogueWalker(dialogueLimits())
	mustAddDialogueNode(t, w, impl.DialogueNode{NodeID: "node-a"})

	const workers = 32
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := w.Start("s1", "node-a")
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	opened := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			opened++
		case errors.Is(err, impl.ErrSessionExists):
			rejected++
		default:
			t.Fatalf("unexpected start error = %v", err)
		}
	}
	if opened != 1 || rejected != workers-1 {
		t.Fatalf("opened/rejected = %d/%d, want 1/%d", opened, rejected, workers-1)
	}
	if stats := w.Stats(); stats.Sessions != 1 || stats.EndedSessions != 1 {
		t.Fatalf("stats after concurrent start = %+v, want one ended session", stats)
	}
}
