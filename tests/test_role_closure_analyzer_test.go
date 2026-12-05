package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-07"
)

func newAnalyzer(maxDepth, maxRoles int) *impl.RoleClosureAnalyzer {
	return impl.NewRoleClosureAnalyzer(impl.ClosureConfig{
		MaxClosureDepth:    maxDepth,
		MaxRolesPerSubject: maxRoles,
	})
}

func mustRole(t *testing.T, a *impl.RoleClosureAnalyzer, role impl.Role) {
	t.Helper()
	if err := a.AddRole(role); err != nil {
		t.Fatalf("AddRole(%q) failed: %v", role.Name, err)
	}
}

func mustGrant(t *testing.T, a *impl.RoleClosureAnalyzer, binding impl.Binding, submitter string) {
	t.Helper()
	if err := a.Grant(binding, submitter); err != nil {
		t.Fatalf("Grant(%+v) failed: %v", binding, err)
	}
}

func viewerRole() impl.Role {
	return impl.Role{
		Name:  "viewer",
		Rules: []impl.Rule{{Verbs: []string{"get", "list"}, Resources: []string{"doc"}}},
	}
}

func permissionKeys(perms []impl.Permission) map[string]bool {
	keys := make(map[string]bool, len(perms))
	for _, perm := range perms {
		keys[perm.Verb+"\x00"+perm.Resource] = true
	}
	return keys
}

func assertPermissionSet(t *testing.T, got, want []impl.Permission) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("permissions = %+v, want %+v", got, want)
	}
	gotKeys := permissionKeys(got)
	for _, perm := range want {
		if !gotKeys[perm.Verb+"\x00"+perm.Resource] {
			t.Fatalf("permissions = %+v, want permission %+v", got, perm)
		}
	}
}

func TestAddRoleValidatesFieldsAndDuplicates(t *testing.T) {
	a := newAnalyzer(8, 32)
	if err := a.AddRole(impl.Role{Name: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank role error = %v, want ErrInvalidRequest", err)
	}
	if err := a.AddRole(impl.Role{Name: "broken", Rules: []impl.Rule{{Verbs: []string{""}, Resources: []string{"doc"}}}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank verb error = %v, want ErrInvalidRequest", err)
	}
	mustRole(t, a, viewerRole())
	if err := a.AddRole(viewerRole()); !errors.Is(err, impl.ErrRoleExists) {
		t.Fatalf("duplicate role error = %v, want ErrRoleExists", err)
	}
	if roles := a.Roles(); len(roles) != 1 || roles[0].Name != "viewer" {
		t.Fatalf("roles = %+v, want only viewer", roles)
	}
}

func TestAddRoleRejectsSelfAggregation(t *testing.T) {
	a := newAnalyzer(8, 32)
	loop := impl.Role{Name: "loop", Aggregates: []string{"loop"}}
	if err := a.AddRole(loop); !errors.Is(err, impl.ErrRoleCycle) {
		t.Fatalf("self aggregation error = %v, want ErrRoleCycle", err)
	}
	if roles := a.Roles(); len(roles) != 0 {
		t.Fatalf("roles after rejected aggregation = %+v, want empty", roles)
	}
}

func TestGrantRequiresKnownRoleAndScope(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	if err := a.Grant(impl.Binding{Subject: "alice", Role: "ghost", Scope: "cluster"}, "system"); !errors.Is(err, impl.ErrRoleNotFound) {
		t.Fatalf("unknown role error = %v, want ErrRoleNotFound", err)
	}
	if err := a.Grant(impl.Binding{Subject: "alice", Role: "viewer", Scope: "banana"}, "system"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown scope error = %v, want ErrInvalidRequest", err)
	}
	if err := a.Grant(impl.Binding{Subject: " ", Role: "viewer", Scope: "cluster"}, "system"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank subject error = %v, want ErrInvalidRequest", err)
	}
}

func TestEffectivePermissionsFromDirectRole(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustGrant(t, a, impl.Binding{Subject: "alice", Role: "viewer", Scope: "namespace/a"}, "system")
	got := a.EffectivePermissions("alice")
	want := []impl.Permission{{Verb: "get", Resource: "doc"}, {Verb: "list", Resource: "doc"}}
	assertPermissionSet(t, got, want)
	if !a.HasPermission("alice", "namespace/a", impl.Permission{Verb: "get", Resource: "doc"}) {
		t.Fatal("HasPermission(get, doc) = false, want true")
	}
	if a.HasPermission("alice", "namespace/a", impl.Permission{Verb: "delete", Resource: "doc"}) {
		t.Fatal("HasPermission(delete, doc) = true, want false")
	}
}

func TestAggregatedRolesExpandTransitively(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, impl.Role{Name: "base", Rules: []impl.Rule{{Verbs: []string{"get"}, Resources: []string{"doc"}}}})
	mustRole(t, a, impl.Role{Name: "mid", Aggregates: []string{"base"}, Rules: []impl.Rule{{Verbs: []string{"list"}, Resources: []string{"doc"}}}})
	mustRole(t, a, impl.Role{Name: "top", Aggregates: []string{"mid"}, Rules: []impl.Rule{{Verbs: []string{"create"}, Resources: []string{"doc"}}}})
	mustGrant(t, a, impl.Binding{Subject: "bob", Role: "top", Scope: "namespace/a"}, "system")
	got := a.EffectivePermissions("bob")
	want := []impl.Permission{
		{Verb: "create", Resource: "doc"},
		{Verb: "get", Resource: "doc"},
		{Verb: "list", Resource: "doc"},
	}
	assertPermissionSet(t, got, want)
}

func TestBindingRestrictionNarrowsRole(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, impl.Role{
		Name:  "editor",
		Rules: []impl.Rule{{Verbs: []string{"get", "list", "delete"}, Resources: []string{"doc"}}},
	})
	mustGrant(t, a, impl.Binding{
		Subject:   "carol",
		Role:      "editor",
		Scope:     "namespace/a",
		Verbs:     []string{"get", "list"},
		Resources: []string{"doc"},
	}, "system")
	got := a.EffectivePermissions("carol")
	want := []impl.Permission{{Verb: "get", Resource: "doc"}, {Verb: "list", Resource: "doc"}}
	assertPermissionSet(t, got, want)
}

