// Package hostnotify issues one-tap action tokens for links sent off-app (email,
// push). The raw token only lives in the link; the database keeps its HMAC-SHA256
// digest, so a leaked table cannot be replayed.
package hostnotify

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	KindLeonSendDraft     = "leon_send_draft"
	KindUbyportRetry      = "ubyport_retry"
	KindCleanerReleasePin = "cleaner_release_pin"

	DefaultTTL = 24 * time.Hour

	maxRawTokenLen = 200
)

var (
	ErrNotFound = errors.New("hostnotify: token is unknown, expired or used")
	ErrNoSecret = errors.New("hostnotify: secret is empty")
	ErrBadKind  = errors.New("hostnotify: unknown action kind")
)

// Summary is what a recipient may see before confirming. It holds no personal data.
type Summary struct {
	ActionKind string
	TargetID   string
	TenantID   int64
	ExpiresAt  time.Time
}

// Action is a consumed token: its summary plus the payload the sender stored.
type Action struct {
	Summary
	Payload json.RawMessage
}

func IssueToken(ctx context.Context, db *pgxpool.Pool, secret string, tenantID int64, kind, targetID string, payload map[string]any, ttl time.Duration) (string, error) {
	return issueToken(ctx, db, secret, tenantID, kind, targetID, payload, ttl, time.Now().UTC())
}

func PeekToken(ctx context.Context, db *pgxpool.Pool, secret, rawToken string) (Summary, error) {
	return peekToken(ctx, db, secret, rawToken, time.Now().UTC())
}

func ConsumeToken(ctx context.Context, db *pgxpool.Pool, secret, rawToken string) (Action, error) {
	return consumeToken(ctx, db, secret, rawToken, time.Now().UTC())
}

func issueToken(ctx context.Context, db *pgxpool.Pool, secret string, tenantID int64, kind, targetID string, payload map[string]any, ttl time.Duration, now time.Time) (string, error) {
	if secret == "" {
		return "", ErrNoSecret
	}
	if !validKind(kind) {
		return "", ErrBadKind
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	body := "{}"
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "", fmt.Errorf("hostnotify: encode payload: %w", err)
		}
		body = string(encoded)
	}
	raw, err := newRawToken()
	if err != nil {
		return "", err
	}
	_, err = db.Exec(ctx, `INSERT INTO host_action_token (token_hash, tenant_id, action_kind, target_id, `+
		`payload_json, expires_at, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		tokenHash(secret, raw), tenantID, kind, targetID, body, now.Add(ttl), now)
	if err != nil {
		return "", fmt.Errorf("hostnotify: store token: %w", err)
	}
	return raw, nil
}

func peekToken(ctx context.Context, db *pgxpool.Pool, secret, rawToken string, now time.Time) (Summary, error) {
	if secret == "" {
		return Summary{}, ErrNoSecret
	}
	if rawToken == "" || utf8.RuneCountInString(rawToken) > maxRawTokenLen {
		return Summary{}, ErrNotFound
	}
	var s Summary
	err := db.QueryRow(ctx, `SELECT action_kind, target_id, tenant_id, expires_at FROM host_action_token `+
		`WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2`,
		tokenHash(secret, rawToken), now).Scan(&s.ActionKind, &s.TargetID, &s.TenantID, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Summary{}, ErrNotFound
	}
	if err != nil {
		return Summary{}, fmt.Errorf("hostnotify: peek token: %w", err)
	}
	return s, nil
}

// consumeToken spends the token with one compare-and-set UPDATE, so two concurrent
// POSTs cannot both win.
func consumeToken(ctx context.Context, db *pgxpool.Pool, secret, rawToken string, now time.Time) (Action, error) {
	if secret == "" {
		return Action{}, ErrNoSecret
	}
	if rawToken == "" || utf8.RuneCountInString(rawToken) > maxRawTokenLen {
		return Action{}, ErrNotFound
	}
	var a Action
	var payload []byte
	err := db.QueryRow(ctx, `UPDATE host_action_token SET used_at = $2 `+
		`WHERE token_hash = $1 AND used_at IS NULL AND expires_at > $2 `+
		`RETURNING action_kind, target_id, tenant_id, expires_at, payload_json`,
		tokenHash(secret, rawToken), now).Scan(&a.ActionKind, &a.TargetID, &a.TenantID, &a.ExpiresAt, &payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	if err != nil {
		return Action{}, fmt.Errorf("hostnotify: consume token: %w", err)
	}
	a.Payload = json.RawMessage(payload)
	return a, nil
}

func newRawToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("hostnotify: random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func tokenHash(secret, rawToken string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(rawToken))
	return hex.EncodeToString(mac.Sum(nil))
}

func validKind(kind string) bool {
	switch kind {
	case KindLeonSendDraft, KindUbyportRetry, KindCleanerReleasePin:
		return true
	}
	return false
}
