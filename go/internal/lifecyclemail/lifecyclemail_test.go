package lifecyclemail

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const goldenDir = "testdata/lifecycle_mail"

// outboxRow keeps the columns the golden compares (no timestamps, no ids).
type outboxRow struct {
	Key           string  `json:"idempotency_key"`
	Kind          string  `json:"kind"`
	To            string  `json:"to_email"`
	CC            *string `json:"cc_email"`
	Subject       string  `json:"subject"`
	Payload       string  `json:"payload"`
	State         string  `json:"state"`
	Attempts      int64   `json:"attempts"`
	OwnerUserID   *int64  `json:"owner_user_id"`
	ReservationID *int64  `json:"reservation_id"`
	ApartmentID   *int64  `json:"apartment_id"`
}

type expected struct {
	Env  map[string]string `json:"env"`
	Runs []struct {
		Now         string              `json:"now"`
		Summary     map[string]int      `json:"summary"`
		OutboxTotal int                 `json:"outbox_total"`
		Outbox      []outboxRow         `json:"outbox"`
		Sent        []map[string]any    `json:"sent"`
		Settings    []map[string]string `json:"settings"`
	} `json:"runs"`
	Builds []struct {
		Kind, Subject, Text, HTML string
		URL                       string `json:"unsubscribe_url"`
	} `json:"builds"`
	Tokens []struct {
		UserID                    int64 `json:"user_id"`
		Address, Hash, Token, URL string
	} `json:"tokens"`
}

