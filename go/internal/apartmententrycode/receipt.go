package apartmententrycode

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ReceiptRow is one entry code for the completion receipt (encrypted, not yet decrypted).
type ReceiptRow struct {
	Position    int
	CodeType    string
	CustomLabel string
	Enc         string
}

// LoadReceiptRows returns non-expired rows in guest arrival order (skips the door slot).
func LoadReceiptRows(ctx context.Context, pool *pgxpool.Pool, aptID int64, today time.Time) ([]ReceiptRow, bool, error) {
	var lockID string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(lock_id, '') FROM apartment WHERE id = $1`, aptID).Scan(&lockID); err != nil {
		return nil, false, err
	}
	hasLock := strings.TrimSpace(lockID) != ""
	rows, err := pool.Query(ctx, `SELECT position, code_type, COALESCE(custom_label, ''), code_enc, COALESCE(valid_until::text, '')
FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, aptID)
	if err != nil {
		return nil, hasLock, err
	}
	defer rows.Close()
	type row struct {
		Position    int
		CodeType    string
		CustomLabel string
		Enc         string
	}
	var loaded []row
	var orderRows []Row
	for rows.Next() {
		var r row
		var until string
		if err := rows.Scan(&r.Position, &r.CodeType, &r.CustomLabel, &r.Enc, &until); err != nil {
			return nil, hasLock, err
		}
		if !ValidUntilOK(until, today) || strings.TrimSpace(r.Enc) == "" {
			continue
		}
		loaded = append(loaded, r)
		orderRows = append(orderRows, Row{Position: r.Position, CodeType: r.CodeType})
	}
	if err := rows.Err(); err != nil {
		return nil, hasLock, err
	}
	byPos := make(map[int]row, len(loaded))
	for _, r := range loaded {
		byPos[r.Position] = r
	}
	var out []ReceiptRow
	for _, slot := range EntryCodeGuestOrder(orderRows, hasLock) {
		if slot.Door {
			continue
		}
		r := byPos[slot.Row.Position]
		out = append(out, ReceiptRow{
			Position:    r.Position,
			CodeType:    r.CodeType,
			CustomLabel: r.CustomLabel,
			Enc:         r.Enc,
		})
	}
	return out, hasLock, nil
}
