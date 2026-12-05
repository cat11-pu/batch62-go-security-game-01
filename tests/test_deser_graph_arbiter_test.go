package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-03"
)

func newDeserArbiter(maxObjects, maxReferences, maxDepth int) *impl.DeserGraphArbiter {
	return impl.NewDeserGraphArbiter(impl.DeserConfig{
		AllowedTypes:   []string{"Root", "Mid", "Leaf", "Danger"},
		DangerousTypes: []string{"Danger"},
		MaxObjects:     maxObjects,
		MaxReferences:  maxReferences,
		MaxDepth:       maxDepth,
	})
}

func deserField(name, typeName string) impl.DeserTypeField {
	return impl.DeserTypeField{Name: name, Type: typeName}
}

func deserType(name string, fields ...impl.DeserTypeField) impl.DeserType {
	return impl.DeserType{Name: name, Fields: fields}
}

func deserLink(field string, target int) impl.DeserLink {
	return impl.DeserLink{Field: field, Target: target}
}

func deserObject(id int, typeName string, links ...impl.DeserLink) impl.DeserObject {
	return impl.DeserObject{ID: id, Type: typeName, Links: links}
}

func rootToLeafStream() impl.DeserStream {
	return impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("child", "Leaf")),
			deserType("Leaf"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("child", 2)),
			deserObject(2, "Leaf"),
			deserObject(3, "Leaf"),
		},
		Entry: 1,
	}
}

func dangerousChainStream() impl.DeserStream {
	return impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("child", "Mid")),
			deserType("Mid", deserField("child", "Danger")),
			deserType("Danger"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("child", 2)),
			deserObject(2, "Mid", deserLink("child", 3)),
			deserObject(3, "Danger"),
		},
		Entry: 1,
	}
}

func TestConfigAndLookup(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	cfg := a.Config()
	if cfg.MaxObjects != 10 || cfg.MaxReferences != 10 || cfg.MaxDepth != 4 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if allowed := a.AllowedTypes(); !reflect.DeepEqual(allowed, []string{"Danger", "Leaf", "Mid", "Root"}) {
		t.Fatalf("AllowedTypes = %v, want the sorted whitelist", allowed)
	}
	if dangerous := a.DangerousTypes(); !reflect.DeepEqual(dangerous, []string{"Danger"}) {
		t.Fatalf("DangerousTypes = %v, want [Danger]", dangerous)
	}
	if allowed, dangerous := a.LookupType("Root"); !allowed || dangerous {
		t.Fatalf("LookupType(Root) = %v/%v, want allowed and not dangerous", allowed, dangerous)
	}
	if allowed, dangerous := a.LookupType("Danger"); !allowed || !dangerous {
		t.Fatalf("LookupType(Danger) = %v/%v, want allowed and dangerous", allowed, dangerous)
	}
	if allowed, dangerous := a.LookupType("Ghost"); allowed || dangerous {
		t.Fatalf("LookupType(Ghost) = %v/%v, want unknown", allowed, dangerous)
	}
	stream := impl.DeserStream{
		Types:   []impl.DeserType{deserType("Root")},
		Objects: []impl.DeserObject{deserObject(1, "Root")},
		Entry:   1,
	}
	verdict, err := a.Adjudicate(stream)
	if err != nil || !verdict.Accepted || verdict.Objects != 1 || verdict.Edges != 0 {
		t.Fatalf("Adjudicate = %+v/%v, want an accepted single object", verdict, err)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Accepted != 1 || stats.Rejected != 0 || stats.LastObjects != 1 {
		t.Fatalf("stats = %+v, want one accepted stream", stats)
	}
}

func TestAdjudicateAcceptsGraphAndReachable(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := rootToLeafStream()
	verdict, err := a.Adjudicate(stream)
	if err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	if !verdict.Accepted || verdict.Entry != 1 || verdict.Objects != 3 || verdict.Edges != 1 || len(verdict.Path) != 0 {
		t.Fatalf("verdict = %+v, want an accepted graph of three objects and one edge", verdict)
	}
	edges, err := a.CheckReferences(stream)
	if err != nil || edges != 1 {
		t.Fatalf("CheckReferences = %d/%v, want one edge", edges, err)
	}
	reachable, err := a.Reachable(stream)
	if err != nil || !reflect.DeepEqual(reachable, []int{1, 2}) {
		t.Fatalf("Reachable = %v/%v, want [1 2]", reachable, err)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Accepted != 1 || stats.LastObjects != 3 || stats.LastEdges != 1 {
		t.Fatalf("stats = %+v, want one accepted three-object graph", stats)
	}
}

func TestAdjudicateRejectsUnknownType(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types:   []impl.DeserType{deserType("Leaf")},
		Objects: []impl.DeserObject{deserObject(1, "Ghost")},
		Entry:   1,
	}
	verdict, err := a.Adjudicate(stream)
	if !errors.Is(err, impl.ErrUnknownType) {
		t.Fatalf("unknown type error = %v, want ErrUnknownType", err)
	}
	if verdict.Accepted || verdict.Objects != 1 {
		t.Fatalf("verdict = %+v, want a rejected one-object stream", verdict)
	}
	if stats := a.Stats(); stats.Rejected != 1 || stats.Accepted != 0 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAdjudicateRejectsTypeNotAllowed(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types:   []impl.DeserType{deserType("Evil")},
		Objects: []impl.DeserObject{deserObject(1, "Evil")},
		Entry:   1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrTypeNotAllowed) {
		t.Fatalf("disallowed type error = %v, want ErrTypeNotAllowed", err)
	}
}

func TestAdjudicateRejectsUndefinedReference(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("child", "Leaf")),
			deserType("Leaf"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("child", 99)),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrBadReference) {
		t.Fatalf("undefined reference error = %v, want ErrBadReference", err)
	}
}

