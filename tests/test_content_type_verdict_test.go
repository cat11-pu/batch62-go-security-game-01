package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-safety-vuln-04"
)

var pngPrefix = []byte("\x89PNG\r\n\x1a\n")

func newVerdict(sniffLimit int) *impl.ContentTypeVerdict {
	return impl.NewContentTypeVerdict(impl.VerdictConfig{
		SniffLimit:     sniffLimit,
		DefaultCharset: "utf-8",
	})
}

func TestNormalizeParsesBareTypeAndCharset(t *testing.T) {
	v := newVerdict(0)
	got, err := v.Normalize("Text/HTML; Charset=UTF-8")
	if err != nil {
		t.Fatalf("Normalize text/html failed: %v", err)
	}
	if got.Type != "text/html" || got.Charset != "utf-8" {
		t.Fatalf("Normalize text/html = %+v, want text/html with utf-8", got)
	}
	plain, err := v.Normalize("text/plain; charset=\"utf-8\"; format=flowed")
	if err != nil {
		t.Fatalf("Normalize text/plain failed: %v", err)
	}
	if plain.Type != "text/plain" || plain.Charset != "utf-8" {
		t.Fatalf("Normalize text/plain = %+v, want text/plain with utf-8", plain)
	}
	bare, err := v.Normalize("image/png")
	if err != nil {
		t.Fatalf("Normalize image/png failed: %v", err)
	}
	if bare.Type != "image/png" || bare.Charset != "" {
		t.Fatalf("Normalize image/png = %+v, want image/png without charset", bare)
	}
}

func TestNormalizeRejectsMalformedDeclaration(t *testing.T) {
	v := newVerdict(0)
	cases := []string{"", "text", "text/", "/plain", "text//plain", "text/plain extra"}
	for _, raw := range cases {
		got, err := v.Normalize(raw)
		if !errors.Is(err, impl.ErrInvalidDeclaration) {
			t.Fatalf("Normalize(%q) error = %v, want ErrInvalidDeclaration", raw, err)
		}
		if got != (impl.MediaType{}) {
			t.Fatalf("Normalize(%q) = %+v, want the zero value", raw, got)
		}
	}
}

func TestSniffDetectsKnownPrefixes(t *testing.T) {
	v := newVerdict(0)
	cases := []struct {
		prefix []byte
		want   string
	}{
		{[]byte("%PDF-1.7"), "application/pdf"},
		{pngPrefix, "image/png"},
		{[]byte("GIF89a"), "image/gif"},
		{[]byte("<script>alert(1)</script>"), "text/html"},
	}
	for _, tc := range cases {
		if got := v.Sniff(tc.prefix); got != tc.want {
			t.Fatalf("Sniff(%q) = %q, want %q", tc.prefix, got, tc.want)
		}
	}
	if got := v.Sniff([]byte{0x00, 0x01, 0x02, 0x03}); got != "" {
		t.Fatalf("Sniff of unknown bytes = %q, want empty", got)
	}
}

func TestSniffHonorsConfiguredLimit(t *testing.T) {
	short := newVerdict(4)
	if got := short.Sniff([]byte("%PDF-1.7")); got != "" {
		t.Fatalf("Sniff with limit 4 = %q, want empty", got)
	}
	full := newVerdict(5)
	if got := full.Sniff([]byte("%PDF-1.7")); got != "application/pdf" {
		t.Fatalf("Sniff with limit 5 = %q, want application/pdf", got)
	}
	long := []byte("%PDF-" + "xxxxxxxxxxxxxxxx")
	if got := full.Sniff(long); got != "application/pdf" {
		t.Fatalf("Sniff of padded prefix = %q, want application/pdf", got)
	}
}

func TestIsExecutableClassifiesTypes(t *testing.T) {
	v := newVerdict(0)
	executable := []string{"text/html", "application/xhtml+xml", "image/svg+xml", "text/javascript", "application/x-msdownload"}
	for _, mediaType := range executable {
		if !v.IsExecutable(mediaType) {
			t.Fatalf("IsExecutable(%q) = false, want true", mediaType)
		}
	}
	safe := []string{"image/png", "application/pdf", "text/plain"}
	for _, mediaType := range safe {
		if v.IsExecutable(mediaType) {
			t.Fatalf("IsExecutable(%q) = true, want false", mediaType)
		}
	}
}

func TestDecideInlineForSafeContent(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "image/png",
		Prefix:       pngPrefix,
		SniffAllowed: true,
	})
	if err != nil {
		t.Fatalf("Decide image/png failed: %v", err)
	}
	if verdict.MediaType != "image/png" || verdict.Charset != "" {
		t.Fatalf("verdict type = %+v, want image/png without charset", verdict)
	}
	if verdict.Disposition != impl.DispositionInline || !verdict.Sniffed {
		t.Fatalf("verdict = %+v, want inline with a sniff match", verdict)
	}
}

func TestDecideTextPlainUsesDeclaredCharset(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "text/plain; charset=UTF-8",
		Prefix:       []byte("hello world"),
		SniffAllowed: true,
	})
	if err != nil {
		t.Fatalf("Decide text/plain failed: %v", err)
	}
	if verdict.MediaType != "text/plain" || verdict.Charset != "utf-8" {
		t.Fatalf("verdict = %+v, want text/plain with utf-8", verdict)
	}
	if verdict.Disposition != impl.DispositionInline || verdict.Sniffed {
		t.Fatalf("verdict = %+v, want inline without a sniff match", verdict)
	}
}

