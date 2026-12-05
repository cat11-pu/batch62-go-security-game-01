package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering field policies and binding requests.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidPolicy   = errors.New("invalid policy")
	ErrPolicyExists    = errors.New("policy already exists")
	ErrPolicyNotFound  = errors.New("policy not found")
	ErrFieldDenied     = errors.New("field denied")
	ErrPrivilegedField = errors.New("privileged field")
	ErrReadOnlyField   = errors.New("read-only field")
	ErrAliasConflict   = errors.New("alias conflict")
	ErrDepthExceeded   = errors.New("field depth exceeded")
	ErrFieldBudget     = errors.New("field budget exhausted")
	ErrTypeConflict    = errors.New("type conflict")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// BindingConfig carries depth and field bounds plus model-side field rules.
type BindingConfig struct {
	MaxDepth            int
	MaxFields           int
	PrivilegedOperation string
	ReadOnlyFields      []string
	Aliases             map[string]string
}

// FieldPolicy is one permission and operation field whitelist.
type FieldPolicy struct {
	Permission       string
	Operation        string
	Fields           []string
	PrivilegedFields []string
}

// BindRequest is one request whose fields should be written to the model.
type BindRequest struct {
	Permission string
	Operation  string
	Fields     map[string]any
}

// BindResult reports what one accepted binding would write.
type BindResult struct {
	Fields     []string
	Privileged []string
	Writes     int
}

// BindingStats reports binding counters.
type BindingStats struct {
	Binds         int
	Rejects       int
	FieldsWritten int
}

// FieldBindingGate matches request fields against policies and writes
// accepted fields into the model.
type FieldBindingGate struct {
	cfg      BindingConfig
	policies []FieldPolicy
	model    map[string]any
	stats    BindingStats
	mu       sync.Mutex
}

// leaf is one expanded request leaf: a dotted segment path and its value.
// Arrays (and any non-object value) are kept as a single whole leaf.
type leaf struct {
	path  string
	segs  []string
	value any
}

// writeEntry is one canonical path that passed every validation check.
type writeEntry struct {
	path       string
	segs       []string
	value      any
	privileged bool
}

// plan is the fully validated, ordered write set for one request.
type plan struct {
	entries    []*writeEntry
	fields     []string
	privileged []string
}

func (p *plan) result() BindResult {
	return BindResult{
		Fields:     append([]string(nil), p.fields...),
		Privileged: append([]string(nil), p.privileged...),
		Writes:     len(p.entries),
	}
}

// snapshotMagic prefixes every serialized snapshot so that payloads which
// are not produced by Snapshot are rejected as ErrBadSnapshot.
const snapshotMagic = "gsb-batch62-go-safety-vuln-08/snapshot/v1\n"

// snapshotPayload is the versioned, self-contained state exported by Snapshot.
type snapshotPayload struct {
	Config   BindingConfig
	Policies []FieldPolicy
	Model    map[string]any
	Stats    BindingStats
}

func init() {
	// Common dynamic types stored inside the model tree.
	gob.Register(map[string]any{})
	gob.Register([]any{})
}

// NewFieldBindingGate builds an empty gate with the given configuration.
func NewFieldBindingGate(cfg BindingConfig) *FieldBindingGate {
	return &FieldBindingGate{
		cfg:   cfg,
		model: map[string]any{},
	}
}

// Config returns the configuration the gate was built with.
func (g *FieldBindingGate) Config() BindingConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// AddPolicy registers one field whitelist.
func (g *FieldBindingGate) AddPolicy(policy FieldPolicy) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(policy.Permission) == "" || strings.TrimSpace(policy.Operation) == "" {
		return ErrInvalidRequest
	}
	if err := validatePatterns(policy.Fields); err != nil {
		return err
	}
	if err := validatePatterns(policy.PrivilegedFields); err != nil {
		return err
	}
	for _, existing := range g.policies {
		if existing.Permission == policy.Permission && existing.Operation == policy.Operation {
			return ErrPolicyExists
		}
	}
	g.policies = append(g.policies, policy)
	return nil
}

// RemovePolicy removes the whitelist of one permission and operation.
func (g *FieldBindingGate) RemovePolicy(permission, operation string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	for i, existing := range g.policies {
		if existing.Permission == permission && existing.Operation == operation {
			g.policies = append(g.policies[:i], g.policies[i+1:]...)
			return nil
		}
	}
	return ErrPolicyNotFound
}

