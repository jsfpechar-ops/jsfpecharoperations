package schema

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestLoadExpected(t *testing.T) {
	e, err := LoadExpected()
	if err != nil {
		t.Fatal(err)
	}
	if e.ExpectedVersion < 45 || len(e.Tables["schema_migrations"]) != 3 || len(e.Triggers) != 6 || len(e.Indexes) == 0 ||
		len(e.Functions) != 7 || len(e.TriggerDefs) != 6 {
		t.Fatalf("unexpected snapshot: version %d, %d tables, %d indexes, %d triggers",
			e.ExpectedVersion, len(e.Tables), len(e.Indexes), len(e.Triggers))
	}
}

func fakeExpected() Expected {
	return Expected{
		ExpectedVersion: 3,
		Tables: map[string][]Column{
			"a": {{Name: "id", Type: "bigint", NotNull: true}, {Name: "note", Type: "text"}},
			"b": {{Name: "id", Type: "bigint", NotNull: true}},
		},
		Indexes:     []string{"a_note"},
		Triggers:    []string{"t1"},
		Functions:   map[string]string{"f": "BEGIN RETURN NEW; END"},
		TriggerDefs: map[string]string{"t1": "CREATE TRIGGER t1 BEFORE DELETE ON public.a FOR EACH ROW EXECUTE FUNCTION f()"},
	}
}

func fakeActual() Actual {
	return Actual{
		Version: 3,
		Tables: map[string][]Column{
			"a":     {{Name: "id", Type: "bigint", NotNull: true}, {Name: "note", Type: "text"}},
			"b":     {{Name: "id", Type: "bigint", NotNull: true}},
			"extra": {{Name: "x", Type: "text"}},
		},
		Indexes:     map[string]bool{"a_note": true, "a_pkey": true},
		Triggers:    map[string]bool{"t1": true},
		Functions:   map[string][]string{"f": {"BEGIN RETURN NEW; END"}, "other": {"x"}},
		TriggerDefs: map[string]string{"t1": "CREATE TRIGGER t1 BEFORE DELETE ON public.a FOR EACH ROW EXECUTE FUNCTION f()"},
	}
}

func TestCompareCurrent(t *testing.T) {
	s := Compare(fakeExpected(), fakeActual())
	if s.PythonDDLStale() {
		t.Fatalf("want no Python DDL drift, got %+v", s)
	}
	if !s.Current || s.ExtraTables != 1 || s.ActualTables != 3 || s.ExpectedTables != 2 {
		t.Fatalf("want current with one extra table, got %+v", s)
	}
}

func TestCompareFailures(t *testing.T) {
	cases := map[string]func(*Expected, *Actual){
		"version":         func(e *Expected, a *Actual) { a.Version = 2 },
		"missing table":   func(e *Expected, a *Actual) { delete(a.Tables, "b") },
		"missing column":  func(e *Expected, a *Actual) { a.Tables["a"] = a.Tables["a"][:1] },
		"column order":    func(e *Expected, a *Actual) { a.Tables["a"] = []Column{a.Tables["a"][1], a.Tables["a"][0]} },
		"column type":     func(e *Expected, a *Actual) { a.Tables["b"] = []Column{{Name: "id", Type: "integer", NotNull: true}} },
		"nullable":        func(e *Expected, a *Actual) { a.Tables["b"] = []Column{{Name: "id", Type: "bigint"}} },
		"not null":        func(e *Expected, a *Actual) { a.Tables["a"][1].NotNull = true },
		"unmapped type":   func(e *Expected, a *Actual) { e.Tables["b"] = []Column{{Name: "id", Type: "", NotNull: true}} },
		"missing index":   func(e *Expected, a *Actual) { delete(a.Indexes, "a_note") },
		"missing trigger": func(e *Expected, a *Actual) { delete(a.Triggers, "t1") },
		"extra trigger":   func(e *Expected, a *Actual) { a.Triggers["t2"] = true },
	}
	stale := map[string]func(*Expected, *Actual){
		"missing function":    func(e *Expected, a *Actual) { delete(a.Functions, "f") },
		"function body":       func(e *Expected, a *Actual) { a.Functions["f"] = []string{"BEGIN RETURN OLD; END"} },
		"function overload":   func(e *Expected, a *Actual) { a.Functions["f"] = append(a.Functions["f"], "BEGIN RETURN NEW; END") },
		"trigger def":         func(e *Expected, a *Actual) { a.TriggerDefs["t1"] = "CREATE TRIGGER t1 BEFORE INSERT ON public.a" },
		"missing trigger def": func(e *Expected, a *Actual) { delete(a.TriggerDefs, "t1") },
	}
	for name, mutate := range stale {
		e, a := fakeExpected(), fakeActual()
		a.Functions = map[string][]string{"f": {"BEGIN RETURN NEW; END"}}
		a.TriggerDefs = map[string]string{"t1": e.TriggerDefs["t1"]}
		mutate(&e, &a)
		if s := Compare(e, a); s.Current || !s.PythonDDLStale() {
			t.Errorf("%s: want not current and Python DDL stale, got %+v", name, s)
		}
	}
	for name, mutate := range cases {
		e, a := fakeExpected(), fakeActual()
		a.Tables["a"] = append([]Column(nil), a.Tables["a"]...)
		mutate(&e, &a)
		if s := Compare(e, a); s.Current {
			t.Errorf("%s: want not current, got %+v", name, s)
		}
	}
}