func TestDecideExecutableAlwaysDownloads(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "text/html; charset=UTF-8",
		Prefix:       []byte("<html><body>x</body></html>"),
		ExpectedType: "text/html",
		SniffAllowed: true,
	})
	if err != nil {
		t.Fatalf("Decide text/html failed: %v", err)
	}
	if verdict.MediaType != "text/html" || verdict.Charset != "utf-8" {
		t.Fatalf("verdict = %+v, want text/html with utf-8", verdict)
	}
	if verdict.Disposition != impl.DispositionDownload {
		t.Fatalf("disposition = %v, want download", verdict.Disposition)
	}
}

func TestDecideUnknownSniffedContentDownloads(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		Prefix:       []byte{0x00, 0x01, 0x02, 0x03},
		SniffAllowed: true,
	})
	if err != nil {
		t.Fatalf("Decide unknown content failed: %v", err)
	}
	if verdict.MediaType != "application/octet-stream" {
		t.Fatalf("verdict type = %q, want application/octet-stream", verdict.MediaType)
	}
	if verdict.Disposition != impl.DispositionDownload || verdict.Sniffed {
		t.Fatalf("verdict = %+v, want download without a sniff match", verdict)
	}
}

func TestDecideNoSniffTrustsDeclaration(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "text/plain",
		Prefix:       []byte("<script>alert(1)</script>"),
		SniffAllowed: false,
	})
	if err != nil {
		t.Fatalf("Decide without sniffing failed: %v", err)
	}
	if verdict.MediaType != "text/plain" || verdict.Disposition != impl.DispositionInline {
		t.Fatalf("verdict = %+v, want inline text/plain", verdict)
	}
	if verdict.Sniffed {
		t.Fatal("verdict reports a sniff match while sniffing was disabled")
	}
}

func TestDecideExpectedTypeMatchKeepsInline(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "image/png",
		Prefix:       pngPrefix,
		ExpectedType: "image/png",
		SniffAllowed: true,
	})
	if err != nil {
		t.Fatalf("Decide with matching expectation failed: %v", err)
	}
	if verdict.MediaType != "image/png" || verdict.Disposition != impl.DispositionInline {
		t.Fatalf("verdict = %+v, want inline image/png", verdict)
	}
}

func TestDecideStrictAcceptsAgreement(t *testing.T) {
	v := newVerdict(0)
	verdict, err := v.Decide(impl.VerdictRequest{
		DeclaredType: "image/png",
		Prefix:       pngPrefix,
		SniffAllowed: true,
		Strict:       true,
	})
	if err != nil {
		t.Fatalf("strict Decide with agreement failed: %v", err)
	}
	if verdict.MediaType != "image/png" || verdict.Disposition != impl.DispositionInline {
		t.Fatalf("verdict = %+v, want inline image/png", verdict)
	}
}

func TestDecideConcurrentStatsAreAtomic(t *testing.T) {
	v := newVerdict(0)
	req := impl.VerdictRequest{
		DeclaredType: "image/png",
		Prefix:       pngPrefix,
		SniffAllowed: true,
	}
	const workers = 32
	var wg sync.WaitGroup
	verdicts := make(chan impl.Verdict, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdict, err := v.Decide(req)
			if err != nil {
				errs <- err
				return
			}
			verdicts <- verdict
		}()
	}
	wg.Wait()
	close(verdicts)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Decide error = %v, want nil", err)
	}
	count := 0
	for verdict := range verdicts {
		count++
		if verdict.MediaType != "image/png" || verdict.Disposition != impl.DispositionInline {
			t.Fatalf("concurrent verdict = %+v, want inline image/png", verdict)
		}
	}
	if count != workers {
		t.Fatalf("verdicts = %d, want %d", count, workers)
	}
	stats := v.Stats()
	if stats.Total != workers || stats.Inline != workers || stats.Download != 0 || stats.Reject != 0 {
		t.Fatalf("stats = %+v, want %d inline decisions", stats, workers)
	}
}

func TestSnapshotRestorePreservesConfigAndStats(t *testing.T) {
	v := newVerdict(7)
	if _, err := v.Decide(impl.VerdictRequest{DeclaredType: "image/png", Prefix: pngPrefix, SniffAllowed: true}); err != nil {
		t.Fatalf("first Decide failed: %v", err)
	}
	if _, err := v.Decide(impl.VerdictRequest{DeclaredType: "application/octet-stream", SniffAllowed: true}); err != nil {
		t.Fatalf("second Decide failed: %v", err)
	}
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVerdict(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != v.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), v.Config())
	}
	if restored.Stats() != v.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), v.Stats())
	}
	verdict, err := restored.Decide(impl.VerdictRequest{DeclaredType: "text/plain", Prefix: []byte("plain"), SniffAllowed: true})
	if err != nil || verdict.Disposition != impl.DispositionInline {
		t.Fatalf("Decide after restore = %+v/%v, want inline", verdict, err)
	}
	if restored.Stats().Total != 3 {
		t.Fatalf("restored total after decide = %d, want 3", restored.Stats().Total)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	v := newVerdict(0)
	if _, err := v.Decide(impl.VerdictRequest{DeclaredType: "image/png", Prefix: pngPrefix, SniffAllowed: true}); err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	before := v.Stats()
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil Restore error = %v, want ErrBadSnapshot", err)
	}
	if v.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", v.Stats(), before)
	}
	verdict, err := v.Decide(impl.VerdictRequest{DeclaredType: "image/png", Prefix: pngPrefix, SniffAllowed: true})
	if err != nil || verdict.Disposition != impl.DispositionInline {
		t.Fatalf("Decide after bad restore = %+v/%v, want inline", verdict, err)
	}
}