func TestClusterBindingAppliesToNamespaces(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustGrant(t, a, impl.Binding{Subject: "dave", Role: "viewer", Scope: "cluster"}, "system")
	if !a.HasPermission("dave", "namespace/a", impl.Permission{Verb: "get", Resource: "doc"}) {
		t.Fatal("cluster binding not visible in namespace/a")
	}
	if !a.HasPermission("dave", "namespace/b", impl.Permission{Verb: "list", Resource: "doc"}) {
		t.Fatal("cluster binding not visible in namespace/b")
	}
	if len(a.PermissionsAt("dave", "namespace/a")) != 2 {
		t.Fatalf("namespace permissions = %+v, want two", a.PermissionsAt("dave", "namespace/a"))
	}
}

func TestNamespacePermissionsIsolated(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustGrant(t, a, impl.Binding{Subject: "erin", Role: "viewer", Scope: "namespace/a"}, "system")
	if len(a.PermissionsAt("erin", "namespace/a")) != 2 {
		t.Fatalf("namespace/a permissions = %+v, want two", a.PermissionsAt("erin", "namespace/a"))
	}
	if got := a.PermissionsAt("erin", "namespace/b"); len(got) != 0 {
		t.Fatalf("namespace/b permissions = %+v, want none", got)
	}
}

func TestGrantRejectsExceedingSubmitter(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustRole(t, a, impl.Role{Name: "deleter", Rules: []impl.Rule{{Verbs: []string{"delete"}, Resources: []string{"doc"}}}})
	mustGrant(t, a, impl.Binding{Subject: "frank", Role: "viewer", Scope: "namespace/a"}, "system")
	err := a.Grant(impl.Binding{Subject: "frank", Role: "deleter", Scope: "namespace/a"}, "frank")
	if !errors.Is(err, impl.ErrEscalationDenied) {
		t.Fatalf("escalation error = %v, want ErrEscalationDenied", err)
	}
	if bindings := a.BindingsOf("frank"); len(bindings) != 1 {
		t.Fatalf("bindings after rejection = %+v, want one", bindings)
	}
}

func TestGrantRejectsWildcardWithoutExplicitResources(t *testing.T) {
	a := newAnalyzer(8, 32)
	unbounded := impl.Role{Name: "unbounded", Rules: []impl.Rule{{Verbs: []string{"*"}}}}
	if err := a.AddRole(unbounded); !errors.Is(err, impl.ErrWildcardUnrestricted) {
		t.Fatalf("unbounded rule error = %v, want ErrWildcardUnrestricted", err)
	}
	mustRole(t, a, viewerRole())
	err := a.Grant(impl.Binding{
		Subject: "gina",
		Role:    "viewer",
		Scope:   "namespace/a",
		Verbs:   []string{"*"},
	}, "system")
	if !errors.Is(err, impl.ErrWildcardUnrestricted) {
		t.Fatalf("unbounded binding error = %v, want ErrWildcardUnrestricted", err)
	}
	if bindings := a.BindingsOf("gina"); len(bindings) != 0 {
		t.Fatalf("bindings after wildcard rejection = %+v, want none", bindings)
	}
}

