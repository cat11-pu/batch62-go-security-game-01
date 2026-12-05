package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while parsing declarations and rendering verdicts.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidDeclaration = errors.New("invalid declaration")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// Disposition is the protective treatment chosen for returned content.
type Disposition int

// Protective treatments for returned content.
const (
	DispositionInline Disposition = iota
	DispositionDownload
	DispositionReject
)

const (
	defaultSniffLimit  = 512
	defaultCharsetName = "utf-8"
	fallbackMediaType  = "application/octet-stream"

	snapshotFormat  = "gsb/batch62-go-safety-vuln-04/content-type-verdict"
	snapshotVersion = 1
)

// Reason codes attached to verdicts so every decision is explainable.
const (
	reasonAgreement           = "declaration-and-sniff-agree"
	reasonDeclaredOnly        = "declaration-only"
	reasonSniffedOnly         = "sniff-only"
	reasonFallback            = "no-declaration-or-sniff-result"
	reasonConflictDowngrade   = "declaration-sniff-conflict-download"
	reasonStrictConflict      = "declaration-sniff-conflict-rejected"
	reasonExpectationMismatch = "expected-type-mismatch-download"
	reasonCharsetBOMReset     = "charset-bom-mismatch-defaulted"
)

// VerdictConfig carries the byte-prefix sniff bound and the default charset.
type VerdictConfig struct {
	SniffLimit     int
	DefaultCharset string
}

// MediaType is a parsed declaration reduced to a bare type and charset.
type MediaType struct {
	Type    string
	Charset string
}

// VerdictRequest describes one returned content decision input.
type VerdictRequest struct {
	DeclaredType string
	Prefix       []byte
	ExpectedType string
	SniffAllowed bool
	Strict       bool
}

// Verdict is the outcome of one content decision.
type Verdict struct {
	MediaType   string
	Charset     string
	Disposition Disposition
	Sniffed     bool
	Reason      string
}

// VerdictStats reports decision counters.
type VerdictStats struct {
	Total    int
	Inline   int
	Download int
	Reject   int
	Sniffed  int
}

// ContentTypeVerdict compares declared types, byte prefixes and expected
// types, then chooses one protective treatment.
type ContentTypeVerdict struct {
	cfg   VerdictConfig
	mu    sync.Mutex
	stats VerdictStats
}

// NewContentTypeVerdict builds a verdict engine with the given configuration.
func NewContentTypeVerdict(cfg VerdictConfig) *ContentTypeVerdict {
	return &ContentTypeVerdict{cfg: cfg}
}

// Config returns the configuration the engine was built with.
func (v *ContentTypeVerdict) Config() VerdictConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cfg
}

// Normalize parses a declared content type into a bare type and charset.
func (v *ContentTypeVerdict) Normalize(raw string) (MediaType, error) {
	return parseDeclaration(raw)
}

// parseDeclaration trims surrounding whitespace, lowercases the bare type,
// validates the type token and extracts the charset parameter. A repeated
// charset with conflicting values drops the charset while keeping the bare
// type; every other parameter is ignored.
func parseDeclaration(raw string) (MediaType, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return MediaType{}, ErrInvalidDeclaration
	}
	parts := strings.Split(trimmed, ";")
	bare := strings.TrimSpace(parts[0])
	slash := strings.IndexByte(bare, '/')
	if slash <= 0 || slash != strings.LastIndexByte(bare, '/') {
		return MediaType{}, ErrInvalidDeclaration
	}
	mainType := strings.ToLower(strings.TrimSpace(bare[:slash]))
	subType := strings.ToLower(strings.TrimSpace(bare[slash+1:]))
	if mainType == "" || subType == "" || !isToken(mainType) || !isToken(subType) {
		return MediaType{}, ErrInvalidDeclaration
	}
	parsed := MediaType{Type: mainType + "/" + subType}

	charset := ""
	haveCharset := false
	conflictingCharset := false
	for _, param := range parts[1:] {
		keyValue := strings.SplitN(param, "=", 2)
		if len(keyValue) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(keyValue[0]))
		if key != "charset" {
			continue
		}
		value := normalizeCharsetValue(keyValue[1])
		if value == "" {
			continue
		}
		if !haveCharset {
			charset = value
			haveCharset = true
		} else if charset != value {
			conflictingCharset = true
		}
	}
	if !conflictingCharset {
		parsed.Charset = charset
	}
	return parsed, nil
}

