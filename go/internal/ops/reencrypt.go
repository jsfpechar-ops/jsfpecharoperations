package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/passportphotos"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

// ReencryptConfig drives reencrypt-data-key (K-PG04).
type ReencryptConfig struct {
	DryRun         bool
	Check          bool
	Apply          bool
	BackupVerified bool
}

// mode resolves the single active mode; dry-run is the default.
func (c ReencryptConfig) mode() (string, error) {
	mode := "dry-run"
	n := 0
	for _, m := range []struct {
		on   bool
		name string
	}{{c.DryRun, "dry-run"}, {c.Check, "check"}, {c.Apply, "apply"}} {
		if m.on {
			n++
			mode = m.name
		}
	}
	if n > 1 {
		return "", errors.New("use exactly one of --dry-run, --check, --apply")
	}
	return mode, nil
}

// encColumn is one encrypted column of the K-PG04 inventory.
type encColumn struct {
	table  string
	pk     string
	column string
	bytea  bool
}

// reencryptColumns is the complete PostgreSQL *_enc inventory (migrations 00001-00054).
var reencryptColumns = []encColumn{
	{table: "apartment", pk: "id", column: "uby_ws_password_enc"},
	{table: "apartment", pk: "id", column: "entry_code_enc"},
	{table: "apartment_entry_code", pk: "id", column: "code_enc"},
	{table: "cleaning_code", pk: "id", column: "pin_enc"},
	{table: "cleaning_event", pk: "id", column: "notes_enc"},
	{table: "cleaner_turnover_state", pk: "cleaning_event_id", column: "issue_note_enc"},
	{table: "door_code", pk: "id", column: "pin_enc"},
	{table: "guest", pk: "id", column: "doc_number_enc"},
	{table: "guest", pk: "id", column: "visa_number_enc"},
	{table: "guest", pk: "id", column: "signature_png_enc"},
	{table: "guest", pk: "id", column: "fee_host_reason_enc"},
	{table: "guest", pk: "id", column: "birth_date_enc"},
	{table: "guest", pk: "id", column: "res_street_enc"},
	{table: "guest", pk: "id", column: "res_city_enc"},
	{table: "guest_form_draft", pk: "id", column: "fields_enc"},
	{table: "legal_entity", pk: "id", column: "signature_png_enc"},
	{table: "lock_account", pk: "id", column: "password_enc"},
	{table: "lock_account", pk: "id", column: "access_token_enc"},
	{table: "lock_account", pk: "id", column: "refresh_token_enc"},
	{table: "push_subscription", pk: "id", column: "endpoint_enc"},
	{table: "push_subscription", pk: "id", column: "p256dh_enc"},
	{table: "push_subscription", pk: "id", column: "auth_enc"},
	{table: "stay_fee_adjustment", pk: "id", column: "reason_enc"},
	{table: "stay_fee_filing", pk: "id", column: "payload_enc"},
	{table: "submission", pk: "id", column: "request_xml_enc"},
	{table: "user_account", pk: "id", column: "totp_secret_enc"},
	{table: "stay_fee_filing", pk: "id", column: "pdf_enc", bytea: true},
	{table: "stay_fee_filing", pk: "id", column: "csv_enc", bytea: true},
	{table: "guest_inbox", pk: "id", column: "payload_enc", bytea: true},
}

// columnsByTable groups the inventory by table, keeping inventory order, so
// apply mode can rotate one table per transaction.
func columnsByTable() [][]encColumn {
	var groups [][]encColumn
	index := map[string]int{}
	for _, c := range reencryptColumns {
		if i, ok := index[c.table]; ok {
			groups[i] = append(groups[i], c)
		} else {
			index[c.table] = len(groups)
			groups = append(groups, []encColumn{c})
		}
	}
	return groups
}

// reencryptCounts holds per-category counts only; values are never stored.
type reencryptCounts struct {
	scanned int
	stale   int
	rotated int
}

