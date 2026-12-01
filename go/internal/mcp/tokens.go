package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	tokenPrefix        = "uby_mcp_"
	tokenDisplayLen    = 16
	settingsKeyPrefix  = "mcp_token_owner_"
	tokenRandomBytes   = 32
)

// TokenRecord is the JSON metadata stored in settings for one owner's MCP token.
// It never contains the raw bearer token.
type TokenRecord struct {
	Hash      string `json:"hash"`
	Prefix    string `json:"prefix"`
	CreatedAt string `json:"created_at"`
}

// TokenStore abstracts token persistence so handlers can be unit-tested without Postgres.
type TokenStore interface {
	SaveToken(ctx context.Context, ownerID int64, rec TokenRecord, now time.Time) error
	DeleteToken(ctx context.Context, ownerID int64, now time.Time) error
	GetToken(ctx context.Context, ownerID int64) (*TokenRecord, error)
	ListTokens(ctx context.Context) (map[int64]TokenRecord, error)
}

// PGTokenStore persists hashed MCP tokens in the settings table (zero schema migration).
type PGTokenStore struct {
	Pool *pgxpool.Pool
}

func tokenSettingsKey(ownerID int64) string {
	return settingsKeyPrefix + strconv.FormatInt(ownerID, 10)
}

func parseOwnerIDFromKey(key string) (int64, bool) {
	if !strings.HasPrefix(key, settingsKeyPrefix) {
		return 0, false
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(key, settingsKeyPrefix), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// HashToken computes the SHA-256 hex digest of a raw bearer token.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// NewRawToken generates a new uby_mcp_<32-byte-base64url> token and its TokenRecord.
func NewRawToken(now time.Time) (string, TokenRecord, error) {
	buf := make([]byte, tokenRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", TokenRecord{}, err
	}
	raw := tokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
	prefix := raw
	if len(prefix) > tokenDisplayLen {
		prefix = prefix[:tokenDisplayLen]
	}
	rec := TokenRecord{
		Hash:      HashToken(raw),
		Prefix:    prefix,
		CreatedAt: now.UTC().Format("2006-01-02T15:04:05+00:00"),
	}
	return raw, rec, nil
}

// VerifyTokenHash compares a raw token against a stored SHA-256 hex digest in constant time.
func VerifyTokenHash(rawToken, storedHexHash string) bool {
	if !strings.HasPrefix(rawToken, tokenPrefix) || len(storedHexHash) != 64 {
		return false
	}
	got := HashToken(rawToken)
	return subtle.ConstantTimeCompare([]byte(got), []byte(storedHexHash)) == 1
}

// SaveToken upserts the hashed token record in settings and writes an audit row.
func (s PGTokenStore) SaveToken(ctx context.Context, ownerID int64, rec TokenRecord, now time.Time) error {
	if s.Pool == nil || ownerID <= 0 {
		return errors.New("mcp: invalid pool or owner")
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	key := tokenSettingsKey(ownerID)
	if _, err := tx.Exec(ctx, `
		INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		key, string(payload),
	); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, 'host', 'mcp_token_created', $2, $3, $3, NULL)`,
		now.UTC().Format("2006-01-02T15:04:05+00:00"),
		fmt.Sprintf("prefix=%s", rec.Prefix),
		ownerID,
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteToken removes the owner's MCP token record and writes an audit row.
func (s PGTokenStore) DeleteToken(ctx context.Context, ownerID int64, now time.Time) error {
	if s.Pool == nil || ownerID <= 0 {
		return errors.New("mcp: invalid pool or owner")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM settings WHERE key = $1`, tokenSettingsKey(ownerID)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, 'host', 'mcp_token_revoked', '', $2, $2, NULL)`,
		now.UTC().Format("2006-01-02T15:04:05+00:00"),
		ownerID,
	); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// GetToken loads the stored metadata for ownerID, or (nil, nil) if none exists.
func (s PGTokenStore) GetToken(ctx context.Context, ownerID int64) (*TokenRecord, error) {
	if s.Pool == nil || ownerID <= 0 {
		return nil, nil
	}
	var raw string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, tokenSettingsKey(ownerID)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec TokenRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListTokens loads all active MCP token records keyed by owner_user_id.
func (s PGTokenStore) ListTokens(ctx context.Context) (map[int64]TokenRecord, error) {
	out := make(map[int64]TokenRecord)
	if s.Pool == nil {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT key, value FROM settings WHERE key LIKE $1`, settingsKeyPrefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, val string
		if err := rows.Scan(&key, &val); err != nil {
			return nil, err
		}
		ownerID, ok := parseOwnerIDFromKey(key)
		if !ok {
			continue
		}
		var rec TokenRecord
		if err := json.Unmarshal([]byte(val), &rec); err != nil || rec.Hash == "" {
			continue
		}
		out[ownerID] = rec
	}
	return out, rows.Err()
}

// GenerateToken creates a new bearer token for ownerID, stores only its SHA-256 hash,
// and returns the raw token ONCE.
func GenerateToken(ctx context.Context, pool *pgxpool.Pool, ownerID int64, now time.Time) (string, TokenRecord, error) {
	return GenerateTokenWithStore(ctx, PGTokenStore{Pool: pool}, ownerID, now)
}

// GenerateTokenWithStore creates and stores a new bearer token using store.
func GenerateTokenWithStore(ctx context.Context, store TokenStore, ownerID int64, now time.Time) (string, TokenRecord, error) {
	if store == nil || ownerID <= 0 {
		return "", TokenRecord{}, errors.New("mcp: invalid store or owner")
	}
	raw, rec, err := NewRawToken(now)
	if err != nil {
		return "", TokenRecord{}, err
	}
	if err := store.SaveToken(ctx, ownerID, rec, now); err != nil {
		return "", TokenRecord{}, err
	}
	return raw, rec, nil
}

// RevokeToken revokes ownerID's active MCP bearer token.
func RevokeToken(ctx context.Context, pool *pgxpool.Pool, ownerID int64, now time.Time) error {
	return RevokeTokenWithStore(ctx, PGTokenStore{Pool: pool}, ownerID, now)
}

// RevokeTokenWithStore revokes ownerID's active MCP bearer token using store.
func RevokeTokenWithStore(ctx context.Context, store TokenStore, ownerID int64, now time.Time) error {
	if store == nil || ownerID <= 0 {
		return errors.New("mcp: invalid store or owner")
	}
	return store.DeleteToken(ctx, ownerID, now)
}

// AuthenticateBearer verifies a raw Bearer token in constant time and returns (ownerID, prefix, ok, err).
func AuthenticateBearer(ctx context.Context, pool *pgxpool.Pool, rawToken string) (int64, string, bool, error) {
	return AuthenticateBearerWithStore(ctx, PGTokenStore{Pool: pool}, rawToken)
}

// AuthenticateBearerWithStore verifies a raw Bearer token against store in constant time.
func AuthenticateBearerWithStore(ctx context.Context, store TokenStore, rawToken string) (int64, string, bool, error) {
	rawToken = strings.TrimSpace(rawToken)
	if !strings.HasPrefix(rawToken, tokenPrefix) || store == nil {
		return 0, "", false, nil
	}
	wantHash := HashToken(rawToken)
	tokens, err := store.ListTokens(ctx)
	if err != nil {
		return 0, "", false, err
	}
	var matchedOwner int64
	var matchedPrefix string
	matched := false
	for ownerID, rec := range tokens {
		if len(rec.Hash) != 64 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(rec.Hash), []byte(wantHash)) == 1 {
			matchedOwner = ownerID
			matchedPrefix = rec.Prefix
			matched = true
		}
	}
	return matchedOwner, matchedPrefix, matched, nil
}
