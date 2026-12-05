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

var errNotImplemented = errors.New("not implemented")

// Errors reported while building roles, bindings and permission closures.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrRoleExists           = errors.New("role already exists")
	ErrRoleNotFound         = errors.New("role not found")
	ErrRoleInUse            = errors.New("role still in use")
	ErrRoleCycle            = errors.New("role aggregation cycle")
	ErrBindingNotFound      = errors.New("binding not found")
	ErrBindingConflict      = errors.New("binding conflict")
	ErrEscalationDenied     = errors.New("escalation denied")
	ErrWildcardUnrestricted = errors.New("unrestricted wildcard")
	ErrClosureDepth         = errors.New("closure depth exceeded")
	ErrRoleBudget           = errors.New("role budget exhausted")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

const (
	scopeCluster         = "cluster"
	scopeNamespacePrefix = "namespace/"
	systemSubmitter      = "system"
	wildcardTerm         = "*"
	snapshotFormat       = "gsb/batch62-go-safety-vuln-07/role-closure-analyzer"
	snapshotVersion      = 1
)

// ClosureConfig carries closure depth and per-subject role bounds.
type ClosureConfig struct {
	MaxClosureDepth    int
	MaxRolesPerSubject int
}

// Rule is one verb and resource pair granted by a role.
type Rule struct {
	Verbs     []string
	Resources []string
}

// Role is a named set of rules plus aggregation references.
type Role struct {
	Name       string
	Rules      []Rule
	Aggregates []string
}

// Binding assigns one role to one subject at one scope with optional
// restrictions.
type Binding struct {
	Subject   string
	Role      string
	Scope     string
	Verbs     []string
	Resources []string
}

// Permission is one verb and resource pair held by a subject.
type Permission struct {
	Verb     string
	Resource string
}

// RoleInfo summarizes one registered role.
type RoleInfo struct {
	Name       string
	Aggregates []string
	Rules      int
}

// ClosureStats reports graph occupancy and submit counters.
type ClosureStats struct {
	Roles                int
	Bindings             int
	UnresolvedAggregates int
	Grants               int
	Revokes              int
}

type snapshotPayload struct {
	Format   string        `json:"format"`
	Version  int           `json:"version"`
	Config   ClosureConfig `json:"config"`
	Roles    []Role        `json:"roles"`
	Bindings []Binding     `json:"bindings"`
	Stats    ClosureStats  `json:"stats"`
}

type bindingKey struct {
	subject string
	role    string
	scope   string
}

type termSet struct {
	exact    map[string]struct{}
	wildcard bool
}

type permissionRect struct {
	verbs     termSet
	resources termSet
}

// RoleClosureAnalyzer maintains roles, aggregation rules and bindings and
// computes effective permissions.
type RoleClosureAnalyzer struct {
	cfg      ClosureConfig
	roles    map[string]Role
	bindings []Binding
	stats    ClosureStats
	mu       sync.Mutex
}

// NewRoleClosureAnalyzer builds an analyzer with the given configuration.
func NewRoleClosureAnalyzer(cfg ClosureConfig) *RoleClosureAnalyzer {
	return &RoleClosureAnalyzer{
		cfg:   cfg,
		roles: make(map[string]Role),
	}
}

// Config returns the configuration the analyzer was built with.
func (a *RoleClosureAnalyzer) Config() ClosureConfig {
	return a.cfg
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append(make([]string, 0, len(values)), values...)
}

func cloneRole(role Role) Role {
	role.Rules = append(make([]Rule, 0, len(role.Rules)), role.Rules...)
	for i := range role.Rules {
		role.Rules[i].Verbs = cloneStrings(role.Rules[i].Verbs)
		role.Rules[i].Resources = cloneStrings(role.Rules[i].Resources)
	}
	role.Aggregates = cloneStrings(role.Aggregates)
	return role
}

func cloneBinding(binding Binding) Binding {
	binding.Verbs = cloneStrings(binding.Verbs)
	binding.Resources = cloneStrings(binding.Resources)
	return binding
}

