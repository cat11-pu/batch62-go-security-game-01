package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-08"
)

func newGate(maxDepth, maxFields int) *impl.FieldBindingGate {
	return impl.NewFieldBindingGate(impl.BindingConfig{
		MaxDepth:            maxDepth,
		MaxFields:           maxFields,
		PrivilegedOperation: "admin",
	})
}

func updatePolicy(fields ...string) impl.FieldPolicy {
	return impl.FieldPolicy{Permission: "editor", Operation: "update", Fields: fields}
}

func mustPolicy(t *testing.T, g *impl.FieldBindingGate, policy impl.FieldPolicy) {
	t.Helper()
	if err := g.AddPolicy(policy); err != nil {
		t.Fatalf("AddPolicy(%+v) failed: %v", policy, err)
	}
}

func TestAddPolicyValidatesAndRejectsDuplicates(t *testing.T) {
	g := newGate(8, 32)
	if err := g.AddPolicy(impl.FieldPolicy{Permission: " ", Operation: "update"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank permission error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddPolicy(impl.FieldPolicy{Permission: "editor", Operation: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank operation error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddPolicy(updatePolicy("profile..email")); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("empty segment error = %v, want ErrInvalidPolicy", err)
	}
	if err := g.AddPolicy(updatePolicy("")); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("blank pattern error = %v, want ErrInvalidPolicy", err)
	}
	mustPolicy(t, g, updatePolicy("profile.email"))
	if err := g.AddPolicy(updatePolicy("profile.name")); !errors.Is(err, impl.ErrPolicyExists) {
		t.Fatalf("duplicate policy error = %v, want ErrPolicyExists", err)
	}
}

func TestAddPolicyAcceptsWildcardSegment(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.*"))
	for _, pattern := range []string{"**", "profile.*x"} {
		if err := g.AddPolicy(impl.FieldPolicy{Permission: "editor", Operation: "other", Fields: []string{pattern}}); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("pattern %q error = %v, want ErrInvalidPolicy", pattern, err)
		}
	}
}

func TestBindAppliesAllowedFields(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email", "profile.name"))
	result, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields: map[string]any{
			"profile": map[string]any{"email": "rivet@example.test", "name": "rivet"},
		},
	})
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if result.Writes != 2 {
		t.Fatalf("result writes = %d, want 2", result.Writes)
	}
	if got, ok := g.GetField("profile.email"); !ok || got != "rivet@example.test" {
		t.Fatalf("GetField email = %v/%v, want rivet@example.test", got, ok)
	}
	if got, ok := g.GetField("profile.name"); !ok || got != "rivet" {
		t.Fatalf("GetField name = %v/%v, want rivet", got, ok)
	}
	if stats := g.Stats(); stats.Binds != 1 || stats.FieldsWritten != 2 {
		t.Fatalf("stats = %+v, want one bind and two fields", stats)
	}
}

func TestBindRejectsUnlistedField(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email"))
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields: map[string]any{
			"profile": map[string]any{"email": "rivet@example.test", "age": 9},
		},
	})
	if !errors.Is(err, impl.ErrFieldDenied) {
		t.Fatalf("unlisted field error = %v, want ErrFieldDenied", err)
	}
	if _, ok := g.GetField("profile.email"); ok {
		t.Fatal("rejected request still wrote profile.email")
	}
	if stats := g.Stats(); stats.Rejects != 1 || stats.FieldsWritten != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no writes", stats)
	}
}

func TestBindRejectsMissingPolicy(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email"))
	if _, err := g.Bind(impl.BindRequest{Permission: "editor", Operation: "create", Fields: map[string]any{"profile": map[string]any{"email": "x"}}}); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("missing policy error = %v, want ErrPolicyNotFound", err)
	}
	if _, err := g.Bind(impl.BindRequest{Permission: "viewer", Operation: "update", Fields: map[string]any{"profile": map[string]any{"email": "x"}}}); !errors.Is(err, impl.ErrPolicyNotFound) {
		t.Fatalf("unknown permission error = %v, want ErrPolicyNotFound", err)
	}
}

func TestBindIsAtomicOnMixedFields(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email"))
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields: map[string]any{
			"profile": map[string]any{"email": "rivet@example.test", "secret": "hidden"},
		},
	})
	if !errors.Is(err, impl.ErrFieldDenied) {
		t.Fatalf("mixed field error = %v, want ErrFieldDenied", err)
	}
	if _, ok := g.GetField("profile.email"); ok {
		t.Fatal("rejected mixed request wrote the allowed field")
	}
	if model := g.Model(); len(model) != 0 {
		t.Fatalf("model after rejection = %+v, want empty", model)
	}
}

func TestBindRejectsPrivilegedFieldOutsideOperation(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, impl.FieldPolicy{
		Permission:       "editor",
		Operation:        "update",
		Fields:           []string{"profile.email"},
		PrivilegedFields: []string{"profile.role"},
	})
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields: map[string]any{
			"profile": map[string]any{"email": "rivet@example.test", "role": "admin"},
		},
	})
	if !errors.Is(err, impl.ErrPrivilegedField) {
		t.Fatalf("privileged field error = %v, want ErrPrivilegedField", err)
	}
	if _, ok := g.GetField("profile.role"); ok {
		t.Fatal("privileged field was written by a normal operation")
	}
}

