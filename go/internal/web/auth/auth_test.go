package auth

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRoutesBuildWithoutPool: the route list must not touch the pool.
func TestRoutesBuildWithoutPool(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Routes(nil, func(string) string { return "" }, time.Now) {
		if r.Handler == nil || seen[r.Pattern] || r.Pattern == "GET /" {
			t.Errorf("bad route %q", r.Pattern)
		}
		seen[r.Pattern] = true
	}
	if len(seen) != 41 {
		t.Errorf("%d routes, want 41", len(seen))
	}
}

// TestCatalogHasEveryKey: every key in i18n_keys.txt has en and cs text (vi
// may miss one; T falls back to en, as host_i18n.translate does).
func TestCatalogHasEveryKey(t *testing.T) {
	f, err := os.Open("i18n_keys.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		key := strings.TrimSpace(s.Text())
		if key == "" || strings.HasPrefix(key, "#") {
			continue
		}
		for _, lang := range []string{"en", "cs"} {
			if catalog[lang][key] == "" {
				t.Errorf("%s has no %s text", key, lang)
			}
		}
	}
}

func TestSupportReasonAndPathID(t *testing.T) {
	for in, want := range map[string]string{"  needs\n help\x1cnow ": "needs help now", "abc": "", " a b c ": "a b c", strings.Repeat("x", 301): ""} {
		if got := supportReason(in); got != want {
			t.Errorf("supportReason(%q) = %q, want %q", in, got, want)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /x/{id}", func(w http.ResponseWriter, r *http.Request) {
		if id, ok := pathID(w, r, "user_id"); ok {
			w.Header().Set("X-ID", itoa(id))
		}
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/x/a%3Cb", nil))
	want := `{"detail":[{"type":"int_parsing","loc":["path","user_id"],"msg":"Input should be a valid integer, unable to parse string as an integer","input":"a<b"}]}`
	if rec.Code != 422 || rec.Body.String() != want {
		t.Errorf("422: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/x/42", nil))
	if rec.Header().Get("X-ID") != "42" {
		t.Errorf("id 42 not parsed")
	}
}

func TestStagingConsoleMail(t *testing.T) {
	envOf := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	cases := []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"staging console", map[string]string{"UBYHOST_DEPLOYMENT": "staging", "UBYHOST_MAIL_BACKEND": "console"}, true},
		{"staging disabled", map[string]string{"UBYHOST_DEPLOYMENT": "staging", "UBYHOST_MAIL_BACKEND": "disabled"}, true},
		{"staging default backend", map[string]string{"UBYHOST_DEPLOYMENT": "staging"}, true},
		{"staging ses", map[string]string{"UBYHOST_DEPLOYMENT": "staging", "UBYHOST_MAIL_BACKEND": "ses"}, false},
		{"staging ses padded upper", map[string]string{"UBYHOST_DEPLOYMENT": "staging", "UBYHOST_MAIL_BACKEND": "  SES "}, false},
		{"production console", map[string]string{"UBYHOST_DEPLOYMENT": "production", "UBYHOST_MAIL_BACKEND": "console"}, false},
		{"local console", map[string]string{"UBYHOST_DEPLOYMENT": "local", "UBYHOST_MAIL_BACKEND": "console"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stagingConsoleMail(envOf(tc.env)); got != tc.want {
				t.Fatalf("stagingConsoleMail(%v) = %v, want %v", tc.env, got, tc.want)
			}
		})
	}
}