// isToken reports whether s is an RFC 7230 media-type token.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			continue
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
			continue
		default:
			return false
		}
	}
	return true
}

func normalizeCharsetValue(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.Trim(value, `"'`)
	return strings.ToLower(strings.TrimSpace(value))
}

// effectiveSniffLimit resolves the configured prefix bound; a non-positive
// value falls back to the built-in conservative window.
func effectiveSniffLimit(cfg VerdictConfig) int {
	if cfg.SniffLimit > 0 {
		return cfg.SniffLimit
	}
	return defaultSniffLimit
}

func effectiveDefaultCharset(cfg VerdictConfig) string {
	if charset := strings.TrimSpace(cfg.DefaultCharset); charset != "" {
		return charset
	}
	return defaultCharsetName
}

func truncatePrefix(prefix []byte, limit int) []byte {
	if limit > 0 && len(prefix) > limit {
		return prefix[:limit]
	}
	return prefix
}

var (
	pngSignature   = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	jpegSignature  = []byte{0xFF, 0xD8, 0xFF}
	elfSignature   = []byte{0x7F, 'E', 'L', 'F'}
	machSignatures = [][]byte{
		{0xFE, 0xED, 0xFA, 0xCE},
		{0xCE, 0xFA, 0xED, 0xFE},
		{0xFE, 0xED, 0xFA, 0xCF},
		{0xCF, 0xFA, 0xED, 0xFE},
	}
)

// Sniff inspects the fixed byte prefix and returns a detected media type.
func (v *ContentTypeVerdict) Sniff(prefix []byte) string {
	return sniffForConfig(v.Config(), prefix)
}

func sniffForConfig(cfg VerdictConfig, prefix []byte) string {
	window := truncatePrefix(prefix, effectiveSniffLimit(cfg))
	return sniffBytes(window)
}

// sniffBytes applies the fixed priority order: scripts, HTML, SVG and
// executable markers first, then images and PDF. The result depends only on
// the bytes in the bounded window, so the same prefix always yields the same
// verdict.
func sniffBytes(window []byte) string {
	// Script markers (a <script> tag is active script content).
	if hasPrefixFold(window, []byte("<script")) {
		return "text/html"
	}
	if hasPrefixFold(window, []byte("javascript:")) {
		return "text/javascript"
	}
	if bytes.HasPrefix(window, []byte("#!")) {
		return "text/x-shellscript"
	}

	// HTML markers.
	if hasPrefixFold(window, []byte("<!doctype html")) || hasPrefixFold(window, []byte("<html")) {
		return "text/html"
	}

	// SVG markers (SVG is script-capable and must not be inlined as an image).
	if hasPrefixFold(window, []byte("<svg")) || hasPrefixFold(window, []byte("<!doctype svg")) {
		return "image/svg+xml"
	}

	// Executable binary markers.
	if bytes.HasPrefix(window, []byte("MZ")) {
		return "application/x-msdownload"
	}
	if bytes.HasPrefix(window, elfSignature) {
		return "application/x-executable"
	}
	for _, signature := range machSignatures {
		if bytes.HasPrefix(window, signature) {
			return "application/x-mach-binary"
		}
	}

	// Image markers.
	if bytes.HasPrefix(window, pngSignature) {
		return "image/png"
	}
	if bytes.HasPrefix(window, []byte("GIF87a")) || bytes.HasPrefix(window, []byte("GIF89a")) {
		return "image/gif"
	}
	if bytes.HasPrefix(window, jpegSignature) {
		return "image/jpeg"
	}
	if len(window) >= 12 && bytes.HasPrefix(window, []byte("RIFF")) &&
		window[8] == 'W' && window[9] == 'E' && window[10] == 'B' && window[11] == 'P' {
		return "image/webp"
	}
	if bytes.HasPrefix(window, []byte("BM")) {
		return "image/bmp"
	}

	// PDF marker.
	if bytes.HasPrefix(window, []byte("%PDF-")) {
		return "application/pdf"
	}

	return ""
}

// hasPrefixFold reports whether prefix starts with signature after ASCII
// case folding. Signature bytes are expected to be lowercase.
func hasPrefixFold(prefix, signature []byte) bool {
	if len(prefix) < len(signature) {
		return false
	}
	for i := range signature {
		got := prefix[i]
		if got >= 'A' && got <= 'Z' {
			got += 'a' - 'A'
		}
		if got != signature[i] {
			return false
		}
	}
	return true
}

