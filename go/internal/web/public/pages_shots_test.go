package public

import (
	"net/http"
	"os"
	"testing"
)

// TestServePagesForScreenshots serves all public marketing pages, guides,
// commercial landing pages, calculator, and App/app/static on PUBLIC_PAGES_SHOTS_ADDR
// until the process is stopped, for visual review screenshots. Skipped when unset.
func TestServePagesForScreenshots(t *testing.T) {
	addr := os.Getenv("PUBLIC_PAGES_SHOTS_ADDR")
	if addr == "" {
		t.Skip("PUBLIC_PAGES_SHOTS_ADDR not set")
	}
	env := map[string]string{
		"UBYHOST_PUBLIC_BASE_URL": "http://" + addr,
		"UBYHOST_SECRET_KEY":      "public-legal-golden-secret-not-real-0123",
		"UBYHOST_SIGNUP_ENABLED":  "1",
	}
	mux := pagesMux(Deps{Getenv: func(k string) string { return env[k] }})
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("../../../../App/app/static"))))
	t.Fatal(http.ListenAndServe(addr, mux))
}
