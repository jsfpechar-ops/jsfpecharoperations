package hostnotify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTokenHashIsHMACHexAndNeverRaw(t *testing.T) {
	mac := hmac.New(sha256.New, []byte("secret-a"))
	mac.Write([]byte("raw-token"))
	want := hex.EncodeToString(mac.Sum(nil))

	got := tokenHash("secret-a", "raw-token")
	if got != want {
		t.Fatalf("tokenHash = %s, want %s", got, want)
	}
	if got == "raw-token" || len(got) != 64 {
		t.Fatalf("digest must be 64 hex chars and never the raw token, got %q", got)
	}
	if tokenHash("secret-b", "raw-token") == got {
		t.Fatal("digest must depend on the secret")
	}
}

func TestRawTokenIsURLSafeAndFresh(t *testing.T) {
	a, err := newRawToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := newRawToken()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two tokens must differ")
	}
	if len(a) < 40 || strings.ContainsAny(a, "+/= ") {
		t.Fatalf("token must be long and URL-safe, got %q", a)
	}
}

func TestIssueAndPeekRejectBadInputBeforeTouchingDB(t *testing.T) {
	ctx := context.Background()
	if _, err := IssueToken(ctx, nil, "", 1, KindLeonSendDraft, "t", nil, 0); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("empty secret: got %v", err)
	}
	if _, err := IssueToken(ctx, nil, "s", 1, "drop_tables", "t", nil, 0); !errors.Is(err, ErrBadKind) {
		t.Fatalf("unknown kind: got %v", err)
	}
	if _, err := PeekToken(ctx, nil, "s", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty token: got %v", err)
	}
	if _, err := ConsumeToken(ctx, nil, "s", strings.Repeat("x", 201)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("oversized token: got %v", err)
	}
}

func TestPagesRenderWithoutScriptAndWithoutDashes(t *testing.T) {
	rec := httptest.NewRecorder()
	writePage(rec, http.StatusOK, pageData{Heading: "Send this reply?", Body: "x", Token: "tok", Button: "Send reply"})
	body := rec.Body.String()
	if !strings.Contains(body, `<form method="post" action="/a/tok">`) {
		t.Fatalf("confirmation card has no plain POST form:\n%s", body)
	}
	if strings.Contains(body, "<script") {
		t.Fatal("page must work without JavaScript")
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("token page headers: %v", rec.Header())
	}

	copies := []pageData{gonePage, donePage, failedPage, unavailablePage}
	for _, c := range confirmCopy {
		copies = append(copies, pageData{Title: c.Heading, Heading: c.Heading, Body: c.Body, Button: c.Button})
	}
	for _, p := range copies {
		for _, dash := range []string{"\u2014", "\u2013"} {
			if strings.Contains(p.Heading+p.Body+p.Button, dash) {
				t.Fatalf("UI copy has a dash: %q", p.Heading+p.Body+p.Button)
			}
		}
	}
}

func openTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_hostnotify_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, _ := filepath.Glob(filepath.Join("..", "..", "..", "migrations_pg", "*.sql"))
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		up := string(raw)
		if i := strings.Index(up, "-- +goose Up"); i >= 0 {
			up = up[i+len("-- +goose Up"):]
		}
		if i := strings.Index(up, "-- +goose Down"); i >= 0 {
			up = up[:i]
		}
		if _, err := pool.Exec(ctx, up); err != nil {
			t.Fatalf("migration %s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

func cleanupTenant(t *testing.T, pool *pgxpool.Pool, tenant int64) {
	t.Helper()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM host_action_token WHERE tenant_id = $1`, tenant)
	})
}

func TestActionTokenLifecycle(t *testing.T) {
	pool := openTestDB(t)
	ctx := context.Background()
	const secret = "test-secret"
	tenant := time.Now().UnixNano()
	cleanupTenant(t, pool, tenant)

	raw, err := IssueToken(ctx, pool, secret, tenant, KindLeonSendDraft, "thread-1", map[string]any{"draft": 7}, 0)
	if err != nil {
		t.Fatal(err)
	}

	var rawRows, hashRows int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM host_action_token WHERE tenant_id = $1 AND token_hash = $2`,
		tenant, raw).Scan(&rawRows); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM host_action_token WHERE tenant_id = $1 AND token_hash = $2`,
		tenant, tokenHash(secret, raw)).Scan(&hashRows); err != nil {
		t.Fatal(err)
	}
	if rawRows != 0 || hashRows != 1 {
		t.Fatalf("raw token stored %d times, digest %d times; want 0 and 1", rawRows, hashRows)
	}

	s, err := PeekToken(ctx, pool, secret, raw)
	if err != nil {
		t.Fatal(err)
	}
	if s.ActionKind != KindLeonSendDraft || s.TargetID != "thread-1" || s.TenantID != tenant {
		t.Fatalf("summary = %+v", s)
	}

	a, err := ConsumeToken(ctx, pool, secret, raw)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]int
	if err := json.Unmarshal(a.Payload, &payload); err != nil || payload["draft"] != 7 {
		t.Fatalf("payload = %s err=%v", a.Payload, err)
	}
	if _, err := ConsumeToken(ctx, pool, secret, raw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second consume: got %v, want ErrNotFound", err)
	}
	if _, err := PeekToken(ctx, pool, secret, raw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("peek after consume: got %v, want ErrNotFound", err)
	}
}

func TestExpiredTokenIsRejected(t *testing.T) {
	pool := openTestDB(t)
	ctx := context.Background()
	const secret = "test-secret"
	tenant := time.Now().UnixNano()
	cleanupTenant(t, pool, tenant)

	raw, err := issueToken(ctx, pool, secret, tenant, KindUbyportRetry, "file-9", nil, time.Minute,
		time.Now().UTC().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PeekToken(ctx, pool, secret, raw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired peek: got %v, want ErrNotFound", err)
	}
	if _, err := ConsumeToken(ctx, pool, secret, raw); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired consume: got %v, want ErrNotFound", err)
	}
}

func TestHandlerGetDoesNotConsumeAndPostConsumesOnce(t *testing.T) {
	pool := openTestDB(t)
	ctx := context.Background()
	const secret = "test-secret"
	tenant := time.Now().UnixNano()
	cleanupTenant(t, pool, tenant)

	raw, err := IssueToken(ctx, pool, secret, tenant, KindCleanerReleasePin, "turn-3", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	h := &Handler{DB: pool, Secret: secret, Executors: map[string]Executor{
		KindCleanerReleasePin: ExecutorFunc(func(ctx context.Context, a Action) error {
			calls++
			return nil
		}),
	}}
	mux := http.NewServeMux()
	RegisterRoutes(mux, h)

	do := func(method string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/a/"+raw, nil))
		return rec
	}

	for i := 0; i < 2; i++ {
		rec := do(http.MethodGet)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `action="/a/`+raw+`"`) {
			t.Fatalf("GET %d: code %d", i, rec.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("GET ran the executor %d times", calls)
	}

	if rec := do(http.MethodPost); rec.Code != http.StatusOK {
		t.Fatalf("first POST: code %d", rec.Code)
	}
	if calls != 1 {
		t.Fatalf("first POST ran the executor %d times", calls)
	}
	if rec := do(http.MethodPost); rec.Code != http.StatusGone {
		t.Fatalf("second POST: code %d, want 410", rec.Code)
	}
	if rec := do(http.MethodGet); rec.Code != http.StatusGone {
		t.Fatalf("GET after use: code %d, want 410", rec.Code)
	}
	if calls != 1 {
		t.Fatalf("executor ran %d times, want 1", calls)
	}
}