func TestCheckAuthority(t *testing.T) {
	url := "postgresql:///ubyhost?host=/var/run/postgresql"
	fp, err := Fingerprint(url)
	if err != nil {
		t.Fatal(err)
	}
	good := `{"backend":"postgresql","database":"ubyhost","format_version":1,"schema":"public","target_fingerprint":"` + fp + `"}`
	cases := []struct {
		name, marker, database, want string
	}{
		{"no marker", "", "ubyhost", ""},
		{"good", good, "ubyhost", ""},
		{"other database", good, "other", "does not match the durable authority marker"},
		{"unreadable", "{", "ubyhost", "unreadable"},
		{"bad format", strings.Replace(good, `"format_version":1`, `"format_version":2`, 1), "ubyhost", "invalid"},
		{"bad backend", strings.Replace(good, `"backend":"postgresql"`, `"backend":"sqlite"`, 1), "ubyhost", "invalid"},
		{"bad schema", strings.Replace(good, `"schema":"public"`, `"schema":"x"`, 1), "ubyhost", "does not match"},
		{"bad fingerprint", strings.Replace(good, fp, strings.Repeat("0", 64), 1), "ubyhost", "UBYHOST_DATABASE_URL does not match"},
	}
	for _, c := range cases {
		dir := t.TempDir()
		if c.marker != "" {
			if err := os.WriteFile(filepath.Join(dir, AuthorityFile), []byte(c.marker), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		err := CheckAuthority(dir, url, c.database)
		if c.want == "" && err != nil {
			t.Errorf("%s: unexpected %v", c.name, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: want %q, got %v", c.name, c.want, err)
		}
	}
}

func TestRunRefusesBeforeConnecting(t *testing.T) {
	base := Config{Action: "check", ExpectDatabase: "ubyhost", DatabaseURL: "postgresql:///ubyhost?host=/nonexistent",
		DataDir: t.TempDir(), MigrationsDir: filepath.Join("..", "..", "..", "migrations_pg")}
	cases := map[string]func(*Config){
		"unknown action": func(c *Config) { c.Action = "drop" },
		"no expect":      func(c *Config) { c.ExpectDatabase = "" },
		"no url":         func(c *Config) { c.DatabaseURL = "" },
		"no data dir":    func(c *Config) { c.DataDir = "" },
		"bad url":        func(c *Config) { c.DatabaseURL = "postgresql://db.example.com/x" },
		"no goose files": func(c *Config) { c.MigrationsDir = t.TempDir() },
	}
	for name, mutate := range cases {
		c := base
		mutate(&c)
		if err := Run(t.Context(), c, os.Stdout); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestExpectedSchemaMatchesMigrations(t *testing.T) {
	base := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	name := "ubyhost_go_schema_" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		admin.Close(ctx)
		t.Fatalf("create db: %v", err)
	}
	admin.Close(ctx)
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err != nil {
			return
		}
		defer c.Close(context.Background())
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})

	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	cfg.Database = name
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect test db: %v", err)
	}
	defer conn.Close(ctx)

	dir := filepath.Join("..", "..", "..", "migrations_pg")
	versions, err := Files(dir)
	if err != nil {
		t.Fatalf("list migrations: %v", err)
	}
	for _, v := range versions {
		path, err := fileFor(dir, v)
		if err != nil {
			t.Fatalf("fileFor %d: %v", v, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if v == 1 {
			up := string(raw)
			if i := strings.Index(up, "-- +goose Up"); i >= 0 {
				up = up[i+len("-- +goose Up"):]
			}
			if i := strings.Index(up, "-- +goose Down"); i >= 0 {
				up = up[:i]
			}
			if _, err := conn.Exec(ctx, up); err != nil {
				t.Fatalf("exec %s: %v", filepath.Base(path), err)
			}
			continue
		}
		stmts, err := UpStatements(string(raw))
		if err != nil {
			t.Fatalf("parse %s: %v", filepath.Base(path), err)
		}
		for _, s := range stmts {
			if _, err := conn.Exec(ctx, s); err != nil {
				t.Fatalf("exec %s: %v", filepath.Base(path), err)
			}
		}
	}

	expected, err := LoadExpected()
	if err != nil {
		t.Fatalf("LoadExpected: %v", err)
	}
	actual, err := ReadActual(ctx, conn)
	if err != nil {
		t.Fatalf("ReadActual: %v", err)
	}
	status := Compare(expected, actual)
	if !status.Current {
		for table, wantCols := range expected.Tables {
			gotCols := actual.Tables[table]
			if len(wantCols) != len(gotCols) {
				t.Errorf("table %s: expected %d cols, got %d", table, len(wantCols), len(gotCols))
				continue
			}
			for i, w := range wantCols {
				g := gotCols[i]
				if w != g {
					t.Errorf("table %s col %d: expected %+v, got %+v", table, i, w, g)
				}
			}
		}
		t.Fatalf("expected_schema.json does not match migrations_pg: %+v", status)
	}
}
