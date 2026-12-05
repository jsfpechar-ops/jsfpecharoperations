package webhooks

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
)

const (
	settingsKeyPrefix   = "webhooks_owner_"
	maxWebhooksPerOwner = 10
	maxEventsPerHook    = 20
	secretScheme        = "whsec_"
	secretRandomBytes   = 32
	secretDisplayLen    = 14
	maxLastErrorLen     = 300
)

var (
	ErrNotFound      = errors.New("webhooks: not found")
	ErrLimitReached  = errors.New("webhooks: limit reached")
	ErrInvalidTarget = errors.New("webhooks: invalid target")
	ErrInvalidEvent  = errors.New("webhooks: invalid event filter")
	ErrInvalidOwner  = errors.New("webhooks: invalid owner")
)

// WebhookRecord is the per-owner JSON metadata for one outbound webhook.
// The signing secret is stored only encrypted in SecretEnc.
type WebhookRecord struct {
	ID              string   `json:"id"`
	URL             string   `json:"url"`
	SecretEnc       string   `json:"secret_enc"`
	SecretPrefix    string   `json:"secret_prefix"`
	Events          []string `json:"events"`
	Enabled         bool     `json:"enabled"`
	CreatedAt       string   `json:"created_at"`
	LastStatus      int      `json:"last_status"`
	LastError       string   `json:"last_error"`
	LastDeliveredAt string   `json:"last_delivered_at"`
}

// MatchesEvent reports whether the webhook subscribes to evType. An empty filter means all events.
func (r WebhookRecord) MatchesEvent(evType string) bool {
	if len(r.Events) == 0 {
		return true
	}
	for _, e := range r.Events {
		if e == "*" || e == evType {
			return true
		}
	}
	return false
}

// Store abstracts webhook persistence so delivery and handlers can be unit-tested without Postgres.
type Store interface {
	List(ctx context.Context, ownerID int64) ([]WebhookRecord, error)
	Add(ctx context.Context, ownerID int64, rawURL string, events []string, now time.Time) (rawSecret string, rec WebhookRecord, err error)
	Delete(ctx context.Context, ownerID int64, id string, now time.Time) error
	RecordDelivery(ctx context.Context, ownerID int64, id string, status int, errMsg string, now time.Time) error
	DecryptSecret(rec WebhookRecord, now time.Time) (string, error)
}

// PGStore persists webhook records as a JSON array in the settings table (zero schema migration).
type PGStore struct {
	Pool   *pgxpool.Pool
	Getenv func(string) string
}

var _ Store = PGStore{}

func (s PGStore) getenv() func(string) string {
	if s.Getenv != nil {
		return s.Getenv
	}
	return os.Getenv
}

func settingsKey(ownerID int64) string {
	return settingsKeyPrefix + strconv.FormatInt(ownerID, 10)
}

func utcStamp(now time.Time) string {
	return now.UTC().Format("2006-01-02T15:04:05+00:00")
}

func newRawSecret() (string, error) {
	buf := make([]byte, secretRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return secretScheme + base64.RawURLEncoding.EncodeToString(buf), nil
}

func newWebhookID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "wh_" + hex.EncodeToString(buf), nil
}

func validEvent(e string) bool {
	if e == "*" {
		return true
	}
	if len(e) > 64 {
		return false
	}
	for _, c := range e {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_') {
			return false
		}
	}
	return true
}

func normalizeEvents(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, e := range in {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || seen[e] {
			continue
		}
		if !validEvent(e) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidEvent, e)
		}
		seen[e] = true
		out = append(out, e)
	}
	if len(out) > maxEventsPerHook {
		return nil, ErrInvalidEvent
	}
	return out, nil
}

func (s PGStore) List(ctx context.Context, ownerID int64) ([]WebhookRecord, error) {
	if s.Pool == nil || ownerID <= 0 {
		return nil, ErrInvalidOwner
	}
	var raw string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, settingsKey(ownerID)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return []WebhookRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []WebhookRecord
	if err := json.Unmarshal([]byte(raw), &recs); err != nil {
		return nil, err
	}
	return recs, nil
}

func (s PGStore) loadTx(ctx context.Context, tx pgx.Tx, ownerID int64) ([]WebhookRecord, error) {
	var raw string
	err := tx.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1 FOR UPDATE`, settingsKey(ownerID)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []WebhookRecord
	if err := json.Unmarshal([]byte(raw), &recs); err != nil {
		return nil, err
	}
	return recs, nil
}

func (s PGStore) saveTx(ctx context.Context, tx pgx.Tx, ownerID int64, recs []WebhookRecord) error {
	payload, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		settingsKey(ownerID), string(payload),
	)
	return err
}

func (s PGStore) auditTx(ctx context.Context, tx pgx.Tx, ownerID int64, now time.Time, action, detail string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, 'host', $2, $3, $4, $4, NULL)`,
		utcStamp(now), action, detail, ownerID,
	)
	return err
}