// Bind validates and applies one request's fields as a whole.
func (g *FieldBindingGate) Bind(req BindRequest) (BindResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	bindingPlan, err := g.evaluateLocked(req)
	if err != nil {
		g.stats.Rejects++
		return BindResult{}, err
	}

	g.applyLocked(bindingPlan)
	g.stats.Binds++
	g.stats.FieldsWritten += len(bindingPlan.entries)
	return bindingPlan.result(), nil
}

// Preview validates one request without changing the model or counters.
func (g *FieldBindingGate) Preview(req BindRequest) (BindResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	bindingPlan, err := g.evaluateLocked(req)
	if err != nil {
		return BindResult{}, err
	}
	return bindingPlan.result(), nil
}

// AllowedFields lists the field patterns of one policy in stable order.
func (g *FieldBindingGate) AllowedFields(permission, operation string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, policy := range g.policies {
		if policy.Permission == permission && policy.Operation == operation {
			return append([]string(nil), policy.Fields...)
		}
	}
	return nil
}

// LoadModel replaces the model with an independent deep copy of the given tree.
func (g *FieldBindingGate) LoadModel(model map[string]any) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	cloned, _ := cloneTree(model).(map[string]any)
	if cloned == nil {
		cloned = map[string]any{}
	}
	g.model = cloned
	return nil
}

// GetField returns the value at a dotted path.
func (g *FieldBindingGate) GetField(path string) (any, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	current := any(g.model)
	segments := strings.Split(path, ".")
	for index, segment := range segments {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		value, exists := object[segment]
		if !exists {
			return nil, false
		}
		if index == len(segments)-1 {
			return value, true
		}
		current = value
	}
	return nil, false
}

// Model returns an independent deep copy of the whole model.
func (g *FieldBindingGate) Model() map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()

	cloned, _ := cloneTree(g.model).(map[string]any)
	if cloned == nil {
		cloned = map[string]any{}
	}
	return cloned
}

// Stats reports binding counters.
func (g *FieldBindingGate) Stats() BindingStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Reset clears policies, model and counters while keeping the configuration.
func (g *FieldBindingGate) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.policies = nil
	g.model = map[string]any{}
	g.stats = BindingStats{}
}

// Snapshot exports configuration, policies, model and counters.
func (g *FieldBindingGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Config:   g.cfg,
		Policies: append([]FieldPolicy(nil), g.policies...),
		Model:    g.model,
		Stats:    g.stats,
	}
	registerGobTypes(payload.Model)

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	encoder := gob.NewEncoder(&buffer)
	if err := encoder.Encode(&payload); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces configuration, policies, model and counters. Invalid
// payloads leave the current gate state untouched.
func (g *FieldBindingGate) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	decoder := gob.NewDecoder(bytes.NewReader(data[len(snapshotMagic):]))
	if err := decoder.Decode(&payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	g.cfg = payload.Config
	g.policies = payload.Policies
	if payload.Model == nil {
		payload.Model = map[string]any{}
	}
	g.model = payload.Model
	g.stats = payload.Stats
	return nil
}

// evaluateLocked runs the complete validation pipeline and returns the
// ordered write plan. The caller must hold g.mu. Every check is read-only
// against the model, so a returned error never mutates gate state.
func (g *FieldBindingGate) evaluateLocked(req BindRequest) (*plan, error) {
	leaves := flattenRequest(req.Fields)

	if g.cfg.MaxDepth > 0 {
		for _, leafValue := range leaves {
			if len(leafValue.segs) > g.cfg.MaxDepth {
				return nil, ErrDepthExceeded
			}
		}
	}
	if g.cfg.MaxFields > 0 && len(leaves) > g.cfg.MaxFields {
		return nil, ErrFieldBudget
	}

	policy := g.findPolicyLocked(req.Permission, req.Operation)
	if policy == nil {
		return nil, ErrPolicyNotFound
	}

	// Normalize aliases to canonical paths and collapse repeated submissions
	// of the same canonical field. Collisions with differing values fail
	// closed instead of letting one value overwrite another.
	merged := make(map[string]*writeEntry, len(leaves))
	canonicalOrder := make([]string, 0, len(leaves))
	for _, leafValue := range leaves {
		canonicalPath, canonicalSegs := g.canonicalize(leafValue.path, leafValue.segs)
		if existing, ok := merged[canonicalPath]; ok {
			if !valuesEqual(existing.value, leafValue.value) {
				return nil, ErrAliasConflict
			}
			continue
		}
		merged[canonicalPath] = &writeEntry{
			path:  canonicalPath,
			segs:  canonicalSegs,
			value: leafValue.value,
		}
		canonicalOrder = append(canonicalOrder, canonicalPath)
	}
	sort.Strings(canonicalOrder)

	bindingPlan := &plan{}
	for _, path := range canonicalOrder {
		entry := merged[path]

		// Read-only protection precedes whitelist matching and has no
		// privileged-operation exception.
		for _, pattern := range g.cfg.ReadOnlyFields {
			if patternMatches(pattern, entry.segs) {
				return nil, ErrReadOnlyField
			}
		}

		privileged := false
		for _, pattern := range policy.PrivilegedFields {
			if patternMatches(pattern, entry.segs) {
				privileged = true
				break
			}
		}
		// Privilege gate precedes whitelist matching: a privileged pattern
		// is rejected for every operation except the configured one, even
		// when the same path also appears in the ordinary whitelist.
		if privileged && req.Operation != g.cfg.PrivilegedOperation {
			return nil, ErrPrivilegedField
		}

		allowed := false
		for _, pattern := range policy.Fields {
			if patternMatches(pattern, entry.segs) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, ErrFieldDenied
		}

		entry.privileged = privileged
		bindingPlan.entries = append(bindingPlan.entries, entry)
		bindingPlan.fields = append(bindingPlan.fields, path)
		if privileged {
			bindingPlan.privileged = append(bindingPlan.privileged, path)
		}
	}

	if err := validatePlacement(g.model, bindingPlan.entries); err != nil {
		return nil, err
	}
	return bindingPlan, nil
}