func TestBindAllowsPrivilegedFieldInPrivilegedOperation(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, impl.FieldPolicy{
		Permission:       "editor",
		Operation:        "update",
		Fields:           []string{"profile.email"},
		PrivilegedFields: []string{"profile.role"},
	})
	mustPolicy(t, g, impl.FieldPolicy{
		Permission:       "editor",
		Operation:        "admin",
		Fields:           []string{"profile.email", "profile.role"},
		PrivilegedFields: []string{"profile.role"},
	})
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "admin",
		Fields: map[string]any{
			"profile": map[string]any{"role": "owner"},
		},
	})
	if err != nil {
		t.Fatalf("privileged Bind failed: %v", err)
	}
	if got, ok := g.GetField("profile.role"); !ok || got != "owner" {
		t.Fatalf("GetField role = %v/%v, want owner", got, ok)
	}
}

func TestBindFlattensNestedAndArrayLeaves(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email", "tags"))
	result, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields: map[string]any{
			"profile": map[string]any{"email": "rivet@example.test"},
			"tags":    []any{"alpha", "beta"},
		},
	})
	if err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	if result.Writes != 2 {
		t.Fatalf("writes = %d, want 2", result.Writes)
	}
	got, ok := g.GetField("tags")
	list, isList := got.([]any)
	if !ok || !isList || len(list) != 2 || list[0] != "alpha" {
		t.Fatalf("GetField tags = %#v/%v, want [alpha beta]", got, ok)
	}
}

func TestBindRejectsDepthOverLimit(t *testing.T) {
	g := newGate(2, 32)
	mustPolicy(t, g, updatePolicy("a.b.c"))
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"a": map[string]any{"b": map[string]any{"c": 1}}},
	})
	if !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep request error = %v, want ErrDepthExceeded", err)
	}
	if model := g.Model(); len(model) != 0 {
		t.Fatalf("model after depth rejection = %+v, want empty", model)
	}
}

func TestBindRejectsFieldBudget(t *testing.T) {
	g := newGate(8, 2)
	mustPolicy(t, g, updatePolicy("a", "b", "c"))
	_, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"a": 1, "b": 2, "c": 3},
	})
	if !errors.Is(err, impl.ErrFieldBudget) {
		t.Fatalf("field budget error = %v, want ErrFieldBudget", err)
	}
	if _, ok := g.GetField("a"); ok {
		t.Fatal("budget rejection wrote a field")
	}
}

func TestPreviewDoesNotWriteModel(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email"))
	result, err := g.Preview(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"profile": map[string]any{"email": "rivet@example.test"}},
	})
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if result.Writes != 1 {
		t.Fatalf("preview writes = %d, want 1", result.Writes)
	}
	if _, ok := g.GetField("profile.email"); ok {
		t.Fatal("Preview wrote the model")
	}
	if stats := g.Stats(); stats.Binds != 0 {
		t.Fatalf("binds after preview = %d, want 0", stats.Binds)
	}
	if _, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"profile": map[string]any{"email": "rivet@example.test"}},
	}); err != nil {
		t.Fatalf("Bind after preview failed: %v", err)
	}
	if _, ok := g.GetField("profile.email"); !ok {
		t.Fatal("Bind after preview did not write")
	}
}

func TestConcurrentBindsAreAtomic(t *testing.T) {
	g := newGate(8, 64)
	mustPolicy(t, g, updatePolicy("slot.*"))
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			key := string(rune('a' + index))
			_, err := g.Bind(impl.BindRequest{
				Permission: "editor",
				Operation:  "update",
				Fields:     map[string]any{"slot": map[string]any{key: index}},
			})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Bind error = %v, want nil", err)
		}
	}
	slot, ok := g.GetField("slot")
	tree, isMap := slot.(map[string]any)
	if !ok || !isMap || len(tree) != workers {
		t.Fatalf("slot tree = %#v, want %d keys", slot, workers)
	}
	if stats := g.Stats(); stats.Binds != workers || stats.FieldsWritten != workers {
		t.Fatalf("stats = %+v, want %d binds and fields", stats, workers)
	}
}

func TestSnapshotRestorePreservesPoliciesAndModel(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email", "profile.name"))
	if _, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"profile": map[string]any{"email": "rivet@example.test", "name": "rivet"}},
	}); err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), g.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if !reflect.DeepEqual(restored.AllowedFields("editor", "update"), g.AllowedFields("editor", "update")) {
		t.Fatalf("restored policies = %+v, want %+v", restored.AllowedFields("editor", "update"), g.AllowedFields("editor", "update"))
	}
	if !reflect.DeepEqual(restored.Model(), g.Model()) {
		t.Fatalf("restored model = %+v, want %+v", restored.Model(), g.Model())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newGate(8, 32)
	mustPolicy(t, g, updatePolicy("profile.email"))
	if _, err := g.Bind(impl.BindRequest{
		Permission: "editor",
		Operation:  "update",
		Fields:     map[string]any{"profile": map[string]any{"email": "rivet@example.test"}},
	}); err != nil {
		t.Fatalf("Bind failed: %v", err)
	}
	beforeModel := g.Model()
	beforeStats := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(g.Model(), beforeModel) {
		t.Fatalf("model after bad restore = %+v, want %+v", g.Model(), beforeModel)
	}
	if g.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", g.Stats(), beforeStats)
	}
}