func (s PGStore) Add(ctx context.Context, ownerID int64, rawURL string, events []string, now time.Time) (string, WebhookRecord, error) {
	if s.Pool == nil || ownerID <= 0 {
		return "", WebhookRecord{}, ErrInvalidOwner
	}
	rawURL = strings.TrimSpace(rawURL)
	if err := ValidateTargetURL(rawURL); err != nil {
		return "", WebhookRecord{}, fmt.Errorf("%w: %v", ErrInvalidTarget, err)
	}
	evs, err := normalizeEvents(events)
	if err != nil {
		return "", WebhookRecord{}, err
	}
	raw, err := newRawSecret()
	if err != nil {
		return "", WebhookRecord{}, err
	}
	mf, err := secure.LoadDataKeys(s.getenv())
	if err != nil {
		return "", WebhookRecord{}, fmt.Errorf("webhooks: secret storage not configured: %w", err)
	}
	enc, err := mf.EncryptField(raw)
	if err != nil {
		return "", WebhookRecord{}, err
	}
	id, err := newWebhookID()
	if err != nil {
		return "", WebhookRecord{}, err
	}
	rec := WebhookRecord{
		ID:           id,
		URL:          rawURL,
		SecretEnc:    enc,
		SecretPrefix: raw[:secretDisplayLen],
		Events:       evs,
		Enabled:      true,
		CreatedAt:    utcStamp(now),
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", WebhookRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	recs, err := s.loadTx(ctx, tx, ownerID)
	if err != nil {
		return "", WebhookRecord{}, err
	}
	if len(recs) >= maxWebhooksPerOwner {
		return "", WebhookRecord{}, ErrLimitReached
	}
	recs = append(recs, rec)
	if err := s.saveTx(ctx, tx, ownerID, recs); err != nil {
		return "", WebhookRecord{}, err
	}
	if err := s.auditTx(ctx, tx, ownerID, now, "webhook_created", "id="+id); err != nil {
		return "", WebhookRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", WebhookRecord{}, err
	}
	return raw, rec, nil
}

func (s PGStore) Delete(ctx context.Context, ownerID int64, id string, now time.Time) error {
	if s.Pool == nil || ownerID <= 0 {
		return ErrInvalidOwner
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	recs, err := s.loadTx(ctx, tx, ownerID)
	if err != nil {
		return err
	}
	kept := make([]WebhookRecord, 0, len(recs))
	found := false
	for _, r := range recs {
		if r.ID == id {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return ErrNotFound
	}
	if err := s.saveTx(ctx, tx, ownerID, kept); err != nil {
		return err
	}
	if err := s.auditTx(ctx, tx, ownerID, now, "webhook_deleted", "id="+id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s PGStore) RecordDelivery(ctx context.Context, ownerID int64, id string, status int, errMsg string, now time.Time) error {
	if s.Pool == nil || ownerID <= 0 {
		return ErrInvalidOwner
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	recs, err := s.loadTx(ctx, tx, ownerID)
	if err != nil {
		return err
	}
	found := false
	for i := range recs {
		if recs[i].ID != id {
			continue
		}
		if len(errMsg) > maxLastErrorLen {
			errMsg = errMsg[:maxLastErrorLen]
		}
		recs[i].LastStatus = status
		recs[i].LastError = errMsg
		recs[i].LastDeliveredAt = utcStamp(now)
		found = true
		break
	}
	if !found {
		return ErrNotFound
	}
	if err := s.saveTx(ctx, tx, ownerID, recs); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s PGStore) DecryptSecret(rec WebhookRecord, now time.Time) (string, error) {
	mf, err := secure.LoadDataKeys(s.getenv())
	if err != nil {
		return "", fmt.Errorf("webhooks: secret storage not configured: %w", err)
	}
	return mf.DecryptField(rec.SecretEnc, now)
}

// DeliverForOwner sends ev to every enabled webhook of ownerID whose filter matches ev.EventType
// and records each attempt. It returns a joined error if any target failed.
func DeliverForOwner(ctx context.Context, store Store, client *http.Client, ownerID int64, ev EventPayload, now time.Time) error {
	recs, err := store.List(ctx, ownerID)
	if err != nil {
		return err
	}
	var errs []error
	for _, rec := range recs {
		if !rec.Enabled || !rec.MatchesEvent(ev.EventType) {
			continue
		}
		secret, err := store.DecryptSecret(rec, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("webhook %s: decrypt secret: %w", rec.ID, err))
			continue
		}
		status, deliverErr := Deliver(ctx, client, rec.URL, secret, ev, now)
		msg := ""
		if deliverErr != nil {
			msg = deliverErr.Error()
			errs = append(errs, fmt.Errorf("webhook %s: %w", rec.ID, deliverErr))
		}
		if recErr := store.RecordDelivery(ctx, ownerID, rec.ID, status, msg, now); recErr != nil {
			errs = append(errs, fmt.Errorf("webhook %s: record delivery: %w", rec.ID, recErr))
		}
	}
	return errors.Join(errs...)
}
