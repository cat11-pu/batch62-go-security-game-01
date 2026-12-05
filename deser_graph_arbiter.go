package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	cfg   DeserConfig
	stats DeserStats
	mu    sync.RWMutex
}

// typeInfo keeps the first definition of a type descriptor. Later descriptors
// with the same name are treated as references and never replace the fields.
type typeInfo struct {
	name   string
	fields map[string]string
}

// graphModel is the validated, declaration-ordered view of one stream. It is
// purely descriptive: no target object is ever constructed while building it.
type graphModel struct {
	typeTable map[string]*typeInfo
	objects   []DeserObject
	position  map[int]int
	edgeCount int
}

// arbiterSnapshot is the wire format used by Snapshot and Restore.
type arbiterSnapshot struct {
	Version int         `json:"version"`
	Config  DeserConfig `json:"config"`
	Stats   DeserStats  `json:"stats"`
}

const snapshotVersion = 1

// NewDeserGraphArbiter builds an empty arbiter with the given policy.
func NewDeserGraphArbiter(cfg DeserConfig) *DeserGraphArbiter {
	return &DeserGraphArbiter{cfg: cfg}
}

// Config returns the policy the arbiter was built with.
func (a *DeserGraphArbiter) Config() DeserConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// AllowedTypes returns the sorted whitelist.
func (a *DeserGraphArbiter) AllowedTypes() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return uniqueSorted(a.cfg.AllowedTypes)
}

// DangerousTypes returns the sorted dangerous type list.
func (a *DeserGraphArbiter) DangerousTypes() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return uniqueSorted(a.cfg.DangerousTypes)
}

// LookupType reports whether one type is whitelisted and whether it is
// dangerous.
func (a *DeserGraphArbiter) LookupType(name string) (allowed bool, dangerous bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return contains(a.cfg.AllowedTypes, name), contains(a.cfg.DangerousTypes, name)
}

// CheckReferences validates type admission, object ids, field names and
// backward references.
func (a *DeserGraphArbiter) CheckReferences(stream DeserStream) (int, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	_, _, edges, err := a.analyze(stream)
	return edges, err
}

// Reachable returns the reachable object ids in declaration order.
func (a *DeserGraphArbiter) Reachable(stream DeserStream) ([]int, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	model, _, _, err := a.analyze(stream)
	if err != nil {
		return nil, err
	}
	if _, ok := model.position[stream.Entry]; !ok {
		return nil, ErrEntryMissing
	}
	ids, _, err := a.traverse(model, stream.Entry)
	return ids, err
}

// Adjudicate decides whether one stream may be constructed.
func (a *DeserGraphArbiter) Adjudicate(stream DeserStream) (DeserVerdict, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	declaredObjects := len(stream.Objects)
	declaredEdges := 0
	for _, object := range stream.Objects {
		declaredEdges += len(object.Links)
	}

	a.stats.Streams++
	a.stats.LastObjects = declaredObjects
	a.stats.LastEdges = declaredEdges

	verdict := DeserVerdict{Entry: stream.Entry}
	reject := func(err error, path []string, objects, edges int) (DeserVerdict, error) {
		a.stats.Rejected++
		verdict.Objects = objects
		verdict.Edges = edges
		verdict.Path = path
		verdict.Reason = err.Error()
		return verdict, err
	}

	// Stage 1: full reference integrity. Nothing is constructed at this point,
	// and every declared object (including the tail) participates in the check.
	model, objectsSeen, edgesSeen, err := a.analyze(stream)
	if err != nil {
		return reject(err, nil, objectsSeen, edgesSeen)
	}

	// Stage 2: hard budgets. Over-limit streams are rejected, never truncated.
	if a.cfg.MaxObjects > 0 && declaredObjects > a.cfg.MaxObjects {
		return reject(ErrObjectBudget, nil, declaredObjects, declaredEdges)
	}
	if a.cfg.MaxReferences > 0 && declaredEdges > a.cfg.MaxReferences {
		return reject(ErrReferenceBudget, nil, declaredObjects, declaredEdges)
	}

	// Stage 3: entry resolution. A dangerous entry fails with its own type only.
	entryPos, ok := model.position[stream.Entry]
	if !ok {
		return reject(ErrEntryMissing, nil, declaredObjects, declaredEdges)
	}
	entryType := model.objects[entryPos].Type
	if contains(a.cfg.DangerousTypes, entryType) {
		return reject(ErrDangerousReachable, []string{entryType}, declaredObjects, declaredEdges)
	}

	// Stage 4: depth-bounded reachability and dangerous type discovery.
	_, dangerousPath, err := a.traverse(model, stream.Entry)
	if err != nil {
		return reject(err, nil, declaredObjects, declaredEdges)
	}
	if dangerousPath != nil {
		return reject(ErrDangerousReachable, dangerousPath, declaredObjects, declaredEdges)
	}

	a.stats.Accepted++
	verdict.Accepted = true
	verdict.Objects = declaredObjects
	verdict.Edges = declaredEdges
	return verdict, nil
}