func loadExpected(t *testing.T) (expected, func(string) string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(goldenDir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var e expected
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	return e, func(k string) string { return e.Env[k] }
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := fmt.Sprintf("ubyhost_go_lifecycle_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal("admin connect failed")
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		if c, err := pgx.Connect(context.Background(), base); err == nil {
			_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
			c.Close(context.Background())
		}
	})
	cfg, err := pgxpool.ParseConfig(base)
	if err != nil {
		t.Fatal("bad UBYHOST_TEST_DATABASE_URL")
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, err := filepath.Glob("../../../App/migrations_pg/*.sql")
	if err != nil || len(files) == 0 {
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
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
	}
	return pool
}

// loadFixture inserts fixture.json (tables in order) into pool.
func loadFixture(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(goldenDir, "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tables []struct {
		Table string                       `json:"table"`
		Rows  []map[string]json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(raw, &tables); err != nil {
		t.Fatal(err)
	}
	for _, tb := range tables {
		for _, row := range tb.Rows {
			cols := make([]string, 0, len(row))
			for c := range row {
				cols = append(cols, c)
			}
			sort.Strings(cols)
			marks, args := make([]string, len(cols)), make([]any, len(cols))
			for i, c := range cols {
				marks[i] = fmt.Sprintf("$%d", i+1)
				dec := json.NewDecoder(bytes.NewReader(row[c]))
				dec.UseNumber()
				if err := dec.Decode(&args[i]); err != nil {
					t.Fatal(err)
				}
				if n, ok := args[i].(json.Number); ok {
					if args[i], err = n.Int64(); err != nil {
						t.Fatal(err)
					}
				}
			}
			sql := "INSERT INTO " + tb.Table + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(marks, ", ") + ")"
			if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
				t.Fatalf("fixture %s: %v", tb.Table, err)
			}
		}
	}
}

// rowsJSON runs a query that returns one json array and decodes it into out.
func rowsJSON(t *testing.T, pool *pgxpool.Pool, query string, out any) {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(context.Background(), query).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

func readOutbox(t *testing.T, pool *pgxpool.Pool) (rows []outboxRow) {
	rowsJSON(t, pool, `SELECT COALESCE(json_agg(json_build_object('idempotency_key', idempotency_key,
		'kind', kind, 'to_email', to_email, 'cc_email', cc_email, 'subject', subject, 'payload', payload,
		'state', state, 'attempts', attempts, 'owner_user_id', owner_user_id, 'reservation_id', reservation_id,
		'apartment_id', apartment_id) ORDER BY id), '[]'::json) FROM email_outbox`, &rows)
	return rows
}

func TestRunDailyGolden(t *testing.T) {
	_, getenv := loadExpected(t)
	pool := testPool(t)
	ctx := context.Background()
	cfg := ConfigFromEnv(getenv)

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	// Seed 9 hosts covering all B9 3-email-cap rules and deep-link paths.
	now := time.Date(2026, 3, 10, 8, 30, 0, 0, time.UTC) // 09:30 Europe/Prague
	created := "2026-01-01T00:00:00+00:00"
	hosts := []struct {
		id     int64
		lang   string
		optOut int
		email  string
	}{
		{1, "cs", 0, "h1@example.test"}, // logged in 25h ago, 0 props -> Tip 1 (cs, /welcome)
		{2, "en", 0, "h2@example.test"}, // logged in 10h ago -> too early (< 24h)
		{3, "cs", 1, "h3@example.test"}, // opted out -> 0 tips
		{4, "en", 0, "h4@example.test"}, // prop 4d ago, no cal/manual -> Tip 2 (en, /apartments/104/setup/calendar)
		{5, "cs", 0, "h5@example.test"}, // prop 4d ago, manual stay -> moot for Tip 2
		{6, "vi", 0, "h6@example.test"}, // prop 8d ago, manual stay, demo guest only -> Tip 3a (vi, /apartments/106/setup/guest_link)
		{7, "cs", 0, "h7@example.test"}, // prop 8d ago, manual stay, real guest, no UbyPort -> Tip 3b (cs, /apartments/107/setup/police)
		{8, "cs", 0, "h8@example.test"}, // fully active host (prop + ical + real guest + UbyPort) -> 0 tips
		{9, "cs", 0, "h9@example.test"}, // already sent lifecycle_no_guest, now has real guest & no UbyPort -> capped (0 tips)
	}
	for _, h := range hosts {
		exec(`INSERT INTO user_account (id, username, password_hash, role, active, onboarding_emails_opt_out, lang, created_at)
			VALUES ($1, $2, 'x', 'host', 1, $3, $4, $5)`,
			h.id, fmt.Sprintf("host%d", h.id), h.optOut, h.lang, created)
		exec(`INSERT INTO legal_entity (id, owner_user_id, name, contact_email, created_at)
			VALUES ($1, $1, $2, $3, $4)`,
			h.id, fmt.Sprintf("Entity %d", h.id), h.email, created)
	}

	// Logins
	exec(`INSERT INTO audit (id, owner_user_id, action, at) VALUES (1, 1, 'login', '2026-03-09T07:00:00+00:00')`)
	exec(`INSERT INTO audit (id, owner_user_id, action, at) VALUES (2, 2, 'login', '2026-03-09T22:30:00+00:00')`)
	exec(`INSERT INTO audit (id, owner_user_id, action, at) VALUES (3, 3, 'login', '2026-03-08T08:00:00+00:00')`)

	// Properties
	exec(`INSERT INTO apartment (id, owner_user_id, internal_name, uby_ws_user, uby_idub, active, created_at) VALUES
		(104, 4, 'Apt 4', '', '', 1, '2026-03-06T08:00:00+00:00'),
		(105, 5, 'Apt 5', '', '', 1, '2026-03-06T08:00:00+00:00'),
		(106, 6, 'Apt 6', '', '', 1, '2026-03-02T08:00:00+00:00'),
		(107, 7, 'Apt 7', '', '', 1, '2026-03-02T08:00:00+00:00'),
		(108, 8, 'Apt 8', 'UBY-WS_TEST', '123456789012', 1, '2026-03-02T08:00:00+00:00'),
		(109, 9, 'Apt 9', '', '', 1, '2026-03-02T08:00:00+00:00')`)

	// Active iCal feed for host 8
	exec(`INSERT INTO ical_feed (id, apartment_id, url, active, last_status, created_at)
		VALUES (1, 108, 'https://cal.example.test/8.ics', 1, 'ok', '2026-03-02T09:00:00+00:00')`)

	// Reservations: manual stays for 5, 6, 7, 9; demo completed for 6; real completed for 7, 8, 9
	exec(`INSERT INTO reservation (id, apartment_id, uid, date_from, date_to, source, status, registration_completed_at, created_at, updated_at) VALUES
		(1, 105, 'm-5', '2026-03-10', '2026-03-12', 'manual', 'active', NULL, '2026-03-06T09:00:00+00:00', '2026-03-06T09:00:00+00:00'),
		(2, 106, 'm-6', '2026-03-10', '2026-03-12', 'manual', 'active', NULL, '2026-03-02T09:00:00+00:00', '2026-03-02T09:00:00+00:00'),
		(3, 106, 'd-6', '2026-03-10', '2026-03-12', 'demo', 'active', '2026-03-03T10:00:00+00:00', '2026-03-02T09:00:00+00:00', '2026-03-02T09:00:00+00:00'),
		(4, 107, 'm-7', '2026-03-10', '2026-03-12', 'manual', 'active', '2026-03-05T10:00:00+00:00', '2026-03-02T09:00:00+00:00', '2026-03-02T09:00:00+00:00'),
		(5, 108, 'i-8', '2026-03-10', '2026-03-12', 'ical', 'active', '2026-03-05T10:00:00+00:00', '2026-03-02T09:00:00+00:00', '2026-03-02T09:00:00+00:00'),
		(6, 109, 'm-9', '2026-03-10', '2026-03-12', 'manual', 'active', '2026-03-05T10:00:00+00:00', '2026-03-02T09:00:00+00:00', '2026-03-02T09:00:00+00:00')`)

	// Host 9 already received Tip 3a (lifecycle_no_guest), so Tip 3b must be blocked
	exec(`INSERT INTO lifecycle_mail_sent (user_account_id, kind, sent_at) VALUES (9, 'lifecycle_no_guest', '2026-03-09T09:00:00+00:00')`)

	// Before 09:00 Prague -> does nothing
	early, err := RunDaily(ctx, pool, cfg, time.Date(2026, 3, 10, 7, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("early run: %v", err)
	}
	if len(early) != 0 {
		t.Fatalf("early run summary = %v, want empty", early)
	}

	// Main run at 09:30 Prague
	summary, err := RunDaily(ctx, pool, cfg, now)
	if err != nil {
		t.Fatalf("main run: %v", err)
	}
	wantSummary := map[string]int{
		"lifecycle_no_property": 1,
		"lifecycle_no_calendar": 1,
		"lifecycle_no_guest":    1,
		"lifecycle_no_ubyport":  1,
	}
	if !reflect.DeepEqual(summary, wantSummary) {
		t.Errorf("summary = %v, want %v", summary, wantSummary)
	}

	outbox := readOutbox(t, pool)
	if len(outbox) != 4 {
		t.Fatalf("outbox rows = %d, want 4", len(outbox))
	}
	wantByOwner := map[int64]struct {
		kind string
		lang string
		url  string
	}{
		1: {"lifecycle_no_property", "cs", "/welcome"},
		4: {"lifecycle_no_calendar", "en", "/apartments/104/setup/calendar"},
		6: {"lifecycle_no_guest", "vi", "/apartments/106/setup/guest_link"},
		7: {"lifecycle_no_ubyport", "cs", "/apartments/107/setup/police"},
	}
	for _, row := range outbox {
		if row.OwnerUserID == nil {
			t.Errorf("outbox row missing owner_user_id (kind=%s)", row.Kind)
			continue
		}
		owner := *row.OwnerUserID
		w, ok := wantByOwner[owner]
		if !ok {
			t.Errorf("unexpected outbox row for owner %d (kind=%s)", owner, row.Kind)
			continue
		}
		if row.Kind != w.kind {
			t.Errorf("owner %d: kind = %q, want %q", owner, row.Kind, w.kind)
		}
		if !strings.Contains(row.Payload, w.url) {
			t.Errorf("owner %d: payload missing deep link %q", owner, w.url)
		}
		if !strings.Contains(row.Payload, `<html lang=\"`+w.lang+`\">`) {
			t.Errorf("owner %d: payload missing html lang %q", owner, w.lang)
		}
		if len(tokensIn(row.Payload)) < 2 {
			t.Errorf("owner %d: missing unsubscribe token in payload", owner)
		}
	}

	// Second run same day -> does nothing
	second, err := RunDaily(ctx, pool, cfg, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(second) != 0 {
		t.Errorf("second run summary = %v, want empty", second)
	}
}

// tokensIn returns every unsubscribe token in s, in order.
func tokensIn(s string) []string {
	const marker = "/mail/unsubscribe/"
	var found []string
	for {
		i := strings.Index(s, marker)
		if i < 0 {
			return found
		}
		s = s[i+len(marker):]
		j := strings.IndexAny(s, "?\"")
		if j < 0 {
			return append(found, s)
		}
		found = append(found, s[:j])
		s = s[j:]
	}
}

func TestBuildLifecycleGolden(t *testing.T) {
	_, getenv := loadExpected(t)
	cfg := ConfigFromEnv(getenv)
	for _, kind := range []string{"lifecycle_no_property", "lifecycle_no_calendar", "lifecycle_no_guest", "lifecycle_no_ubyport"} {
		got, err := cfg.BuildLifecycle(kind, "https://www.example.test/mail/unsubscribe/tok?lang=en", "en")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got.Subject == "" || got.Text == "" || got.HTML == "" {
			t.Errorf("%s: empty subject, text or html", kind)
		}
		if strings.Contains(got.Text, "%(") || strings.Contains(got.HTML, "%(") {
			t.Errorf("%s: raw placeholder left in output", kind)
		}
		if strings.Contains(got.Subject, "—") || strings.Contains(got.Text, "—") || strings.Contains(got.HTML, "—") {
			t.Errorf("%s: em dash found in output", kind)
		}
		if !strings.Contains(got.Text, "https://www.example.test/mail/unsubscribe/tok?lang=en") {
			t.Errorf("%s: missing unsubscribe url", kind)
		}
	}
	if _, err := cfg.BuildLifecycle("lifecycle_nope", "u", "en"); err == nil {
		t.Error("unknown kind must fail")
	}
	if _, err := cfg.BuildLifecycle("lifecycle_no_guest", "u", "cs"); err != ErrLanguage {
		t.Errorf("cs: %v", err)
	}
}

// decodeToken verifies the signature and returns the JSON the token carries.
func decodeToken(secret, token string) (string, bool) {
	cut := strings.LastIndex(token, ".")
	if cut < 0 {
		return "", false
	}
	value := token[:cut]
	if sig, _ := signValue(secret, value); sig != token[cut+1:] {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, "."))
	if err != nil {
		return "", false
	}
	if strings.HasPrefix(value, ".") {
		r, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return "", false
		}
		if raw, err = io.ReadAll(r); err != nil {
			return "", false
		}
	}
	return string(raw), true
}

func TestTokensGolden(t *testing.T) {
	e, getenv := loadExpected(t)
	cfg := ConfigFromEnv(getenv)
	if cfg.SecretKey == "" {
		t.Fatal("no secret in the golden env")
	}
	for _, tk := range e.Tokens {
		if h := EmailHash(cfg.SecretKey, tk.Address); h != tk.Hash {
			t.Errorf("hash of %q: %q want %q", tk.Address, h, tk.Hash)
		}
		got, err := UnsubscribeToken(cfg.SecretKey, tk.UserID, tk.Address)
		if err != nil {
			t.Fatal(err)
		}
		// Python zlib and Go deflate may write different bytes for one JSON;
		// both must verify and carry the same JSON.
		a, okA := decodeToken(cfg.SecretKey, got)
		b, okB := decodeToken(cfg.SecretKey, tk.Token)
		if !okA || !okB || a != b {
			t.Errorf("token for %d: %q vs %q", tk.UserID, a, b)
		}
	}
	url, _ := cfg.UnsubscribeURL(1, "a@example.test", "en")
	if !strings.HasPrefix(url, "https://www.example.test/mail/unsubscribe/") || !strings.HasSuffix(url, "?lang=en") {
		t.Errorf("url %q", url)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDisabledSwitchesWriteNothing(t *testing.T) {
	_, getenv := loadExpected(t)
	pool := testPool(t)
	loadFixture(t, pool)
	now := time.Date(2026, 3, 10, 8, 30, 0, 0, time.UTC)
	base := ConfigFromEnv(getenv)
	for _, tc := range []struct {
		name   string
		mod    func(c *Config)
		marker int
	}{
		{"switch off", func(c *Config) { c.LifecycleMail = false }, 0},
		{"backend off", func(c *Config) { c.MailBackend = "disabled" }, 0},
		// As in Python: run_daily writes the day marker, then run() refuses.
		{"no operator ico", func(c *Config) { c.OperatorICO = "" }, 1},
	} {
		cfg := base
		tc.mod(&cfg)
		summary, err := RunDaily(context.Background(), pool, cfg, now)
		if err != nil || len(summary) != 0 {
			t.Fatalf("%s: %v %v", tc.name, summary, err)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM email_outbox`); n != 1 {
			t.Fatalf("%s: %d outbox rows", tc.name, n)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM lifecycle_mail_sent`); n != 1 {
			t.Fatalf("%s: %d sent markers", tc.name, n)
		}
		if n := countRows(t, pool, `SELECT count(*) FROM settings WHERE key = $1`, LastRunKey); n != tc.marker {
			t.Fatalf("%s: %d day markers, want %d", tc.name, n, tc.marker)
		}
	}
}

func TestMissingSecretDoesNotUseUpTheDay(t *testing.T) {
	_, getenv := loadExpected(t)
	pool := testPool(t)
	loadFixture(t, pool)
	now := time.Date(2026, 3, 10, 8, 30, 0, 0, time.UTC)
	cfg := ConfigFromEnv(getenv)
	cfg.SecretKey = ""
	summary, err := RunDaily(context.Background(), pool, cfg, now)
	if err == nil || len(summary) != 0 {
		t.Fatalf("want an error, got %v %v", summary, err)
	}
	if strings.Contains(err.Error(), "@") {
		t.Fatal("error carries an address")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM settings WHERE key = $1`, LastRunKey); n != 0 {
		t.Fatalf("%d day markers", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM email_outbox`); n != 1 {
		t.Fatalf("%d outbox rows", n)
	}
}

func TestConfigFromEnv(t *testing.T) {
	empty := func(string) string { return "" }
	c := ConfigFromEnv(empty)
	if c.LifecycleMail || c.MailBackend != "disabled" || c.PublicBaseURL != "http://127.0.0.1:8080" ||
		c.OperatorEmail != "support@ubyhost.com" || c.appBaseURL() != "http://127.0.0.1:8080" {
		t.Fatalf("defaults: %+v", c)
	}
	env := map[string]string{
		"UBYHOST_LIFECYCLE_MAIL":   "YES",
		"UBYHOST_MAIL_BACKEND":     " SES ",
		"UBYHOST_PUBLIC_BASE_URL":  "https://www.example.test//",
		"UBYHOST_APP_BASE_URL":     " https://app.example.test/ ",
		"UBYHOST_OPERATOR_NAME":    " Name ",
		"UBYHOST_OPERATOR_EMAIL":   " ops@example.test ",
		"UBYHOST_SECRET_KEY":       "0123456789abcdef0123456789abcdef",
		"UBYHOST_OPERATOR_ICO":     "1",
		"UBYHOST_OPERATOR_ADDRESS": "A",
	}
	c = ConfigFromEnv(func(k string) string { return env[k] })
	if !c.LifecycleMail || c.MailBackend != "ses" || !c.mailEnabled() || c.PublicBaseURL != "https://www.example.test" ||
		c.appBaseURL() != "https://app.example.test" || c.OperatorName != "Name" ||
		c.OperatorEmail != "ops@example.test" || !c.senderIdentified() ||
		c.SecretKey != "0123456789abcdef0123456789abcdef" {
		t.Fatalf("set: %+v", c)
	}
	for _, v := range []string{"0", "on", " 1"} {
		if lifecycleSwitch(v) {
			t.Errorf("switch %q must be off", v)
		}
	}
}