func TestAdjudicateRejectsForwardReference(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("first", "Leaf"), deserField("second", "Leaf")),
			deserType("Leaf"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("first", 2), deserLink("second", 3)),
			deserObject(2, "Leaf"),
			deserObject(3, "Leaf"),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrBadReference) {
		t.Fatalf("forward reference error = %v, want ErrBadReference", err)
	}
}

func TestAdjudicateRejectsDuplicateObjectID(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{deserType("Leaf")},
		Objects: []impl.DeserObject{
			deserObject(1, "Leaf"),
			deserObject(1, "Leaf"),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrDuplicateObject) {
		t.Fatalf("duplicate object error = %v, want ErrDuplicateObject", err)
	}
}

func TestAdjudicateRejectsUnknownField(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("child", "Leaf")),
			deserType("Leaf"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("extra", 2)),
			deserObject(2, "Leaf"),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrUnknownField) {
		t.Fatalf("unknown field error = %v, want ErrUnknownField", err)
	}
}

func TestAdjudicateRejectsDangerousReachable(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	verdict, err := a.Adjudicate(dangerousChainStream())
	if !errors.Is(err, impl.ErrDangerousReachable) {
		t.Fatalf("dangerous chain error = %v, want ErrDangerousReachable", err)
	}
	if verdict.Accepted || verdict.Objects != 3 || verdict.Edges != 2 {
		t.Fatalf("verdict = %+v, want a rejected three-object graph", verdict)
	}
	if !reflect.DeepEqual(verdict.Path, []string{"Root", "Mid", "Danger"}) {
		t.Fatalf("path = %v, want Root -> Mid -> Danger", verdict.Path)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Rejected != 1 || stats.Accepted != 0 || stats.LastObjects != 3 || stats.LastEdges != 2 {
		t.Fatalf("stats = %+v, want one rejected three-object graph", stats)
	}
}

func TestAdjudicateRejectsObjectBudget(t *testing.T) {
	a := newDeserArbiter(2, 10, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{deserType("Leaf")},
		Objects: []impl.DeserObject{
			deserObject(1, "Leaf"),
			deserObject(2, "Leaf"),
			deserObject(3, "Leaf"),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrObjectBudget) {
		t.Fatalf("object budget error = %v, want ErrObjectBudget", err)
	}
	if stats := a.Stats(); stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAdjudicateRejectsReferenceBudget(t *testing.T) {
	a := newDeserArbiter(10, 1, 4)
	stream := impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Leaf"),
			deserType("Root", deserField("first", "Leaf"), deserField("second", "Leaf")),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Leaf"),
			deserObject(2, "Leaf"),
			deserObject(3, "Root", deserLink("first", 1), deserLink("second", 2)),
		},
		Entry: 3,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrReferenceBudget) {
		t.Fatalf("reference budget error = %v, want ErrReferenceBudget", err)
	}
}

func TestAdjudicateRejectsDepthBudget(t *testing.T) {
	a := newDeserArbiter(10, 10, 1)
	stream := impl.DeserStream{
		Types: []impl.DeserType{
			deserType("Root", deserField("child", "Mid")),
			deserType("Mid", deserField("child", "Leaf")),
			deserType("Leaf"),
		},
		Objects: []impl.DeserObject{
			deserObject(1, "Root", deserLink("child", 2)),
			deserObject(2, "Mid", deserLink("child", 3)),
			deserObject(3, "Leaf"),
		},
		Entry: 1,
	}
	if _, err := a.Adjudicate(stream); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth budget error = %v, want ErrDepthBudget", err)
	}
	if _, err := a.Reachable(stream); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("Reachable depth budget error = %v, want ErrDepthBudget", err)
	}
}