// applyLocked writes every planned path. validatePlacement already proved
// that all intermediate nodes are absent (create as object) or objects, so
// this cannot partially fail. The caller must hold g.mu.
func (g *FieldBindingGate) applyLocked(bindingPlan *plan) {
	for _, entry := range bindingPlan.entries {
		setPath(g.model, entry.segs, entry.value)
	}
}

func (g *FieldBindingGate) findPolicyLocked(permission, operation string) *FieldPolicy {
	for index := range g.policies {
		policy := &g.policies[index]
		if policy.Permission == permission && policy.Operation == operation {
			return policy
		}
	}
	return nil
}

// canonicalize resolves a submitted dotted path through the alias table to
// its primary field path. Alias chains are followed with cycle protection.
func (g *FieldBindingGate) canonicalize(path string, segments []string) (string, []string) {
	current := path
	seen := map[string]bool{current: true}
	for {
		target, ok := g.cfg.Aliases[current]
		if !ok || target == "" {
			break
		}
		if seen[target] {
			break
		}
		seen[target] = true
		current = target
	}
	if current == path {
		return path, segments
	}
	return current, strings.Split(current, ".")
}

// validatePatterns rejects patterns that violate the segment grammar.
func validatePatterns(patterns []string) error {
	for _, pattern := range patterns {
		if !validPattern(pattern) {
			return ErrInvalidPolicy
		}
	}
	return nil
}

// validPattern enforces dot-separated non-empty segments where a wildcard
// segment must be exactly the lone "*" character.
func validPattern(pattern string) bool {
	if pattern == "" {
		return false
	}
	for _, segment := range strings.Split(pattern, ".") {
		if segment == "" {
			return false
		}
		if segment != "*" && strings.Contains(segment, "*") {
			return false
		}
	}
	return true
}

// patternMatches compares a validated pattern against a concrete leaf path
// using segment boundaries: the segment count must be equal and every
// non-wildcard pattern segment must equal the corresponding path segment.
func patternMatches(pattern string, pathSegments []string) bool {
	patternSegments := strings.Split(pattern, ".")
	if len(patternSegments) != len(pathSegments) {
		return false
	}
	for index, patternSegment := range patternSegments {
		if patternSegment == "*" {
			continue
		}
		if patternSegment != pathSegments[index] {
			return false
		}
	}
	return true
}

// flattenRequest expands nested objects into sorted leaf paths. Maps are
// recursed into; slices/arrays and all scalar values are whole leaves.
func flattenRequest(fields map[string]any) []leaf {
	leaves := make([]leaf, 0)

	var walk func(segments []string, value any)
	walk = func(segments []string, value any) {
		switch typed := value.(type) {
		case map[string]any:
			keys := sortedMapKeys(typed)
			for _, key := range keys {
				child := appendSegment(segments, key)
				walk(child, typed[key])
			}
		case map[string]string:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				child := appendSegment(segments, key)
				leaves = append(leaves, leaf{
					path:  strings.Join(child, "."),
					segs:  child,
					value: typed[key],
				})
			}
		default:
			reflected := reflect.ValueOf(value)
			if reflected.IsValid() {
				switch reflected.Kind() {
				case reflect.Map:
					if reflected.Type().Key().Kind() == reflect.String {
						keys := make([]string, 0, reflected.Len())
						iterator := reflected.MapRange()
						for iterator.Next() {
							keys = append(keys, iterator.Key().String())
						}
						sort.Strings(keys)
						for _, key := range keys {
							child := appendSegment(segments, key)
							walk(child, reflected.MapIndex(reflect.ValueOf(key)).Interface())
						}
						return
					}
				case reflect.Slice, reflect.Array:
					// Arrays are atomic leaves; their elements are not paths.
					leaves = append(leaves, leaf{
						path:  strings.Join(segments, "."),
						segs:  segments,
						value: value,
					})
					return
				}
			}
			leaves = append(leaves, leaf{
				path:  strings.Join(segments, "."),
				segs:  segments,
				value: value,
			})
		}
	}

	walk(nil, fields)
	sort.Slice(leaves, func(i, j int) bool {
		return leaves[i].path < leaves[j].path
	})
	return leaves
}

func sortedMapKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func appendSegment(segments []string, segment string) []string {
	child := make([]string, 0, len(segments)+1)
	child = append(child, segments...)
	child = append(child, segment)
	return child
}

func valuesEqual(left, right any) bool {
	return reflect.DeepEqual(left, right)
}

// validatePlacement verifies that every planned path can be inserted into the
// current model without a type conflict and that no two planned paths
// contradict each other (one being a scalar prefix of another). It performs
// no mutation.
func validatePlacement(root map[string]any, entries []*writeEntry) error {
	pathSet := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		pathSet[entry.path] = struct{}{}
	}
	for _, entry := range entries {
		for length := 1; length < len(entry.segs); length++ {
			prefix := strings.Join(entry.segs[:length], ".")
			if _, conflict := pathSet[prefix]; conflict {
				return ErrTypeConflict
			}
		}
	}

	for _, entry := range entries {
		current := root
		for index, segment := range entry.segs {
			if index == len(entry.segs)-1 {
				break
			}
			existing, ok := current[segment]
			if !ok {
				continue
			}
			object, isObject := existing.(map[string]any)
			if !isObject {
				return ErrTypeConflict
			}
			current = object
		}
	}
	return nil
}

// setPath writes value at the dotted segment path, creating missing
// intermediate objects. The caller must have validated placement.
func setPath(root map[string]any, segments []string, value any) {
	current := root
	for index, segment := range segments {
		if index == len(segments)-1 {
			current[segment] = value
			return
		}
		next, ok := current[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[segment] = next
		}
		current = next
	}
}

// cloneTree returns a deep, JSON-like copy of a model tree. Maps with string
// keys and slices are normalized to map[string]any / []any so the gate keeps
// one uniform object/array representation. Scalar values are shared.
func cloneTree(value any) any {
	if value == nil {
		return nil
	}
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = cloneTree(item)
		}
		return cloned
	case map[string]string:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = item
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneTree(item)
		}
		return cloned
	case []string:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = item
		}
		return cloned
	case []byte:
		return append([]byte(nil), typed...)
	default:
		reflected := reflect.ValueOf(value)
		switch reflected.Kind() {
		case reflect.Map:
			if reflected.Type().Key().Kind() == reflect.String {
				cloned := map[string]any{}
				iterator := reflected.MapRange()
				for iterator.Next() {
					cloned[iterator.Key().String()] = cloneTree(iterator.Value().Interface())
				}
				return cloned
			}
			return value
		case reflect.Slice, reflect.Array:
			cloned := make([]any, reflected.Len())
			for index := 0; index < reflected.Len(); index++ {
				cloned[index] = cloneTree(reflected.Index(index).Interface())
			}
			return cloned
		default:
			return value
		}
	}
}

// registerGobTypes registers every concrete dynamic type found in the model
// tree so interface values survive gob serialization.
func registerGobTypes(value any) {
	if value == nil {
		return
	}
	gob.Register(value)
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Map:
		iterator := reflected.MapRange()
		for iterator.Next() {
			registerGobTypes(iterator.Value().Interface())
		}
	case reflect.Slice, reflect.Array:
		for index := 0; index < reflected.Len(); index++ {
			registerGobTypes(reflected.Index(index).Interface())
		}
	}
}

// validateSnapshotPayload rejects snapshots whose policies violate the same
// registration rules as AddPolicy.
func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload == nil {
		return ErrBadSnapshot
	}
	for _, policy := range payload.Policies {
		if strings.TrimSpace(policy.Permission) == "" || strings.TrimSpace(policy.Operation) == "" {
			return ErrInvalidRequest
		}
		if err := validatePatterns(policy.Fields); err != nil {
			return err
		}
		if err := validatePatterns(policy.PrivilegedFields); err != nil {
			return err
		}
	}
	return nil
}