// normalizeBareType lowercases and strips parameters from a media type.
func normalizeBareType(mediaType string) string {
	normalized := strings.TrimSpace(mediaType)
	if semi := strings.IndexByte(normalized, ';'); semi >= 0 {
		normalized = strings.TrimSpace(normalized[:semi])
	}
	return strings.ToLower(normalized)
}

// IsExecutable reports whether a media type is treated as executable content.
func (v *ContentTypeVerdict) IsExecutable(mediaType string) bool {
	return isExecutableType(mediaType)
}

// isExecutableType covers HTML, XHTML, SVG, script media types and known
// executable binary types. Unknown types are never classified here; callers
// still fail closed through the download-only default disposition.
func isExecutableType(mediaType string) bool {
	typ := normalizeBareType(mediaType)
	if typ == "" {
		return false
	}
	switch typ {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"text/javascript", "application/javascript", "application/x-javascript",
		"text/ecmascript", "application/ecmascript", "application/x-ecmascript",
		"text/x-shellscript", "application/x-shellscript", "application/x-sh",
		"text/x-python", "application/x-python", "text/x-perl", "application/x-perl",
		"text/x-ruby", "application/x-ruby", "text/x-lua", "application/x-lua",
		"application/x-powershell", "application/x-bat", "application/x-cmd",
		"application/x-msdownload", "application/x-msdos-program", "application/x-dosexec",
		"application/x-executable", "application/x-sharedlib", "application/x-pie-executable",
		"application/x-mach-binary", "application/java-archive", "application/x-java-archive",
		"application/java-vm":
		return true
	}
	mainType, subType, hasSlash := strings.Cut(typ, "/")
	if !hasSlash {
		return false
	}
	if mainType == "image" && strings.Contains(subType, "svg") {
		return true
	}
	if mainType == "text" {
		if strings.Contains(subType, "script") {
			return true
		}
		switch subType {
		case "javascript", "ecmascript", "x-javascript", "x-ecmascript",
			"shellscript", "x-shellscript", "sh", "x-sh", "python", "x-python",
			"perl", "x-perl", "ruby", "x-ruby", "lua", "x-lua", "powershell",
			"x-powershell", "bat", "x-bat", "cmd", "x-cmd", "csh", "bash", "zsh":
			return true
		}
	}
	if mainType == "application" {
		for _, marker := range []string{
			"script", "javascript", "ecmascript", "executable", "msdownload",
			"dosexec", "mach-binary", "sharedlib", "pie-executable",
			"shellscript", "x-sh", "powershell", "x-bat", "x-cmd",
		} {
			if strings.Contains(subType, marker) {
				return true
			}
		}
	}
	return false
}

// isInlineSafeType reports the narrow allowlist of content that may be
// inlined: non-executable images, PDF, plain text and JSON.
func isInlineSafeType(mediaType string) bool {
	typ := normalizeBareType(mediaType)
	if typ == "" || isExecutableType(typ) {
		return false
	}
	switch typ {
	case "application/pdf", "text/plain", "application/json", "text/json":
		return true
	}
	mainType, subType, hasSlash := strings.Cut(typ, "/")
	if !hasSlash {
		return false
	}
	if mainType == "image" {
		return true
	}
	if mainType == "application" && strings.HasSuffix(subType, "+json") {
		return true
	}
	return false
}

// dispositionForType is the type-driven protective treatment before the
// conflict and expectation rules are applied.
func dispositionForType(mediaType string) Disposition {
	if isExecutableType(mediaType) || !isInlineSafeType(mediaType) {
		return DispositionDownload
	}
	return DispositionInline
}

// strictnessRank orders type classes by how protective the required
// treatment is: executable active content outranks the unknown binary
// fallback, which outranks other download-only types, which outrank the
// inline-safe allowlist.
func strictnessRank(mediaType string) int {
	typ := normalizeBareType(mediaType)
	switch {
	case isExecutableType(typ):
		return 3
	case typ == fallbackMediaType:
		return 2
	case isInlineSafeType(typ):
		return 0
	default:
		return 1
	}
}

// Stricter returns the stricter of two media types, or the normalized common
// type when the inputs denote the same type. Ties between distinct types are
// resolved deterministically in favour of the first argument.
func (v *ContentTypeVerdict) Stricter(a, b string) string {
	return stricterTypes(a, b)
}