func cloneBindings(bindings []Binding) []Binding {
	if bindings == nil {
		return nil
	}
	out := make([]Binding, len(bindings))
	for i, binding := range bindings {
		out[i] = cloneBinding(binding)
	}
	return out
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func containsWildcard(values []string) bool {
	for _, value := range values {
		if value == wildcardTerm {
			return true
		}
	}
	return false
}

func hasConcreteTerm(values []string) bool {
	for _, value := range values {
		if !isBlank(value) && value != wildcardTerm {
			return true
		}
	}
	return false
}

func validScope(scope string) bool {
	if scope == scopeCluster {
		return true
	}
	if strings.HasPrefix(scope, scopeNamespacePrefix) {
		return !isBlank(strings.TrimPrefix(scope, scopeNamespacePrefix))
	}
	return false
}

func validateRule(rule Rule) error {
	for _, verb := range rule.Verbs {
		if isBlank(verb) {
			return ErrInvalidRequest
		}
	}
	for _, resource := range rule.Resources {
		if isBlank(resource) {
			return ErrInvalidRequest
		}
	}

	verbWildcard := containsWildcard(rule.Verbs)
	resourceWildcard := containsWildcard(rule.Resources)
	if len(rule.Verbs) == 0 || len(rule.Resources) == 0 {
		if verbWildcard || resourceWildcard {
			return ErrWildcardUnrestricted
		}
		return ErrInvalidRequest
	}
	if verbWildcard && resourceWildcard {
		return ErrWildcardUnrestricted
	}
	if verbWildcard && !hasConcreteTerm(rule.Resources) {
		return ErrWildcardUnrestricted
	}
	if resourceWildcard && !hasConcreteTerm(rule.Verbs) {
		return ErrWildcardUnrestricted
	}
	return nil
}

func validateRole(role Role) error {
	if isBlank(role.Name) {
		return ErrInvalidRequest
	}
	for _, rule := range role.Rules {
		if err := validateRule(rule); err != nil {
			return err
		}
	}
	return nil
}

func validateBindingRequest(binding Binding) error {
	if isBlank(binding.Subject) || isBlank(binding.Role) || isBlank(binding.Scope) {
		return ErrInvalidRequest
	}
	if !validScope(binding.Scope) {
		return ErrInvalidRequest
	}
	for _, verb := range binding.Verbs {
		if isBlank(verb) {
			return ErrInvalidRequest
		}
	}
	for _, resource := range binding.Resources {
		if isBlank(resource) {
			return ErrInvalidRequest
		}
	}

	verbWildcard := containsWildcard(binding.Verbs)
	resourceWildcard := containsWildcard(binding.Resources)
	if verbWildcard && resourceWildcard {
		return ErrWildcardUnrestricted
	}
	if verbWildcard && !hasConcreteTerm(binding.Resources) {
		return ErrWildcardUnrestricted
	}
	if resourceWildcard && !hasConcreteTerm(binding.Verbs) {
		return ErrWildcardUnrestricted
	}
	return nil
}

func reachesRole(start, target string, roles map[string]Role) bool {
	visited := make(map[string]struct{})
	stack := []string{start}
	for len(stack) > 0 {
		name := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if name == target {
			return true
		}
		if _, seen := visited[name]; seen {
			continue
		}
		visited[name] = struct{}{}
		role, exists := roles[name]
		if !exists {
			continue
		}
		stack = append(stack, role.Aggregates...)
	}
	return false
}

func roleCreatesCycle(candidate Role, roles map[string]Role) bool {
	for _, reference := range candidate.Aggregates {
		if reference == candidate.Name || reachesRole(reference, candidate.Name, roles) {
			return true
		}
	}
	return false
}

func sameStringValues(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameBindingRestrictions(left, right Binding) bool {
	return sameStringValues(left.Verbs, right.Verbs) &&
		sameStringValues(left.Resources, right.Resources)
}

func bindingIdentity(binding Binding) bindingKey {
	return bindingKey{subject: binding.Subject, role: binding.Role, scope: binding.Scope}
}

func bindingSortKey(binding Binding) string {
	return strings.Join([]string{binding.Scope, binding.Role, binding.Subject}, "\x00")
}

func sortedRoleNames(roles map[string]Role) []string {
	names := make([]string, 0, len(roles))
	for name := range roles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedTermValues(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func sortedPermissions(permissions map[Permission]struct{}) []Permission {
	result := make([]Permission, 0, len(permissions))
	for permission := range permissions {
		result = append(result, permission)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Verb != result[j].Verb {
			return result[i].Verb < result[j].Verb
		}
		return result[i].Resource < result[j].Resource
	})
	return result
}

func termSetFromValues(values []string) termSet {
	result := termSet{exact: make(map[string]struct{})}
	for _, value := range values {
		if value == wildcardTerm {
			result.wildcard = true
			continue
		}
		result.exact[value] = struct{}{}
	}
	return result
}

func intersectTermSets(roleTerms, restrictionTerms termSet, restricted bool) termSet {
	if !restricted {
		return roleTerms
	}
	if roleTerms.wildcard && restrictionTerms.wildcard {
		return termSet{exact: make(map[string]struct{}), wildcard: true}
	}
	if roleTerms.wildcard {
		return restrictionTerms
	}
	if restrictionTerms.wildcard {
		return roleTerms
	}
	result := termSet{exact: make(map[string]struct{})}
	for value := range roleTerms.exact {
		if _, exists := restrictionTerms.exact[value]; exists {
			result.exact[value] = struct{}{}
		}
	}
	return result
}

func rectsForBinding(binding Binding, roles []Role) []permissionRect {
	restrictVerbs := len(binding.Verbs) > 0
	restrictResources := len(binding.Resources) > 0
	bindingVerbs := termSetFromValues(binding.Verbs)
	bindingResources := termSetFromValues(binding.Resources)

	rects := make([]permissionRect, 0)
	for _, role := range roles {
		for _, rule := range role.Rules {
			roleVerbs := termSetFromValues(rule.Verbs)
			roleResources := termSetFromValues(rule.Resources)
			rects = append(rects, permissionRect{
				verbs:     intersectTermSets(roleVerbs, bindingVerbs, restrictVerbs),
				resources: intersectTermSets(roleResources, bindingResources, restrictResources),
			})
		}
	}
	return rects
}

func permissionsFromRects(rects []permissionRect) []Permission {
	permissions := make(map[Permission]struct{})
	for _, rect := range rects {
		if rect.verbs.wildcard || rect.resources.wildcard {
			continue
		}
		verbs := sortedTermValues(rect.verbs.exact)
		resources := sortedTermValues(rect.resources.exact)
		for _, verb := range verbs {
			for _, resource := range resources {
				permissions[Permission{Verb: verb, Resource: resource}] = struct{}{}
			}
		}
	}
	return sortedPermissions(permissions)
}

func termMatches(terms termSet, value string) bool {
	if terms.wildcard {
		return true
	}
	_, exists := terms.exact[value]
	return exists
}

func termCovers(granted, required termSet) bool {
	if required.wildcard {
		return granted.wildcard
	}
	if granted.wildcard {
		return true
	}
	for value := range required.exact {
		if _, exists := granted.exact[value]; !exists {
			return false
		}
	}
	return true
}

func rectMatches(rect permissionRect, permission Permission) bool {
	return termMatches(rect.verbs, permission.Verb) &&
		termMatches(rect.resources, permission.Resource)
}

func rectCovers(granted, required permissionRect) bool {
	return termCovers(granted.verbs, required.verbs) &&
		termCovers(granted.resources, required.resources)
}

func anyRectMatches(rects []permissionRect, permission Permission) bool {
	for _, rect := range rects {
		if rectMatches(rect, permission) {
			return true
		}
	}
	return false
}

func anyRectCovers(rects []permissionRect, required permissionRect) bool {
	for _, rect := range rects {
		if rectCovers(rect, required) {
			return true
		}
	}
	return false
}

func bindingVisibleAt(bindingScope, queryScope string) bool {
	if queryScope == scopeCluster {
		return bindingScope == scopeCluster
	}
	return bindingScope == queryScope || bindingScope == scopeCluster
}

func (a *RoleClosureAnalyzer) recomputeUnresolvedLocked() {
	unresolved := 0
	for _, role := range a.roles {
		for _, reference := range role.Aggregates {
			if _, exists := a.roles[reference]; !exists {
				unresolved++
			}
		}
	}
	a.stats.UnresolvedAggregates = unresolved
}

func (a *RoleClosureAnalyzer) longestAggregationDepthLocked(name string, memo map[string]int, visiting map[string]bool) (int, error) {
	if depth, exists := memo[name]; exists {
		return depth, nil
	}
	if visiting[name] {
		return 0, ErrRoleCycle
	}
	role, exists := a.roles[name]
	if !exists {
		return 0, ErrRoleNotFound
	}

	visiting[name] = true
	best := 0
	for _, reference := range role.Aggregates {
		if _, exists := a.roles[reference]; !exists {
			continue
		}
		depth, err := a.longestAggregationDepthLocked(reference, memo, visiting)
		if err != nil {
			return 0, err
		}
		if depth+1 > best {
			best = depth + 1
		}
	}
	delete(visiting, name)
	memo[name] = best
	return best, nil
}

func (a *RoleClosureAnalyzer) collectClosureLocked(root string) []Role {
	if _, exists := a.roles[root]; !exists {
		return nil
	}
	visited := make(map[string]struct{})
	queue := []string{root}
	closure := make([]Role, 0)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if _, seen := visited[name]; seen {
			continue
		}
		visited[name] = struct{}{}
		role := a.roles[name]
		closure = append(closure, role)
		for _, reference := range role.Aggregates {
			if _, exists := a.roles[reference]; exists {
				queue = append(queue, reference)
			}
		}
	}
	return closure
}

func (a *RoleClosureAnalyzer) permissionsFromBindingsLocked(bindings []Binding) []Permission {
	rects := make([]permissionRect, 0)
	for _, binding := range bindings {
		roles := a.collectClosureLocked(binding.Role)
		rects = append(rects, rectsForBinding(binding, roles)...)
	}
	return permissionsFromRects(rects)
}

func (a *RoleClosureAnalyzer) visibleBindingsLocked(subject, scope string) []Binding {
	bindings := make([]Binding, 0)
	for _, binding := range a.bindings {
		if binding.Subject == subject && bindingVisibleAt(binding.Scope, scope) {
			bindings = append(bindings, binding)
		}
	}
	return bindings
}

func (a *RoleClosureAnalyzer) scopeRectsLocked(subject, scope string) []permissionRect {
	rects := make([]permissionRect, 0)
	for _, binding := range a.visibleBindingsLocked(subject, scope) {
		roles := a.collectClosureLocked(binding.Role)
		rects = append(rects, rectsForBinding(binding, roles)...)
	}
	return rects
}

func (a *RoleClosureAnalyzer) authorizeGrantLocked(candidateRects []permissionRect, submitter, scope string) error {
	submitterRects := a.scopeRectsLocked(submitter, scope)
	for _, required := range candidateRects {
		if required.verbs.wildcard || required.resources.wildcard {
			if !anyRectCovers(submitterRects, required) {
				return ErrEscalationDenied
			}
			continue
		}
		verbs := sortedTermValues(required.verbs.exact)
		resources := sortedTermValues(required.resources.exact)
		for _, verb := range verbs {
			for _, resource := range resources {
				if !anyRectMatches(submitterRects, Permission{Verb: verb, Resource: resource}) {
					return ErrEscalationDenied
				}
			}
		}
	}
	return nil
}

// AddRole registers one role and its aggregation references.
func (a *RoleClosureAnalyzer) AddRole(role Role) error {
	if err := validateRole(role); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.roles[role.Name]; exists {
		return ErrRoleExists
	}
	candidate := cloneRole(role)
	if roleCreatesCycle(candidate, a.roles) {
		return ErrRoleCycle
	}

	a.roles[candidate.Name] = candidate
	a.stats.Roles = len(a.roles)
	a.recomputeUnresolvedLocked()
	return nil
}

// RemoveRole removes an unreferenced role.
func (a *RoleClosureAnalyzer) RemoveRole(name string) error {
	if isBlank(name) {
		return ErrInvalidRequest
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.roles[name]; !exists {
		return ErrRoleNotFound
	}
	for _, binding := range a.bindings {
		if binding.Role == name {
			return ErrRoleInUse
		}
	}
	for _, role := range a.roles {
		for _, reference := range role.Aggregates {
			if reference == name {
				return ErrRoleInUse
			}
		}
	}

	delete(a.roles, name)
	a.stats.Roles = len(a.roles)
	a.recomputeUnresolvedLocked()
	return nil
}

// Grant submits one role binding on behalf of a submitter.
func (a *RoleClosureAnalyzer) Grant(binding Binding, submitter string) error {
	if err := validateBindingRequest(binding); err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, exists := a.roles[binding.Role]; !exists {
		return ErrRoleNotFound
	}

	key := bindingIdentity(binding)
	duplicate := false
	for i := range a.bindings {
		if bindingIdentity(a.bindings[i]) != key {
			continue
		}
		if sameBindingRestrictions(a.bindings[i], binding) {
			duplicate = true
			break
		}
		return ErrBindingConflict
	}

	distinctRoles := make(map[string]struct{})
	for _, existing := range a.bindings {
		if existing.Subject == binding.Subject {
			distinctRoles[existing.Role] = struct{}{}
		}
	}
	if a.cfg.MaxRolesPerSubject > 0 {
		if _, alreadyBound := distinctRoles[binding.Role]; !alreadyBound &&
			len(distinctRoles) >= a.cfg.MaxRolesPerSubject {
			return ErrRoleBudget
		}
	}

	depth, err := a.longestAggregationDepthLocked(
		binding.Role,
		make(map[string]int),
		make(map[string]bool),
	)
	if err != nil {
		return err
	}
	if a.cfg.MaxClosureDepth > 0 && depth > a.cfg.MaxClosureDepth {
		return ErrClosureDepth
	}

	closure := a.collectClosureLocked(binding.Role)
	candidate := cloneBinding(binding)
	candidateRects := rectsForBinding(candidate, closure)
	if submitter != systemSubmitter {
		if err := a.authorizeGrantLocked(candidateRects, submitter, binding.Scope); err != nil {
			return err
		}
	}
	if duplicate {
		return nil
	}

	a.bindings = append(a.bindings, candidate)
	a.stats.Bindings = len(a.bindings)
	a.stats.Grants++
	return nil
}

// Revoke removes one binding.
func (a *RoleClosureAnalyzer) Revoke(subject, role, scope string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	index := -1
	for i, binding := range a.bindings {
		if binding.Subject == subject && binding.Role == role && binding.Scope == scope {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrBindingNotFound
	}

	remaining := make([]Binding, 0, len(a.bindings)-1)
	for i, binding := range a.bindings {
		if i != index {
			remaining = append(remaining, binding)
		}
	}
	a.bindings = remaining
	a.stats.Bindings = len(a.bindings)
	a.stats.Revokes++
	return nil
}

// EffectivePermissions returns the deduplicated permissions of one subject
// across every scope.
func (a *RoleClosureAnalyzer) EffectivePermissions(subject string) []Permission {
	a.mu.Lock()
	defer a.mu.Unlock()

	bindings := make([]Binding, 0)
	for _, binding := range a.bindings {
		if binding.Subject == subject {
			bindings = append(bindings, binding)
		}
	}
	return a.permissionsFromBindingsLocked(bindings)
}

// PermissionsAt returns the permissions of one subject inside one scope.
func (a *RoleClosureAnalyzer) PermissionsAt(subject, scope string) []Permission {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.permissionsAtLocked(subject, scope)
}

func (a *RoleClosureAnalyzer) permissionsAtLocked(subject, scope string) []Permission {
	if !validScope(scope) {
		return nil
	}
	return a.permissionsFromBindingsLocked(a.visibleBindingsLocked(subject, scope))
}

// HasPermission reports whether a subject holds a permission inside a scope.
func (a *RoleClosureAnalyzer) HasPermission(subject, scope string, permission Permission) bool {
	a.mu.Lock()
	defer a.mu.Unlock()

	for _, current := range a.permissionsAtLocked(subject, scope) {
		if current == permission {
			return true
		}
	}
	return false
}

// Roles lists registered roles in stable order.
func (a *RoleClosureAnalyzer) Roles() []RoleInfo {
	a.mu.Lock()
	defer a.mu.Unlock()

	names := sortedRoleNames(a.roles)
	result := make([]RoleInfo, 0, len(names))
	for _, name := range names {
		role := a.roles[name]
		result = append(result, RoleInfo{
			Name:       role.Name,
			Aggregates: cloneStrings(role.Aggregates),
			Rules:      len(role.Rules),
		})
	}
	return result
}

// BindingsOf lists bindings of one subject in stable order.
func (a *RoleClosureAnalyzer) BindingsOf(subject string) []Binding {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := make([]Binding, 0)
	for _, binding := range a.bindings {
		if binding.Subject == subject {
			result = append(result, cloneBinding(binding))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return bindingSortKey(result[i]) < bindingSortKey(result[j])
	})
	return result
}

// Stats reports graph occupancy and submit counters.
func (a *RoleClosureAnalyzer) Stats() ClosureStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports configuration, roles, bindings and counters.
func (a *RoleClosureAnalyzer) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	roles := make([]Role, 0, len(a.roles))
	for _, name := range sortedRoleNames(a.roles) {
		roles = append(roles, cloneRole(a.roles[name]))
	}
	bindings := cloneBindings(a.bindings)
	sort.Slice(bindings, func(i, j int) bool {
		return bindingSortKey(bindings[i]) < bindingSortKey(bindings[j])
	})

	payload := snapshotPayload{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   a.cfg,
		Roles:    roles,
		Bindings: bindings,
		Stats:    a.stats,
	}
	return json.MarshalIndent(payload, "", "  ")
}

// Restore replaces configuration, roles, bindings and counters.
func (a *RoleClosureAnalyzer) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	roles := make(map[string]Role, len(payload.Roles))
	for _, role := range payload.Roles {
		if err := validateRole(role); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := roles[role.Name]; exists {
			return ErrBadSnapshot
		}
		roles[role.Name] = cloneRole(role)
	}
	for _, role := range roles {
		if roleCreatesCycle(role, roles) {
			return ErrBadSnapshot
		}
	}

	bindings := make([]Binding, 0, len(payload.Bindings))
	seen := make(map[bindingKey]struct{}, len(payload.Bindings))
	for _, binding := range payload.Bindings {
		if err := validateBindingRequest(binding); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := roles[binding.Role]; !exists {
			return ErrBadSnapshot
		}
		key := bindingIdentity(binding)
		if _, exists := seen[key]; exists {
			return ErrBadSnapshot
		}
		seen[key] = struct{}{}
		bindings = append(bindings, cloneBinding(binding))
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.roles = roles
	a.bindings = bindings
	a.stats = payload.Stats
	a.stats.Roles = len(a.roles)
	a.stats.Bindings = len(a.bindings)
	a.recomputeUnresolvedLocked()
	return nil
}

// Reset clears every role, binding and counter.
func (a *RoleClosureAnalyzer) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.roles = make(map[string]Role)
	a.bindings = nil
	a.stats = ClosureStats{}
}
