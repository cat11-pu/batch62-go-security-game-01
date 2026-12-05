package task

import (
	"bytes"
	"encoding/gob"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Errors reported while classifying merge paths and writing documents.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidPath     = errors.New("invalid path")
	ErrDangerousKey    = errors.New("dangerous key")
	ErrDepthExceeded   = errors.New("path depth exceeded")
	ErrIndexOutOfRange = errors.New("array index out of range")
	ErrTypeConflict    = errors.New("type conflict")
	ErrNodeBudget      = errors.New("node budget exhausted")
	ErrKeyNotFound     = errors.New("key not found")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

const (
	defaultMaxDepth = 32
	defaultMaxNodes = 1_000_000
	snapshotMagic   = "gsb/batch62-go-safety-vuln-05/merge-path-classifier/v1\n"
)

func init() {
	gob.Register(map[string]any{})
	gob.Register([]any{})
}

// MergeMode selects how arrays are combined during a merge.
type MergeMode int

// Merge modes.
const (
	MergeObject MergeMode = iota
	MergeArray
)

// MergeConfig carries path depth and node count bounds.
type MergeConfig struct {
	MaxDepth int
	MaxNodes int
}

// MergeRequest is one structured input merge operation.
type MergeRequest struct {
	Path   []string
	Source map[string]any
	Mode   MergeMode
}

// MergeResult reports what one accepted merge wrote.
type MergeResult struct {
	Path  []string
	Keys  int
	Nodes int
}

// MergeStats reports merge counters.
type MergeStats struct {
	Merges       int
	Rejects      int
	KeysWritten  int
	NodesCreated int
}

type snapshotEnvelope struct {
	Magic    string
	Version  int
	Config   MergeConfig
	Stats    MergeStats
	Document map[string]any
}

type nodeBudget struct {
	limit int
	used  int
}

type mergeState struct {
	mode         MergeMode
	budget       *nodeBudget
	keys         int
	createdNodes int
}

// MergePathClassifier validates merge paths and writes structured input into
// an in-memory document.
type MergePathClassifier struct {
	cfg   MergeConfig
	doc   map[string]any
	stats MergeStats
	mu    sync.Mutex
}

// NewMergePathClassifier builds a classifier over an empty document.
func NewMergePathClassifier(cfg MergeConfig) *MergePathClassifier {
	return &MergePathClassifier{
		cfg: cfg,
		doc: make(map[string]any),
	}
}

// Config returns the configuration the classifier was built with.
func (c *MergePathClassifier) Config() MergeConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

func effectiveMaxDepth(value int) int {
	if value <= 0 {
		return defaultMaxDepth
	}
	return value
}

func effectiveMaxNodes(value int) int {
	if value <= 0 {
		return defaultMaxNodes
	}
	return value
}

func (b *nodeBudget) reserve(count int) error {
	if count < 0 {
		count = 0
	}
	if b.limit > 0 && b.used+count > b.limit {
		return ErrNodeBudget
	}
	b.used += count
	return nil
}

// ParsePath splits a dotted path with optional bracket indices into segments.
func (c *MergePathClassifier) ParsePath(raw string) ([]string, error) {
	return parsePath(raw)
}

func parsePath(raw string) ([]string, error) {
	if raw == "" {
		return nil, ErrInvalidPath
	}

	tokens := make([]string, 0, 4)
	var current strings.Builder
	currentHasToken := false
	lastTokenWasBracket := false
	separatorPending := false

	flushCurrent := func() {
		if !currentHasToken {
			return
		}
		tokens = append(tokens, current.String())
		current.Reset()
		currentHasToken = false
		lastTokenWasBracket = false
	}

	for i := 0; i < len(raw); {
		ch := raw[i]

		if ch == '\\' {
			if i+1 >= len(raw) {
				return nil, ErrInvalidPath
			}
			decoded, next := decodeEscapeAt(raw, i)
			current.WriteString(decoded)
			currentHasToken = true
			separatorPending = false
			i = next
			continue
		}

		if ch == '.' {
			if currentHasToken {
				flushCurrent()
			} else if len(tokens) == 0 || !lastTokenWasBracket {
				return nil, ErrInvalidPath
			}
			lastTokenWasBracket = false
			separatorPending = true
			i++
			if i == len(raw) {
				return nil, ErrInvalidPath
			}
			continue
		}

		if ch == '[' {
			if currentHasToken {
				flushCurrent()
			}
			contentStart := i + 1
			closing := strings.IndexByte(raw[contentStart:], ']')
			if closing < 0 {
				return nil, ErrInvalidPath
			}
			content := raw[contentStart : contentStart+closing]
			if content == "" {
				return nil, ErrInvalidPath
			}
			for j := 0; j < len(content); j++ {
				if content[j] < '0' || content[j] > '9' {
					return nil, ErrInvalidPath
				}
			}
			tokens = append(tokens, content)
			lastTokenWasBracket = true
			separatorPending = false
			i = contentStart + closing + 1
			if i < len(raw) && raw[i] != '.' && raw[i] != '[' {
				return nil, ErrInvalidPath
			}
			continue
		}

		r, size := utf8.DecodeRuneInString(raw[i:])
		current.WriteRune(r)
		currentHasToken = true
		separatorPending = false
		i += size
	}

	if currentHasToken {
		flushCurrent()
	}
	if separatorPending || len(tokens) == 0 {
		return nil, ErrInvalidPath
	}
	return tokens, nil
}

// NormalizeSegment trims, folds case and decodes escapes in one path segment.
func (c *MergePathClassifier) NormalizeSegment(seg string) string {
	return normalizeSegment(seg)
}

func normalizeSegment(seg string) string {
	decoded := decodeEscapes(seg)
	return strings.TrimSpace(strings.ToLower(decoded))
}

func decodeEscapes(input string) string {
	var output strings.Builder
	output.Grow(len(input))

	for i := 0; i < len(input); {
		if input[i] != '\\' {
			r, size := utf8.DecodeRuneInString(input[i:])
			output.WriteRune(r)
			i += size
			continue
		}
		decoded, next := decodeEscapeAt(input, i)
		output.WriteString(decoded)
		i = next
	}

	return output.String()
}

func decodeEscapeAt(input string, index int) (string, int) {
	if index < 0 || index >= len(input) || input[index] != '\\' {
		return "", index
	}
	if index+1 >= len(input) {
		return `\`, index + 1
	}

	switch input[index+1] {
	case 'u':
		if r, ok := parseHexRune(input, index+2, 4); ok {
			return string(r), index + 6
		}
	case 'U':
		if r, ok := parseHexRune(input, index+2, 8); ok {
			return string(r), index + 10
		}
	case 'x':
		if value, ok := parseHexUint(input, index+2, 2, 8); ok {
			return string(byte(value)), index + 4
		}
	case 'a':
		return "\x07", index + 2
	case 'b':
		return "\b", index + 2
	case 'f':
		return "\f", index + 2
	case 'n':
		return "\n", index + 2
	case 'r':
		return "\r", index + 2
	case 't':
		return "\t", index + 2
	case 'v':
		return "\v", index + 2
	case '\\', '"', '\'', '/':
		return string(input[index+1]), index + 2
	}

	r, size := utf8.DecodeRuneInString(input[index+1:])
	return string(r), index + 1 + size
}

func parseHexUint(input string, start, digits int, bitSize int) (uint64, bool) {
	end := start + digits
	if start < 0 || end > len(input) {
		return 0, false
	}
	value, err := strconv.ParseUint(input[start:end], 16, bitSize)
	if err != nil {
		return 0, false
	}
	return value, true
}

func parseHexRune(input string, start, digits int) (rune, bool) {
	value, ok := parseHexUint(input, start, digits, 32)
	if !ok || value > utf8.MaxRune {
		return 0, false
	}
	return rune(value), true
}

// IsDangerousKey reports whether a normalized segment names a prototype or
// constructor key.
func (c *MergePathClassifier) IsDangerousKey(seg string) bool {
	return isDangerousKey(normalizeSegment(seg))
}

func isDangerousKey(normalized string) bool {
	switch normalized {
	case "__proto__", "prototype", "constructor":
		return true
	default:
		return false
	}
}

// ClassifyPath normalizes every segment and rejects empty, dangerous or
// over-deep paths.
func (c *MergePathClassifier) ClassifyPath(path []string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return classifyPathLocked(c.cfg, path)
}

func classifyPathLocked(cfg MergeConfig, path []string) ([]string, error) {
	if len(path) == 0 {
		return nil, ErrInvalidPath
	}
	if len(path) > effectiveMaxDepth(cfg.MaxDepth) {
		return nil, ErrDepthExceeded
	}

	normalized := make([]string, len(path))
	for index, segment := range path {
		segment = normalizeSegment(segment)
		if segment == "" {
			return nil, ErrInvalidPath
		}
		if isDangerousKey(segment) {
			return nil, ErrDangerousKey
		}
		normalized[index] = segment
	}
	return normalized, nil
}

// Merge validates and applies one merge request as a whole.
func (c *MergePathClassifier) Merge(req MergeRequest) (MergeResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	path, err := classifyPathLocked(c.cfg, req.Path)
	if err != nil {
		c.stats.Rejects++
		return MergeResult{}, err
	}

	source, sourceKeys, sourceNodes, err := normalizeSource(req.Source)
	if err != nil {
		c.stats.Rejects++
		return MergeResult{}, err
	}

	budget := nodeBudget{
		limit: effectiveMaxNodes(c.cfg.MaxNodes),
		used:  sourceNodes,
	}
	if err := budget.reserve(0); err != nil {
		c.stats.Rejects++
		return MergeResult{}, err
	}

	candidate := cloneDocument(c.doc)
	state := &mergeState{mode: req.Mode, budget: &budget}
	if err := state.applyPath(candidate, path, source); err != nil {
		c.stats.Rejects++
		return MergeResult{}, err
	}

	c.doc = candidate
	c.stats.Merges++
	c.stats.KeysWritten += sourceKeys
	c.stats.NodesCreated += state.createdNodes

	return MergeResult{
		Path:  append([]string(nil), path...),
		Keys:  state.keys,
		Nodes: state.createdNodes,
	}, nil
}

func normalizeSource(source map[string]any) (map[string]any, int, int, error) {
	return normalizeMapValue(source)
}

func normalizeMapValue(input map[string]any) (map[string]any, int, int, error) {
	output := make(map[string]any, len(input))
	keyCount := 0
	nodeCount := 1

	for rawKey, value := range input {
		key := normalizeSegment(rawKey)
		if key == "" {
			return nil, 0, 0, ErrInvalidPath
		}
		if isDangerousKey(key) {
			return nil, 0, 0, ErrDangerousKey
		}

		normalizedValue, childKeys, childNodes, err := normalizeValue(value)
		if err != nil {
			return nil, 0, 0, err
		}
		output[key] = normalizedValue
		keyCount++
		keyCount += childKeys
		nodeCount += childNodes
	}

	return output, keyCount, nodeCount, nil
}

func normalizeValue(value any) (any, int, int, error) {
	switch typed := value.(type) {
	case nil:
		return nil, 0, 1, nil
	case map[string]any:
		return normalizeMapValue(typed)
	case []any:
		output := make([]any, len(typed))
		keyCount := 0
		nodeCount := 1
		for index, child := range typed {
			normalizedChild, childKeys, childNodes, err := normalizeValue(child)
			if err != nil {
				return nil, 0, 0, err
			}
			output[index] = normalizedChild
			keyCount += childKeys
			nodeCount += childNodes
		}
		return output, keyCount, nodeCount, nil
	default:
		return normalizeReflectValue(value)
	}
}

func normalizeReflectValue(value any) (any, int, int, error) {
	rv := reflect.ValueOf(value)
	for rv.IsValid() && (rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer) {
		if rv.IsNil() {
			return nil, 0, 1, nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil, 0, 1, nil
	}

	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return value, 0, 1, nil
		}
		if rv.IsNil() {
			return map[string]any{}, 0, 1, nil
		}
		output := make(map[string]any, rv.Len())
		keyCount := 0
		nodeCount := 1
		iterator := rv.MapRange()
		for iterator.Next() {
			key := normalizeSegment(iterator.Key().String())
			if key == "" {
				return nil, 0, 0, ErrInvalidPath
			}
			if isDangerousKey(key) {
				return nil, 0, 0, ErrDangerousKey
			}
			child, childKeys, childNodes, err := normalizeValue(iterator.Value().Interface())
			if err != nil {
				return nil, 0, 0, err
			}
			output[key] = child
			keyCount++
			keyCount += childKeys
			nodeCount += childNodes
		}
		return output, keyCount, nodeCount, nil

	case reflect.Slice, reflect.Array:
		if rv.IsNil() && rv.Kind() == reflect.Slice {
			return []any{}, 0, 1, nil
		}
		output := make([]any, rv.Len())
		keyCount := 0
		nodeCount := 1
		for index := 0; index < rv.Len(); index++ {
			child, childKeys, childNodes, err := normalizeValue(rv.Index(index).Interface())
			if err != nil {
				return nil, 0, 0, err
			}
			output[index] = child
			keyCount += childKeys
			nodeCount += childNodes
		}
		return output, keyCount, nodeCount, nil

	default:
		return value, 0, 1, nil
	}
}

func cloneDocument(input map[string]any) map[string]any {
	if input == nil {
		return make(map[string]any)
	}
	cloned, ok := cloneAny(input).(map[string]any)
	if !ok || cloned == nil {
		return make(map[string]any)
	}
	return cloned
}

func cloneAny(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		output := make(map[string]any, len(typed))
		for key, child := range typed {
			output[key] = cloneAny(child)
		}
		return output
	case []any:
		output := make([]any, len(typed))
		for index, child := range typed {
			output[index] = cloneAny(child)
		}
		return output
	default:
		return value
	}
}

func (s *mergeState) applyPath(container any, path []string, source map[string]any) error {
	segment := path[0]

	if len(path) == 1 {
		return s.writeFinal(container, segment, source)
	}

	switch node := container.(type) {
	case map[string]any:
		child, exists := node[segment]
		if !exists || child == nil {
			created := make(map[string]any)
			if err := s.budget.reserve(1); err != nil {
				return err
			}
			node[segment] = created
			s.createdNodes++
			child = created
		}
		return s.applyPath(child, path[1:], source)
	case []any:
		index, err := parseArrayIndex(segment)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(node) {
			return ErrIndexOutOfRange
		}
		return s.applyPath(node[index], path[1:], source)
	default:
		return ErrTypeConflict
	}
}

func (s *mergeState) writeFinal(container any, segment string, source map[string]any) error {
	switch node := container.(type) {
	case map[string]any:
		existing, exists := node[segment]
		if !exists {
			existing = nil
		}
		merged, err := s.mergeValue(existing, source)
		if err != nil {
			return err
		}
		node[segment] = merged
		return nil
	case []any:
		index, err := parseArrayIndex(segment)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(node) {
			return ErrIndexOutOfRange
		}
		merged, err := s.mergeValue(node[index], source)
		if err != nil {
			return err
		}
		node[index] = merged
		return nil
	default:
		return ErrTypeConflict
	}
}

func (s *mergeState) mergeMaps(destination map[string]any, source map[string]any) error {
	for key, value := range source {
		s.keys++
		existing := destination[key]
		merged, err := s.mergeValue(existing, value)
		if err != nil {
			return err
		}
		destination[key] = merged
	}
	return nil
}

func (s *mergeState) mergeValue(existing, source any) (any, error) {
	switch sourceValue := source.(type) {
	case map[string]any:
		switch destination := existing.(type) {
		case nil:
			created := make(map[string]any, len(sourceValue))
			if err := s.budget.reserve(1); err != nil {
				return nil, err
			}
			s.createdNodes++
			if err := s.mergeMaps(created, sourceValue); err != nil {
				return nil, err
			}
			return created, nil
		case map[string]any:
			if err := s.mergeMaps(destination, sourceValue); err != nil {
				return nil, err
			}
			return destination, nil
		default:
			return nil, ErrTypeConflict
		}

	case []any:
		switch destination := existing.(type) {
		case nil:
			s.createdNodes += countTreeNodes(sourceValue)
			return sourceValue, nil
		case []any:
			if s.mode == MergeArray {
				for _, element := range sourceValue {
					s.createdNodes += countTreeNodes(element)
				}
				return append(destination, sourceValue...), nil
			}
			s.createdNodes += countTreeNodes(sourceValue)
			return sourceValue, nil
		default:
			return nil, ErrTypeConflict
		}

	default:
		if isContainerValue(existing) {
			return nil, ErrTypeConflict
		}
		if existing == nil {
			s.createdNodes++
		}
		return sourceValue, nil
	}
}

func isContainerValue(value any) bool {
	switch value.(type) {
	case map[string]any, []any:
		return true
	default:
		return false
	}
}

func countTreeNodes(value any) int {
	switch typed := value.(type) {
	case map[string]any:
		count := 1
		for _, child := range typed {
			count += countTreeNodes(child)
		}
		return count
	case []any:
		count := 1
		for _, child := range typed {
			count += countTreeNodes(child)
		}
		return count
	default:
		return 1
	}
}

func parseArrayIndex(segment string) (int, error) {
	if segment == "" {
		return 0, ErrInvalidPath
	}
	for index := 0; index < len(segment); index++ {
		if segment[index] < '0' || segment[index] > '9' {
			return 0, ErrInvalidPath
		}
	}
	value, err := strconv.Atoi(segment)
	if err != nil || value < 0 {
		return 0, ErrInvalidPath
	}
	return value, nil
}

// Get returns the value at a path.
func (c *MergePathClassifier) Get(path []string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	normalized, err := classifyPathLocked(c.cfg, path)
	if err != nil {
		return nil, false
	}

	var current any = c.doc
	for _, segment := range normalized {
		switch node := current.(type) {
		case map[string]any:
			value, exists := node[segment]
			if !exists {
				return nil, false
			}
			current = value
		case []any:
			index, indexErr := parseArrayIndex(segment)
			if indexErr != nil || index < 0 || index >= len(node) {
				return nil, false
			}
			current = node[index]
		default:
			return nil, false
		}
	}
	return cloneAny(current), true
}

// Delete removes the value at a path.
func (c *MergePathClassifier) Delete(path []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	normalized, err := classifyPathLocked(c.cfg, path)
	if err != nil {
		return err
	}

	_, err = deleteAtNode(c.doc, normalized)
	return err
}

func deleteAtNode(node any, path []string) (any, error) {
	if len(path) == 0 {
		return nil, ErrInvalidPath
	}
	segment := path[0]

	switch typed := node.(type) {
	case map[string]any:
		if len(path) == 1 {
			if _, exists := typed[segment]; !exists {
				return nil, ErrKeyNotFound
			}
			delete(typed, segment)
			return typed, nil
		}
		child, exists := typed[segment]
		if !exists || child == nil {
			return nil, ErrKeyNotFound
		}
		updated, err := deleteAtNode(child, path[1:])
		if err != nil {
			return nil, err
		}
		typed[segment] = updated
		return typed, nil

	case []any:
		index, err := parseArrayIndex(segment)
		if err != nil {
			return nil, err
		}
		if index < 0 || index >= len(typed) {
			return nil, ErrIndexOutOfRange
		}
		if len(path) == 1 {
			return append(typed[:index], typed[index+1:]...), nil
		}
		updated, err := deleteAtNode(typed[index], path[1:])
		if err != nil {
			return nil, err
		}
		typed[index] = updated
		return typed, nil

	default:
		return nil, ErrKeyNotFound
	}
}

// Document returns a copy of the whole document tree.
func (c *MergePathClassifier) Document() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneDocument(c.doc)
}

// Stats reports merge counters.
func (c *MergePathClassifier) Stats() MergeStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Reset clears the document and counters.
func (c *MergePathClassifier) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.doc = make(map[string]any)
	c.stats = MergeStats{}
}

// Snapshot exports configuration, document and counters.
func (c *MergePathClassifier) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  1,
		Config:   c.cfg,
		Stats:    c.stats,
		Document: cloneDocument(c.doc),
	}

	var buffer bytes.Buffer
	buffer.WriteString(snapshotMagic)
	if err := gob.NewEncoder(&buffer).Encode(&envelope); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Restore replaces configuration, document and counters from a snapshot.
func (c *MergePathClassifier) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotMagic)) {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	decoder := gob.NewDecoder(bytes.NewReader(data[len(snapshotMagic):]))
	if err := decoder.Decode(&envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != 1 {
		return ErrBadSnapshot
	}

	document := cloneDocument(envelope.Document)
	config := envelope.Config
	stats := envelope.Stats

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = config
	c.doc = document
	c.stats = stats
	return nil
}