// Stats reports stream and graph counters.
func (a *DeserGraphArbiter) Stats() DeserStats {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.stats
}

// Snapshot exports the policy and counters.
func (a *DeserGraphArbiter) Snapshot() ([]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return json.Marshal(arbiterSnapshot{
		Version: snapshotVersion,
		Config:  a.cfg,
		Stats:   a.stats,
	})
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *DeserGraphArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap arbiterSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	stats := snap.Stats
	if stats.Streams < 0 || stats.Accepted < 0 || stats.Rejected < 0 ||
		stats.LastObjects < 0 || stats.LastEdges < 0 ||
		stats.Accepted+stats.Rejected != stats.Streams {
		return ErrBadSnapshot
	}

	a.cfg = snap.Config
	a.stats = stats
	return nil
}

// analyze builds the type table and validates every object, id, field and
// backward reference. It returns the validated model together with the
// counters reached at the point of failure, and constructs no target object.
func (a *DeserGraphArbiter) analyze(stream DeserStream) (*graphModel, int, int, error) {
	model := &graphModel{
		typeTable: map[string]*typeInfo{},
		position:  map[int]int{},
		objects:   make([]DeserObject, 0, len(stream.Objects)),
	}

	// Type descriptors: declaration order, first definition wins.
	for _, descriptor := range stream.Types {
		if _, exists := model.typeTable[descriptor.Name]; exists {
			continue
		}
		info := &typeInfo{name: descriptor.Name, fields: map[string]string{}}
		for _, field := range descriptor.Fields {
			// Containers expand to their element type; the container itself
			// is never admitted or counted as an object.
			element := containerElementType(field.Type)
			if !contains(a.cfg.AllowedTypes, element) {
				return nil, len(model.objects), model.edgeCount, ErrTypeNotAllowed
			}
			info.fields[field.Name] = field.Type
		}
		model.typeTable[descriptor.Name] = info
	}

	// First pass: every object id is registered before any reference is
	// resolved, so a dangling target is rejected instead of being back-filled
	// with an empty placeholder. Ids must be positive and unique, and the
	// object type must be declared and whitelisted.
	objectsSeen := 0
	for _, object := range stream.Objects {
		objectsSeen++
		if object.ID <= 0 {
			return nil, objectsSeen, model.edgeCount, ErrBadStream
		}
		if _, duplicate := model.position[object.ID]; duplicate {
			return nil, objectsSeen, model.edgeCount, ErrDuplicateObject
		}
		if _, known := model.typeTable[object.Type]; !known {
			return nil, objectsSeen, model.edgeCount, ErrUnknownType
		}
		if !contains(a.cfg.AllowedTypes, object.Type) {
			return nil, objectsSeen, model.edgeCount, ErrTypeNotAllowed
		}
		model.position[object.ID] = len(model.objects)
		model.objects = append(model.objects, object)
	}

	// Second pass: declared field names and reference integrity. Backward
	// edges always point to an already defined object. A forward edge is
	// admitted only when it continues the single contiguous declaration chain
	// (the object immediately following the source); skips, multiple forward
	// edges, self-links and undefined targets leave no partial graph and fail.
	for index, object := range model.objects {
		info := model.typeTable[object.Type]
		forwardLinks := 0
		for _, link := range object.Links {
			if _, declared := info.fields[link.Field]; !declared {
				return nil, objectsSeen, model.edgeCount, ErrUnknownField
			}
			targetPos, defined := model.position[link.Target]
			if !defined {
				return nil, objectsSeen, model.edgeCount, ErrBadReference
			}
			if targetPos == index {
				return nil, objectsSeen, model.edgeCount, ErrBadReference
			}
			if targetPos > index {
				forwardLinks++
				if forwardLinks > 1 || targetPos != index+1 {
					return nil, objectsSeen, model.edgeCount, ErrBadReference
				}
			}
			model.edgeCount++
		}
	}

	return model, objectsSeen, model.edgeCount, nil
}