// pgxRunner is the query/exec surface shared by pgxpool.Pool and pgx.Tx.
type pgxRunner interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// RunReencryptDataKey rotates every encrypted value to the primary data key:
// all *_enc columns, settings webhook secrets, queued email_outbox payload
// secrets, and passport photo *.enc files. It prints counts only: never keys,
// ciphertext, plaintext, or file names. mf is required in every mode.
func RunReencryptDataKey(ctx context.Context, pool *pgxpool.Pool, mf *secure.MultiFernet, cfg ReencryptConfig, getenv func(string) string, w io.Writer) (int, error) {
	mode, err := cfg.mode()
	if err != nil {
		return 2, err
	}
	if mode == "apply" && !cfg.BackupVerified {
		return 2, errors.New("refusing to rotate ciphertext without --backup-verified: confirm a fresh encrypted pg_dump backup exists first")
	}
	if mf == nil {
		return 1, errors.New("reencrypt-data-key needs UBYHOST_DATA_KEYS")
	}
	if mode != "check" {
		if err := RequireSecret(getenv); err != nil {
			return 1, err
		}
	}
	now := Now()
	apply := mode == "apply"
	var dbCounts, settingsCounts, outboxCounts, photoCounts reencryptCounts

	groups := columnsByTable()
	if apply {
		for _, g := range groups {
			if err := runInTx(ctx, pool, func(tx pgx.Tx) error {
				return processEncColumns(ctx, tx, mf, g, now, true, &dbCounts)
			}); err != nil {
				return 1, err
			}
		}
		if err := runInTx(ctx, pool, func(tx pgx.Tx) error {
			return processWebhookSettings(ctx, tx, mf, now, true, &settingsCounts)
		}); err != nil {
			return 1, err
		}
		if err := runInTx(ctx, pool, func(tx pgx.Tx) error {
			return processOutboxPayloads(ctx, tx, mf, now, true, &outboxCounts)
		}); err != nil {
			return 1, err
		}
	} else {
		for _, g := range groups {
			if err := processEncColumns(ctx, pool, mf, g, now, false, &dbCounts); err != nil {
				return 1, err
			}
		}
		if err := processWebhookSettings(ctx, pool, mf, now, false, &settingsCounts); err != nil {
			return 1, err
		}
		if err := processOutboxPayloads(ctx, pool, mf, now, false, &outboxCounts); err != nil {
			return 1, err
		}
	}
	if err := processPhotoFiles(passportphotos.PhotosDir(DataDir(getenv)), mf, now, apply, &photoCounts); err != nil {
		return 1, err
	}

	printReencryptCounts(w, mode, dbCounts, settingsCounts, outboxCounts, photoCounts)
	if mode == "check" {
		stale := dbCounts.stale + settingsCounts.stale + outboxCounts.stale + photoCounts.stale
		if stale > 0 {
			fmt.Fprintf(w, "%d stale ciphertext value(s) remain\n", stale)
			return 1, nil
		}
		fmt.Fprintln(w, "all ciphertext is current")
	}
	return 0, nil
}

// runInTx runs fn in one transaction: any error rolls back, so a table is
// never left partially rotated.
func runInTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func printReencryptCounts(w io.Writer, mode string, db, settings, outbox, photos reencryptCounts) {
	if mode == "dry-run" {
		fmt.Fprintln(w, "Dry run: nothing was written.")
	}
	verb := "stale"
	if mode == "dry-run" {
		verb = "would be rotated"
	} else if mode == "apply" {
		verb = "rotated"
	}
	for _, c := range []struct {
		name string
		n    reencryptCounts
	}{
		{"database columns", db},
		{"settings webhook secrets", settings},
		{"queued email_outbox secrets", outbox},
		{"passport photo files", photos},
	} {
		n := c.n.stale
		if mode == "apply" {
			n = c.n.rotated
		}
		fmt.Fprintf(w, "%s: %d scanned, %d %s\n", c.name, c.n.scanned, n, verb)
	}
}

// encValueRow is one encrypted value plus its primary key.
type encValueRow struct {
	id  int64
	tok string
	raw []byte
}

// loadEncRows reads every non-null, non-empty value of one column. Rows are
// fully collected and closed before any write on the same connection.
func loadEncRows(ctx context.Context, q pgxRunner, col encColumn) ([]encValueRow, error) {
	var sql string
	if col.bytea {
		sql = fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IS NOT NULL AND octet_length(%s) > 0",
			col.pk, col.column, col.table, col.column, col.column)
	} else {
		sql = fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IS NOT NULL AND %s <> ''",
			col.pk, col.column, col.table, col.column, col.column)
	}
	rows, err := q.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []encValueRow
	for rows.Next() {
		var r encValueRow
		if col.bytea {
			if err := rows.Scan(&r.id, &r.raw); err != nil {
				return nil, err
			}
			r.tok = string(r.raw)
		} else if err := rows.Scan(&r.id, &r.tok); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// processEncColumns scans one table's columns and, in apply mode, rotates
// every stale value inside the caller's transaction.
func processEncColumns(ctx context.Context, q pgxRunner, mf *secure.MultiFernet, cols []encColumn, now time.Time, apply bool, counts *reencryptCounts) error {
	for _, col := range cols {
		list, err := loadEncRows(ctx, q, col)
		if err != nil {
			return fmt.Errorf("scan %s.%s: %w", col.table, col.column, err)
		}
		for _, r := range list {
			counts.scanned++
			if mf.TokenIsCurrent(r.tok, now) {
				continue
			}
			counts.stale++
			if !apply {
				continue
			}
			if col.bytea {
				rot, err := mf.RotateBlob(r.raw, now)
				if err != nil {
					return fmt.Errorf("rotate %s.%s: %w", col.table, col.column, err)
				}
				if _, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", col.table, col.column, col.pk), rot, r.id); err != nil {
					return fmt.Errorf("update %s.%s: %w", col.table, col.column, err)
				}
			} else {
				rot, err := mf.RotateToken(r.tok, now)
				if err != nil {
					return fmt.Errorf("rotate %s.%s: %w", col.table, col.column, err)
				}
				if _, err := q.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", col.table, col.column, col.pk), rot, r.id); err != nil {
					return fmt.Errorf("update %s.%s: %w", col.table, col.column, err)
				}
			}
			counts.rotated++
		}
	}
	return nil
}

