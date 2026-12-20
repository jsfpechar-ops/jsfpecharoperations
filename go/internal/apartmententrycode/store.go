package apartmententrycode

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// FieldCrypto encrypts or decrypts code_enc values.
type FieldCrypto interface {
	DecryptField(enc string, at time.Time) (string, error)
	EncryptField(plain string) (string, error)
}

// RowView is one saved code on a host page (masked only).
type RowView struct {
	Position      int
	Type, Label   string
	Masked, Until string
	ValidUntilISO string
	Instructions  string
	Expired       bool
}

// PreviewLine is one guest arrival-order row for the host preview.
type PreviewLine struct {
	Key           string
	Label, Masked string
	Door          bool
	CanMoveUp     bool
	CanMoveDown   bool
}

// HostView is entry codes and preview for a property settings surface.
type HostView struct {
	Codes            []RowView
	Preview          []PreviewLine
	PreviewEmpty     bool
	HasLock          bool
	CanAdd           bool
	ActiveCount      int
	TypeOptions      [][]string
	DoorInstructions string
}

// LoadHost reads codes, builds guest-order preview, and counts active rows.
// label resolves an i18n key to text; plain custom labels pass through as label.
func LoadHost(ctx context.Context, pool *pgxpool.Pool, crypto FieldCrypto, apt int64, at time.Time, hasLock bool, label func(key, custom string) string) (*HostView, error) {
	loc := at.Location()
	today := TodayISO(at, loc)
	var customOrder, doorInstructions string
	_ = pool.QueryRow(ctx, `SELECT COALESCE(access_code_order, ''), COALESCE(door_code_instructions, '') FROM apartment WHERE id = $1`, apt).
		Scan(&customOrder, &doorInstructions)
	rows, err := pool.Query(ctx, `SELECT position, code_type, COALESCE(custom_label, ''), code_enc, COALESCE(valid_until, ''), COALESCE(instructions, '')
FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, apt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var codes []RowView
	var orderRows []Row
	for rows.Next() {
		var c RowView
		var enc, until string
		if err := rows.Scan(&c.Position, &c.Type, &c.Label, &enc, &until, &c.Instructions); err != nil {
			return nil, err
		}
		plain, err := crypto.DecryptField(enc, at)
		if err != nil {
			return nil, err
		}
		c.Masked = Mask(plain)
		c.ValidUntilISO = until
		c.Until = DisplayDate(until, loc)
		if until != "" && until < today {
			c.Expired = true
		}
		codes = append(codes, c)
		orderRows = append(orderRows, Row{Position: c.Position, CodeType: c.Type})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byPos := make(map[int]RowView, len(codes))
	active := 0
	for _, c := range codes {
		byPos[c.Position] = c
		if IsActive(c.ValidUntilISO, today) {
			active++
		}
	}
	var preview []PreviewLine
	for _, slot := range EntryCodeGuestOrderCustom(orderRows, hasLock, customOrder) {
		if slot.Door {
			preview = append(preview, PreviewLine{Key: "door", Label: label("access_page.preview.door", ""), Door: true})
			continue
		}
		c := byPos[slot.Row.Position]
		if c.Expired {
			continue
		}
		key, custom := TypeLabelKey(c.Type, c.Label)
		preview = append(preview, PreviewLine{Key: strconv.Itoa(c.Position), Label: label(key, custom), Masked: c.Masked})
	}
	for i := range preview {
		preview[i].CanMoveUp = i > 0
		preview[i].CanMoveDown = i < len(preview)-1
	}
	typeOpts := make([][]string, 0, len(Types))
	for _, typ := range Types {
		typeOpts = append(typeOpts, []string{typ, label("access_page.type."+typ, "")})
	}
	return &HostView{
		Codes: codes, Preview: preview, PreviewEmpty: len(preview) == 0,
		HasLock: hasLock, CanAdd: len(codes) < 3, ActiveCount: active, TypeOptions: typeOpts,
		DoorInstructions: doorInstructions,
	}, nil
}

// LowestFree returns the next free position 1..3, or 0 when full.
func LowestFree(ctx context.Context, pool *pgxpool.Pool, apt int64) (int, error) {
	var used [4]bool
	rows, err := pool.Query(ctx, `SELECT position FROM apartment_entry_code WHERE apartment_id = $1`, apt)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			return 0, err
		}
		if p >= 1 && p <= 3 {
			used[p] = true
		}
		n++
	}
	if n >= 3 {
		return 0, nil
	}
	for i := 1; i <= 3; i++ {
		if !used[i] {
			return i, rows.Err()
		}
	}
	return 0, rows.Err()
}

func lowestFreeTx(ctx context.Context, tx pgx.Tx, apt int64) (int, error) {
	var used [4]bool
	rows, err := tx.Query(ctx, `SELECT position FROM apartment_entry_code WHERE apartment_id = $1`, apt)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			return 0, err
		}
		if p >= 1 && p <= 3 {
			used[p] = true
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if n >= 3 {
		return 0, nil
	}
	for i := 1; i <= 3; i++ {
		if !used[i] {
			return i, nil
		}
	}
	return 0, nil
}

// Save upserts one code row; existed is true when position was already taken.
func Save(ctx context.Context, pool *pgxpool.Pool, crypto FieldCrypto, apt int64, form *SaveForm, code string, stamp time.Time) (existed bool, err error) {
	enc, err := crypto.EncryptField(code)
	if err != nil {
		return false, err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, apt); err != nil {
		return false, err
	}

	pos := form.Position
	explicit := pos >= 1 && pos <= 3
	if !explicit {
		pos, err = lowestFreeTx(ctx, tx, apt)
		if err != nil || pos == 0 {
			return false, fmt.Errorf("limit")
		}
		form.IsNew = true
		form.Position = pos
	} else {
		var n int
		if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM apartment_entry_code WHERE apartment_id = $1 AND position = $2`, apt, pos).Scan(&n); err != nil {
			return false, err
		}
		existed = n > 0
	}
	var label *string
	if form.CodeType == "other" {
		l := strings.TrimSpace(form.CustomLabel)
		label = &l
		form.CustomLabel = l
	}
	until := form.ValidUntil
	var untilVal any
	if until == "" {
		untilVal = nil
	} else {
		untilVal = until
	}
	instr := strings.TrimSpace(form.Instructions)
	var instrVal any
	if instr == "" {
		instrVal = nil
	} else {
		instrVal = instr
	}
	const insertSQL = `INSERT INTO apartment_entry_code (apartment_id, position, code_type, custom_label, code_enc, valid_until, instructions, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`
	if form.IsNew && !existed {
		tag, err := tx.Exec(ctx, insertSQL+` ON CONFLICT (apartment_id, position) DO NOTHING`,
			apt, pos, form.CodeType, label, enc, untilVal, instrVal, stamp)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return false, fmt.Errorf("limit")
		}
	} else {
		_, err = tx.Exec(ctx, insertSQL+` ON CONFLICT (apartment_id, position) DO UPDATE SET code_type = $3, custom_label = $4, code_enc = $5, valid_until = $6, instructions = $7, updated_at = $8`,
			apt, pos, form.CodeType, label, enc, untilVal, instrVal, stamp)
		if err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return existed, nil
}

