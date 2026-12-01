package layout

import (
	"bytes"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

func TestStatelessFuncsCannotBeShadowed(t *testing.T) {
	fsys := fstest.MapFS{
		"page.html": {Data: []byte(`{{define "page"}}ok{{end}}`)},
	}
	for _, name := range []string{"kv", "icon", "seq", "t", "csrf"} {
		_, err := ParseFuncs(hostweb.Catalog{}, template.FuncMap{name: func() string { return "x" }}, fsys, "page.html")
		if err == nil {
			t.Errorf("ParseFuncs(%q) succeeded, want override error", name)
		}
	}
}

func TestRenderConcurrentFuncMapIsolation(t *testing.T) {
	cat := hostweb.Catalog{
		"en": {"hello": "Hello"},
		"cs": {"hello": "Ahoj"},
	}
	fsys := fstest.MapFS{
		"page.html": {Data: []byte(`{{define "page"}}<p data-lang="{{lang}}" data-csrf="{{csrf}}" data-seq="{{len (seq 3)}}">{{t "hello"}}</p>{{end}}`)},
	}
	tpl, err := Parse(cat, fsys, "page.html")
	if err != nil {
		t.Fatal(err)
	}
	env := Env{
		Now:    time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
		Getenv: func(string) string { return "" },
	}

	const workers = 12
	const iters = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			lang := "en"
			wantGreeting := "Hello"
			if id%2 == 1 {
				lang = "cs"
				wantGreeting = "Ahoj"
			}
			for i := 0; i < iters; i++ {
				token := "tok-" + string(rune('a'+id))
				req := httptest.NewRequest(http.MethodGet, "/?lang="+lang, nil)
				rec := httptest.NewRecorder()
				if err := render(rec, req, env, shell{SignedIn: true}, token, Page{Title: "T"}, tpl, "page", nil); err != nil {
					errs <- err
					return
				}
				body := rec.Body.String()
				if !strings.Contains(body, `data-lang="`+lang+`"`) ||
					!strings.Contains(body, `data-csrf="`+token+`"`) ||
					!strings.Contains(body, `data-seq="3"`) ||
					!strings.Contains(body, ">"+wantGreeting+"</p>") {
					t.Errorf("unexpected render output for lang=%s token=%s: %q", lang, token, body)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent render failed: %v", err)
	}
}

func TestRenderBufPoolResetAndOversizedCap(t *testing.T) {
	b := getRenderBuf()
	if b.Len() != 0 {
		t.Fatalf("getRenderBuf Len = %d, want 0", b.Len())
	}
	if b.Cap() < defaultRenderBufCap {
		t.Fatalf("getRenderBuf Cap = %d, want >= %d", b.Cap(), defaultRenderBufCap)
	}
	b.WriteString("stale-data")
	putRenderBuf(b)

	// Re-acquired buffer must be reset (never leak prior content).
	b2 := getRenderBuf()
	if b2.Len() != 0 {
		t.Fatalf("reused buffer Len = %d, want 0", b2.Len())
	}
	putRenderBuf(b2)

	// Oversized buffer (>256 KiB) must be dropped rather than retained in the pool.
	big := bytes.NewBuffer(make([]byte, 0, maxPooledRenderBufCap+1024))
	big.WriteString("oversized")
	putRenderBuf(big)

	for i := 0; i < 8; i++ {
		got := getRenderBuf()
		if got.Cap() > maxPooledRenderBufCap {
			t.Fatalf("pool retained oversized buffer with Cap=%d > %d", got.Cap(), maxPooledRenderBufCap)
		}
		putRenderBuf(got)
	}
}
