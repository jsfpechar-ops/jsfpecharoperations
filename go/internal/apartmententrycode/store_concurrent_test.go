package apartmententrycode

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type stubCrypto struct{}

func (stubCrypto) EncryptField(plain string) (string, error) { return "enc:" + plain, nil }
func (stubCrypto) DecryptField(enc string, at time.Time) (string, error) {
	return enc[4:], nil
}

func TestSaveConcurrentNewInsertsDistinctSlots(t *testing.T) {
	base := testDBURL(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	apt := int64(time.Now().UnixNano() % 900000)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'Test', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM apartment_entry_code WHERE apartment_id = $1`, apt)
		_, _ = pool.Exec(context.Background(), `DELETE FROM apartment WHERE id = $1`, apt)
		_, _ = pool.Exec(context.Background(), `DELETE FROM legal_entity WHERE id = $1`, apt)
	})
	crypto := stubCrypto{}
	stamp := time.Now().UTC()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			form := &SaveForm{CodeType: "gate"}
			code := fmt.Sprintf("code%d", n)
			if _, err := Save(ctx, pool, crypto, apt, form, code, stamp); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var positions []int
	rows, err := pool.Query(ctx, `SELECT position FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, apt)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			t.Fatal(err)
		}
		positions = append(positions, p)
	}
	if len(positions) != 2 || positions[0] == positions[1] {
		t.Fatalf("expected two distinct slots, got %v", positions)
	}
}

func testDBURL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("UBYHOST_TEST_DATABASE_URL")
	if u == "" {
		t.Skip("UBYHOST_TEST_DATABASE_URL is not set")
	}
	return u
}