func stricterTypes(a, b string) string {
	normalizedA := normalizeBareType(a)
	normalizedB := normalizeBareType(b)
	if normalizedA == normalizedB {
		return normalizedA
	}
	if strictnessRank(normalizedA) >= strictnessRank(normalizedB) {
		return normalizedA
	}
	return normalizedB
}

func isTextMediaType(mediaType string) bool {
	return strings.HasPrefix(normalizeBareType(mediaType), "text/")
}

// bomEncoding identifies the Unicode byte order mark at the start of prefix.
func bomEncoding(prefix []byte) string {
	switch {
	case len(prefix) >= 3 && bytes.Equal(prefix[:3], []byte{0xEF, 0xBB, 0xBF}):
		return "utf-8"
	case len(prefix) >= 4 && prefix[0] == 0x00 && prefix[1] == 0x00 && prefix[2] == 0xFE && prefix[3] == 0xFF:
		return "utf-32-be"
	case len(prefix) >= 4 && prefix[0] == 0xFF && prefix[1] == 0xFE && prefix[2] == 0x00 && prefix[3] == 0x00:
		return "utf-32-le"
	case len(prefix) >= 2 && prefix[0] == 0xFE && prefix[1] == 0xFF:
		return "utf-16-be"
	case len(prefix) >= 2 && prefix[0] == 0xFF && prefix[1] == 0xFE:
		return "utf-16-le"
	default:
		return ""
	}
}

// charsetFamily reduces a charset label to a comparable Unicode family.
func charsetFamily(charset string) string {
	label := strings.ToLower(strings.Trim(charset, `"'`))
	var compact strings.Builder
	for i := 0; i < len(label); i++ {
		c := label[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			compact.WriteByte(c)
		}
	}
	name := compact.String()
	switch {
	case strings.HasPrefix(name, "utf8"):
		return "utf-8"
	case strings.HasPrefix(name, "utf16"):
		switch {
		case strings.Contains(name, "be"):
			return "utf-16-be"
		case strings.Contains(name, "le"):
			return "utf-16-le"
		default:
			return "utf-16"
		}
	case strings.HasPrefix(name, "utf32"):
		switch {
		case strings.Contains(name, "be"):
			return "utf-32-be"
		case strings.Contains(name, "le"):
			return "utf-32-le"
		default:
			return "utf-32"
		}
	default:
		return name
	}
}

// charsetContradictsBOM reports whether a declared charset is incompatible
// with the byte order mark observed in the prefix. A generic UTF-16/32
// label is compatible with either endian BOM because the BOM selects it.
func charsetContradictsBOM(declaredCharset string, prefix []byte) bool {
	bom := bomEncoding(prefix)
	if bom == "" || strings.TrimSpace(declaredCharset) == "" {
		return false
	}
	declared := charsetFamily(declaredCharset)
	switch bom {
	case "utf-8":
		return declared != "utf-8"
	case "utf-16-le", "utf-16-be":
		return declared != "utf-16" && declared != bom
	case "utf-32-le", "utf-32-be":
		return declared != "utf-32" && declared != bom
	default:
		return false
	}
}

// normalizedExpected extracts the caller expectation as a bare type. A missing
// or unparseable expectation contributes no constraint; it can never raise
// the treatment above the type-driven policy.
func normalizedExpected(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", false
	}
	parsed, err := parseDeclaration(raw)
	if err != nil {
		return "", false
	}
	return parsed.Type, true
}

// Decide renders one content verdict. The whole resolution and the stats
// update run inside the same critical section, so concurrent decisions are
// serialized and each counter increment is atomic.
func (v *ContentTypeVerdict) Decide(req VerdictRequest) (Verdict, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.decideLocked(req)
}