// webhookSettingsKeyPattern matches the settings rows holding webhook records.
const webhookSettingsKeyPattern = "webhooks_owner_%"

// processWebhookSettings rotates non-empty secret_enc fields inside the JSON
// array stored in settings rows for webhook owners.
func processWebhookSettings(ctx context.Context, q pgxRunner, mf *secure.MultiFernet, now time.Time, apply bool, counts *reencryptCounts) error {
	rows, err := q.Query(ctx, "SELECT key, value FROM settings WHERE key LIKE $1", webhookSettingsKeyPattern)
	if err != nil {
		return err
	}
	type settingRow struct {
		key   string
		value *string
	}
	var list []settingRow
	for rows.Next() {
		var r settingRow
		if err := rows.Scan(&r.key, &r.value); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range list {
		if r.value == nil || strings.TrimSpace(*r.value) == "" {
			continue
		}
		var recs []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(*r.value), &recs); err != nil {
			return errors.New("settings webhook row is not a JSON array")
		}
		changed := false
		for _, rec := range recs {
			raw, ok := rec["secret_enc"]
			if !ok {
				continue
			}
			var tok string
			if err := json.Unmarshal(raw, &tok); err != nil || tok == "" {
				continue
			}
			counts.scanned++
			if mf.TokenIsCurrent(tok, now) {
				continue
			}
			counts.stale++
			if !apply {
				continue
			}
			rot, err := mf.RotateToken(tok, now)
			if err != nil {
				return errors.New("settings webhook secret could not be decrypted with any configured key")
			}
			buf, err := json.Marshal(rot)
			if err != nil {
				return err
			}
			rec["secret_enc"] = json.RawMessage(buf)
			changed = true
			counts.rotated++
		}
		if !changed || !apply {
			continue
		}
		buf, err := json.Marshal(recs)
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, "UPDATE settings SET value = $1 WHERE key = $2", string(buf), r.key); err != nil {
			return err
		}
	}
	return nil
}

// outboxSecretKeys are the email_outbox payload keys holding encrypted values.
var outboxSecretKeys = []string{"claim_secret_enc", "door_code_enc", "entry_code_enc_1", "entry_code_enc_2", "entry_code_enc_3"}

// processOutboxPayloads rotates the encrypted keys inside queued email_outbox
// JSON payloads.
func processOutboxPayloads(ctx context.Context, q pgxRunner, mf *secure.MultiFernet, now time.Time, apply bool, counts *reencryptCounts) error {
	rows, err := q.Query(ctx, "SELECT id, payload FROM email_outbox WHERE state = $1", "queued")
	if err != nil {
		return err
	}
	type outboxRow struct {
		id      int64
		payload *string
	}
	var list []outboxRow
	for rows.Next() {
		var r outboxRow
		if err := rows.Scan(&r.id, &r.payload); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range list {
		if r.payload == nil || strings.TrimSpace(*r.payload) == "" {
			continue
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(*r.payload), &payload); err != nil {
			return errors.New("queued email_outbox payload is not a JSON object")
		}
		changed := false
		for _, k := range outboxSecretKeys {
			raw, ok := payload[k]
			if !ok {
				continue
			}
			var tok string
			if err := json.Unmarshal(raw, &tok); err != nil || tok == "" {
				continue
			}
			counts.scanned++
			if mf.TokenIsCurrent(tok, now) {
				continue
			}
			counts.stale++
			if !apply {
				continue
			}
			rot, err := mf.RotateToken(tok, now)
			if err != nil {
				return errors.New("queued email_outbox secret could not be decrypted with any configured key")
			}
			buf, err := json.Marshal(rot)
			if err != nil {
				return err
			}
			payload[k] = json.RawMessage(buf)
			changed = true
			counts.rotated++
		}
		if !changed || !apply {
			continue
		}
		buf, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := q.Exec(ctx, "UPDATE email_outbox SET payload = $1 WHERE id = $2", string(buf), r.id); err != nil {
			return err
		}
	}
	return nil
}

// processPhotoFiles rotates regular *.enc files in dir (the passport photos
// directory) with an atomic temp-file + chmod 0600 + rename in apply mode.
// File names are never printed or returned in errors.
func processPhotoFiles(dir string, mf *secure.MultiFernet, now time.Time, apply bool, counts *reencryptCounts) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".enc") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			continue
		}
		counts.scanned++
		if mf.TokenIsCurrent(string(raw), now) {
			continue
		}
		counts.stale++
		if !apply {
			continue
		}
		rot, err := mf.RotateBlob(raw, now)
		if err != nil {
			return errors.New("passport photo could not be decrypted with any configured key")
		}
		tmp := path + ".tmp"
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := f.Write(rot); err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return err
		}
		if err := f.Close(); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Chmod(tmp, 0o600); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		counts.rotated++
	}
	return nil
}