func TestConcurrentAdjudicateDeterministic(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	stream := rootToLeafStream()
	const workers = 16
	var wg sync.WaitGroup
	verdicts := make(chan impl.DeserVerdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := a.Adjudicate(stream)
			verdicts <- verdict
			errs <- err
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent adjudication error = %v, want nil", err)
		}
	}
	for verdict := range verdicts {
		if !verdict.Accepted || verdict.Objects != 3 || verdict.Edges != 1 {
			t.Fatalf("concurrent verdict = %+v, want the same accepted graph", verdict)
		}
	}
	stats := a.Stats()
	if stats.Streams != workers || stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted streams", stats, workers)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	if _, err := a.Adjudicate(rootToLeafStream()); err != nil {
		t.Fatalf("first Adjudicate failed: %v", err)
	}
	if _, err := a.Adjudicate(dangerousChainStream()); !errors.Is(err, impl.ErrDangerousReachable) {
		t.Fatalf("second Adjudicate error = %v, want ErrDangerousReachable", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDeserArbiter(1, 1, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxObjects != 10 || restored.Config().MaxDepth != 4 {
		t.Fatalf("restored Config = %+v, want the snapshot policy", restored.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), before)
	}
	if allowed, dangerous := restored.LookupType("Danger"); !allowed || !dangerous {
		t.Fatalf("restored LookupType(Danger) = %v/%v, want allowed and dangerous", allowed, dangerous)
	}
	verdict, err := restored.Adjudicate(rootToLeafStream())
	if err != nil || !verdict.Accepted {
		t.Fatalf("Adjudicate after restore = %+v/%v, want accepted", verdict, err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newDeserArbiter(10, 10, 4)
	if _, err := a.Adjudicate(rootToLeafStream()); err != nil {
		t.Fatalf("Adjudicate failed: %v", err)
	}
	before := a.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte("{}")} {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if a.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", a.Stats(), before)
	}
	verdict, err := a.Adjudicate(rootToLeafStream())
	if err != nil || !verdict.Accepted {
		t.Fatalf("Adjudicate after malformed restore = %+v/%v, want accepted", verdict, err)
	}
}
