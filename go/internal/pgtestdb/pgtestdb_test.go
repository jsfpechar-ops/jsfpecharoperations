package pgtestdb

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func tableExists(t *testing.T, p *pgxpool.Pool, table string) bool {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), "SELECT count(*) FROM information_schema.tables WHERE table_name = $1", table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestOpenReturnsMigratedIsolatedDatabases(t *testing.T) {
	a := Open(t)
	b := Open(t)
	for _, p := range []*pgxpool.Pool{a, b} {
		if !tableExists(t, p, "user_account") {
			t.Fatal("user_account missing: template not migrated")
		}
	}
	if _, err := a.Exec(context.Background(), "CREATE TABLE isolation_probe (id int)"); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, b, "isolation_probe") {
		t.Fatal("databases are not isolated")
	}
}

func TestOpenParallelSubtests(t *testing.T) {
	for i := 0; i < 4; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			p := Open(t)
			if !tableExists(t, p, "user_account") {
				t.Fatal("user_account missing: template not migrated")
			}
		})
	}
}