func (v *ContentTypeVerdict) decideLocked(req VerdictRequest) (Verdict, error) {
	cfg := v.cfg

	var declared *MediaType
	if strings.TrimSpace(req.DeclaredType) != "" {
		parsed, err := parseDeclaration(req.DeclaredType)
		if err != nil {
			return Verdict{}, err
		}
		declared = &parsed
	}

	sniffedType := ""
	sniffMatched := false
	if req.SniffAllowed {
		sniffedType = sniffForConfig(cfg, req.Prefix)
		sniffMatched = sniffedType != ""
	}

	charset := ""
	charsetBOMReset := false
	if declared != nil && declared.Charset != "" {
		charset = declared.Charset
		if charsetContradictsBOM(charset, req.Prefix) {
			charset = ""
			charsetBOMReset = true
		}
	}

	finalType := fallbackMediaType
	conflict := false
	switch {
	case !req.SniffAllowed:
		// Sniffing is disabled: the declaration is the only type source and
		// the prefix must never be guessed from.
		if declared != nil {
			finalType = declared.Type
		}
	case declared != nil && sniffMatched:
		if declared.Type == sniffedType {
			finalType = declared.Type
		} else {
			conflict = true
			finalType = stricterTypes(declared.Type, sniffedType)
		}
	case declared != nil:
		finalType = declared.Type
	case sniffMatched:
		finalType = sniffedType
	default:
		// Neither a declaration nor a usable sniff result: fail closed.
		finalType = fallbackMediaType
	}

	if charset == "" && isTextMediaType(finalType) {
		charset = effectiveDefaultCharset(cfg)
	}

	disposition := dispositionForType(finalType)
	reason := reasonDeclaredOnly
	switch {
	case conflict && req.Strict:
		disposition = DispositionReject
		reason = reasonStrictConflict
	case conflict:
		// Non-strict disagreement only downgrades to download; the type is
		// already the stricter party.
		disposition = DispositionDownload
		reason = reasonConflictDowngrade
	case !req.SniffAllowed && declared == nil:
		reason = reasonFallback
	case req.SniffAllowed && declared != nil && sniffMatched:
		reason = reasonAgreement
	case req.SniffAllowed && declared == nil && sniffMatched:
		reason = reasonSniffedOnly
	case req.SniffAllowed && declared != nil && !sniffMatched:
		reason = reasonDeclaredOnly
	case !req.SniffAllowed && declared != nil:
		reason = reasonDeclaredOnly
	default:
		reason = reasonFallback
	}

	// The expectation influences treatment only; it never rewrites the type.
	if !conflict {
		if expected, ok := normalizedExpected(req.ExpectedType); ok && expected != finalType {
			disposition = DispositionDownload
			reason = reasonExpectationMismatch
		}
	}
	if charsetBOMReset {
		reason += ";" + reasonCharsetBOMReset
	}

	verdict := Verdict{
		MediaType:   finalType,
		Charset:     charset,
		Disposition: disposition,
		Sniffed:     sniffMatched,
		Reason:      reason,
	}

	v.stats.Total++
	switch disposition {
	case DispositionInline:
		v.stats.Inline++
	case DispositionDownload:
		v.stats.Download++
	case DispositionReject:
		v.stats.Reject++
	}
	if verdict.Sniffed {
		v.stats.Sniffed++
	}

	return verdict, nil
}

// DecideAll renders verdicts for a batch of requests. On the first error it
// returns the verdicts already completed and that error.
func (v *ContentTypeVerdict) DecideAll(reqs []VerdictRequest) ([]Verdict, error) {
	verdicts := make([]Verdict, 0, len(reqs))
	for _, req := range reqs {
		verdict, err := v.Decide(req)
		if err != nil {
			return verdicts, err
		}
		verdicts = append(verdicts, verdict)
	}
	return verdicts, nil
}

// Stats reports the current decision counters.
func (v *ContentTypeVerdict) Stats() VerdictStats {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stats
}

// Reset clears the decision counters without changing configuration.
func (v *ContentTypeVerdict) Reset() {
	v.mu.Lock()
	v.stats = VerdictStats{}
	v.mu.Unlock()
}

// snapshotPayload is the versioned, self-describing snapshot envelope.
type snapshotPayload struct {
	Format  string        `json:"format"`
	Version int           `json:"version"`
	Config  VerdictConfig `json:"config"`
	Stats   VerdictStats  `json:"stats"`
}

// Snapshot exports configuration and counters.
func (v *ContentTypeVerdict) Snapshot() ([]byte, error) {
	v.mu.Lock()
	payload := snapshotPayload{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Config:  v.cfg,
		Stats:   v.stats,
	}
	v.mu.Unlock()
	return json.Marshal(payload)
}

// Restore replaces configuration and counters from a snapshot. An empty or
// unrecognised payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (v *ContentTypeVerdict) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	v.cfg = payload.Config
	v.stats = payload.Stats
	v.mu.Unlock()
	return nil
}
