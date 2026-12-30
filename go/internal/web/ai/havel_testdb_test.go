package ai

// havel_testdb_test.go: a throwaway PostgreSQL database for the Havel and Leon
// tests (skipped when UBYHOST_TEST_DATABASE_URL is not set).

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pgtestdb"
)

// havelTestPool returns a throwaway migrated PostgreSQL database from pgtestdb.
func havelTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return pgtestdb.Open(t)
}

// havelMapEnv is a fixed environment.
func havelMapEnv(m map[string]string) HavelEnv {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// havelExec runs setup statements.
func havelExec(t *testing.T, pool *pgxpool.Pool, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}