// traverse walks the field edges from the entry. It enforces the depth
// budget, records the first dangerous type path and returns every reachable
// id ordered by object declaration position.
func (a *DeserGraphArbiter) traverse(model *graphModel, entryID int) ([]int, []string, error) {
	depth := map[int]int{entryID: 0}
	parent := map[int]int{}
	visited := map[int]struct{}{entryID: {}}
	queue := []int{entryID}

	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		current := model.objects[model.position[currentID]]
		for _, link := range current.Links {
			target := link.Target
			if _, ok := visited[target]; ok {
				continue
			}
			nextDepth := depth[currentID] + 1
			if a.cfg.MaxDepth > 0 && nextDepth > a.cfg.MaxDepth {
				return nil, nil, ErrDepthBudget
			}
			visited[target] = struct{}{}
			depth[target] = nextDepth
			parent[target] = currentID
			queue = append(queue, target)
		}
	}

	var dangerousPath []string
	ids := make([]int, 0, len(visited))
	for id := range visited {
		ids = append(ids, id)
		if dangerousPath == nil && contains(a.cfg.DangerousTypes, model.objects[model.position[id]].Type) && id != entryID {
			dangerousPath = typePath(model, parent, entryID, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		return model.position[ids[i]] < model.position[ids[j]]
	})
	return ids, dangerousPath, nil
}

// typePath reconstructs the entry-to-target chain as type names.
func typePath(model *graphModel, parent map[int]int, entryID, target int) []string {
	ids := make([]int, 0)
	for current := target; current != entryID; current = parent[current] {
		ids = append(ids, current)
	}
	ids = append(ids, entryID)
	for left, right := 0, len(ids)-1; left < right; left, right = left+1, right-1 {
		ids[left], ids[right] = ids[right], ids[left]
	}
	path := make([]string, 0, len(ids))
	for _, id := range ids {
		path = append(path, model.objects[model.position[id]].Type)
	}
	return path
}

// uniqueSorted returns values with duplicates removed, lexicographically sorted.
func uniqueSorted(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// contains reports whether want is present in values.
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// containerElementType strips array ("[]T"), pointer ("*T") and generic
// collection ("List<T>") wrappers and returns the innermost element type.
// Wrappers nest, e.g. "[][]T" or "List<[]T>".
func containerElementType(typeName string) string {
	for {
		switch {
		case strings.HasPrefix(typeName, "[]"):
			typeName = strings.TrimPrefix(typeName, "[]")
			if strings.HasPrefix(typeName, "*") {
				typeName = typeName[1:]
			}
		case strings.HasPrefix(typeName, "*"):
			typeName = typeName[1:]
		default:
			if open := strings.IndexByte(typeName, '<'); open > 0 && strings.HasSuffix(typeName, ">") {
				typeName = typeName[open+1 : len(typeName)-1]
				continue
			}
			return typeName
		}
	}
}
