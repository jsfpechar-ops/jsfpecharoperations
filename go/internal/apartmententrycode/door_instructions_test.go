package apartmententrycode

import (
	"context"
	"strings"
	"testing"
)

func TestSaveDoorInstructionsLengthAndTrim(t *testing.T) {
	pool := entryCodeTestPool(t)
	ctx := context.Background()
	apt := int64(880121)
	if _, err := pool.Exec(ctx, `INSERT INTO legal_entity (id, name, created_at) VALUES ($1, 'test', '2026-01-01') ON CONFLICT DO NOTHING`, apt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO apartment (id, legal_entity_id, internal_name, active, created_at) VALUES ($1, $1, 'InstrTest', 1, '2026-01-01')`, apt); err != nil {
		t.Fatal(err)
	}
	want := "Use the side entrance"
	if err := SaveDoorInstructions(ctx, pool, apt, "  "+want+"  "); err != nil {
		t.Fatalf("save: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(door_code_instructions, '') FROM apartment WHERE id = $1`, apt).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("stored instructions = %q, want %q", got, want)
	}
	if err := SaveDoorInstructions(ctx, pool, apt, "   "); err != nil {
		t.Fatalf("clear: %v", err)
	}
	var cleared *string
	if err := pool.QueryRow(ctx, `SELECT door_code_instructions FROM apartment WHERE id = $1`, apt).Scan(&cleared); err != nil {
		t.Fatal(err)
	}
	if cleared != nil {
		t.Fatalf("cleared instructions = %q, want NULL", *cleared)
	}
	long := strings.Repeat("ž", 301)
	if err := SaveDoorInstructions(ctx, pool, apt, long); err == nil || err.Error() != "instructions_too_long" {
		t.Fatalf("expected instructions_too_long, got %v", err)
	}
}