// Clear deletes one row and compacts positions.
func Clear(ctx context.Context, pool *pgxpool.Pool, apt int64, pos int) (codeType string, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	err = tx.QueryRow(ctx, `DELETE FROM apartment_entry_code WHERE apartment_id = $1 AND position = $2 RETURNING code_type`, apt, pos).Scan(&codeType)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err != nil {
		return "", err
	}
	for next := pos + 1; next <= 3; next++ {
		if _, err := tx.Exec(ctx, `UPDATE apartment_entry_code SET position = $3 WHERE apartment_id = $1 AND position = $2`, apt, next, next-1); err != nil {
			return "", err
		}
	}
	var customOrder string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(access_code_order, '') FROM apartment WHERE id = $1`, apt).Scan(&customOrder); err == nil && customOrder != "" {
		compacted := CompactOrder(customOrder, pos)
		var val any
		if compacted != "" {
			val = compacted
		}
		if _, err := tx.Exec(ctx, `UPDATE apartment SET access_code_order = $2 WHERE id = $1`, apt, val); err != nil {
			return "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return codeType, nil
}

// MoveOrder moves one slot ("1", "2", "3", or "door") up or down in apartment.access_code_order.
func MoveOrder(ctx context.Context, pool *pgxpool.Pool, apt int64, hasLock bool, slotKey, direction string) error {
	if direction != "up" && direction != "down" {
		return nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::bigint)`, apt); err != nil {
		return err
	}
	var customOrder string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(access_code_order, '') FROM apartment WHERE id = $1`, apt).Scan(&customOrder); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT position, code_type FROM apartment_entry_code WHERE apartment_id = $1 ORDER BY position`, apt)
	if err != nil {
		return err
	}
	var orderRows []Row
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Position, &r.CodeType); err != nil {
			rows.Close()
			return err
		}
		orderRows = append(orderRows, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	nextOrder := MoveSlot(orderRows, hasLock, customOrder, slotKey, direction)
	var val any
	if nextOrder != "" {
		val = nextOrder
	}
	if _, err := tx.Exec(ctx, `UPDATE apartment SET access_code_order = $2 WHERE id = $1`, apt, val); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SaveDoorInstructions saves optional host instructions for the TTLock door code (max 300 chars).
func SaveDoorInstructions(ctx context.Context, pool *pgxpool.Pool, apt int64, instructions string) error {
	instr := strings.TrimSpace(instructions)
	if len([]rune(instr)) > 300 {
		return fmt.Errorf("instructions_too_long")
	}
	var val any
	if instr != "" {
		val = instr
	}
	_, err := pool.Exec(ctx, `UPDATE apartment SET door_code_instructions = $2 WHERE id = $1`, apt, val)
	return err
}

// OpenForm mirrors the access page ?add=1 and ?edit= query handling.
func OpenForm(add, edit string, codes []RowView) *SaveForm {
	if add == "1" && len(codes) < 3 {
		return &SaveForm{Open: true, IsNew: true, Errors: map[string]string{}}
	}
	if edit == "" {
		return nil
	}
	pos, err := strconv.Atoi(edit)
	if err != nil || pos < 1 || pos > 3 {
		return nil
	}
	for _, c := range codes {
		if c.Position == pos {
			return &SaveForm{Open: true, Position: pos, CodeType: c.Type, CustomLabel: c.Label, ValidUntil: c.ValidUntilISO, Instructions: c.Instructions, Errors: map[string]string{}}
		}
	}
	return &SaveForm{Open: true, Position: pos, IsNew: true, Errors: map[string]string{}}
}

// LoadPlain decrypts one saved code for the owner-only reveal action.
func LoadPlain(ctx context.Context, pool *pgxpool.Pool, crypto FieldCrypto, apt int64, pos int, at time.Time) (string, error) {
	if pos < 1 || pos > 3 {
		return "", pgx.ErrNoRows
	}
	var enc string
	if err := pool.QueryRow(ctx, `SELECT code_enc FROM apartment_entry_code WHERE apartment_id = $1 AND position = $2`, apt, pos).Scan(&enc); err != nil {
		return "", err
	}
	return crypto.DecryptField(enc, at)
}
