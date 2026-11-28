package guidemail

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestGuideLivePhase3PublishAndDoneCard(t *testing.T) {
	url := os.Getenv("UBYHOST_DATABASE_URL")
	if url == "" {
		t.Skip("UBYHOST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'apartment'`).Scan(&n); err != nil || n == 0 {
		t.Skip("postgresql schema not applied")
	}

	aptID := int64(88000000 + time.Now().UnixNano()%1000000)
	stamp := "2026-01-01T00:00:00Z"
	_, err = pool.Exec(ctx, `INSERT INTO user_account (id, username, password_hash, role, active, created_at)
		VALUES ($1, $2, 'x', 'host', 1, $3) ON CONFLICT DO NOTHING`, aptID, fmt.Sprintf("guidemail%d@example.test", aptID), stamp)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO apartment (id, owner_user_id, internal_name, active, guide_published, created_at)
		VALUES ($1, $1, 'guidemail-test', 1, FALSE, $2)`, aptID, stamp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM guide_item WHERE apartment_id = $1`, aptID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM apartment WHERE id = $1`, aptID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM user_account WHERE id = $1`, aptID)
	})

	live, err := guideLive(ctx, pool, aptID)
	if err != nil || live {
		t.Fatalf("unpublished: live=%v err=%v", live, err)
	}
	_, err = pool.Exec(ctx, `UPDATE apartment SET guide_published = TRUE WHERE id = $1`, aptID)
	if err != nil {
		t.Fatal(err)
	}
	live, err = guideLive(ctx, pool, aptID)
	if err != nil || live {
		t.Fatalf("published without done card: live=%v err=%v", live, err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO guide_item (apartment_id, topic, kind, state, created_at, updated_at)
		VALUES ($1, 'wifi', 'wifi', 'done', $2, $2)`, aptID, stamp)
	if err != nil {
		t.Fatal(err)
	}
	live, err = guideLive(ctx, pool, aptID)
	if err != nil || !live {
		t.Fatalf("published with done card: live=%v err=%v", live, err)
	}
}