func TestDuplicateGrantIsIdempotent(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	binding := impl.Binding{Subject: "grace", Role: "viewer", Scope: "namespace/a"}
	mustGrant(t, a, binding, "system")
	mustGrant(t, a, binding, "system")
	if bindings := a.BindingsOf("grace"); len(bindings) != 1 {
		t.Fatalf("bindings after duplicate grant = %+v, want one", bindings)
	}
	if stats := a.Stats(); stats.Bindings != 1 {
		t.Fatalf("binding stats = %d, want 1", stats.Bindings)
	}
	conflicting := binding
	conflicting.Verbs = []string{"get"}
	if err := a.Grant(conflicting, "system"); !errors.Is(err, impl.ErrBindingConflict) {
		t.Fatalf("conflicting duplicate error = %v, want ErrBindingConflict", err)
	}
}

func TestRevokeRemovesBinding(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustGrant(t, a, impl.Binding{Subject: "heidi", Role: "viewer", Scope: "namespace/a"}, "system")
	if err := a.Revoke("heidi", "viewer", "namespace/a"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if bindings := a.BindingsOf("heidi"); len(bindings) != 0 {
		t.Fatalf("bindings after revoke = %+v, want none", bindings)
	}
	if got := a.EffectivePermissions("heidi"); len(got) != 0 {
		t.Fatalf("permissions after revoke = %+v, want none", got)
	}
	if err := a.Revoke("heidi", "viewer", "namespace/a"); !errors.Is(err, impl.ErrBindingNotFound) {
		t.Fatalf("second revoke error = %v, want ErrBindingNotFound", err)
	}
	if stats := a.Stats(); stats.Revokes != 1 {
		t.Fatalf("revoke stats = %d, want 1", stats.Revokes)
	}
}

func TestConcurrentGrantsAreAtomic(t *testing.T) {
	a := newAnalyzer(8, 64)
	mustRole(t, a, viewerRole())
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			subject := "worker-" + string(rune('a'+index))
			errs <- a.Grant(impl.Binding{Subject: subject, Role: "viewer", Scope: "namespace/a"}, "system")
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Grant error = %v, want nil", err)
	}
	if stats := a.Stats(); stats.Bindings != workers || stats.Roles != 1 {
		t.Fatalf("stats = %+v, want %d bindings and one role", stats, workers)
	}
	for i := 0; i < workers; i++ {
		subject := "worker-" + string(rune('a'+i))
		if len(a.EffectivePermissions(subject)) != 2 {
			t.Fatalf("permissions for %q = %+v, want two", subject, a.EffectivePermissions(subject))
		}
	}
}

func TestSnapshotRestorePreservesGraph(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustRole(t, a, impl.Role{Name: "admin", Rules: []impl.Rule{{Verbs: []string{"get", "delete"}, Resources: []string{"doc"}}}})
	mustGrant(t, a, impl.Binding{Subject: "ivan", Role: "viewer", Scope: "namespace/a"}, "system")
	mustGrant(t, a, impl.Binding{Subject: "ivan", Role: "admin", Scope: "cluster"}, "system")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAnalyzer(1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if !reflect.DeepEqual(restored.Roles(), a.Roles()) {
		t.Fatalf("restored roles = %+v, want %+v", restored.Roles(), a.Roles())
	}
	if !reflect.DeepEqual(restored.BindingsOf("ivan"), a.BindingsOf("ivan")) {
		t.Fatalf("restored bindings = %+v, want %+v", restored.BindingsOf("ivan"), a.BindingsOf("ivan"))
	}
	if !reflect.DeepEqual(restored.EffectivePermissions("ivan"), a.EffectivePermissions("ivan")) {
		t.Fatalf("restored permissions = %+v, want %+v", restored.EffectivePermissions("ivan"), a.EffectivePermissions("ivan"))
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newAnalyzer(8, 32)
	mustRole(t, a, viewerRole())
	mustGrant(t, a, impl.Binding{Subject: "judy", Role: "viewer", Scope: "namespace/a"}, "system")
	beforeRoles := a.Roles()
	beforeBindings := a.BindingsOf("judy")
	beforeStats := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(a.Roles(), beforeRoles) || !reflect.DeepEqual(a.BindingsOf("judy"), beforeBindings) {
		t.Fatal("graph changed after bad restore")
	}
	if a.Stats() != beforeStats {
		t.Fatalf("stats after bad restore = %+v, want %+v", a.Stats(), beforeStats)
	}
}
