package mailnotify

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DefaultHostMailLanguage is the fallback language for host e-mails when a host
// account has no stored preference yet (owner decision: Czech).
const DefaultHostMailLanguage = "cs"

// HostLangQuerier is the minimal query interface needed to read user_account.lang
// (satisfied by *pgxpool.Pool, pgx.Tx, and test doubles).
type HostLangQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// NormaliseHostMailLanguage returns "cs", "en" or "vi" for a stored or request
// host language code, falling back to DefaultHostMailLanguage ("cs").
func NormaliseHostMailLanguage(value string) string {
	code := strings.ToLower(strings.TrimSpace(value))
	runes := []rune(code)
	if len(runes) > 2 {
		runes = runes[:2]
	}
	switch string(runes) {
	case "cs", "en", "vi":
		return string(runes)
	default:
		return DefaultHostMailLanguage
	}
}

// HostMailLanguage resolves the stored language preference of ownerUserID
// ("cs", "en", or "vi"), falling back to DefaultHostMailLanguage ("cs").
func HostMailLanguage(ctx context.Context, q HostLangQuerier, ownerUserID int64) string {
	if q == nil || ownerUserID <= 0 {
		return DefaultHostMailLanguage
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(lang, '') FROM user_account WHERE id = $1`, ownerUserID).Scan(&raw); err != nil {
		return DefaultHostMailLanguage
	}
	return NormaliseHostMailLanguage(raw)
}

// HostMailLanguagePtr is HostMailLanguage for a nullable owner_user_id column.
func HostMailLanguagePtr(ctx context.Context, q HostLangQuerier, ownerUserID *int64) string {
	if ownerUserID == nil {
		return DefaultHostMailLanguage
	}
	return HostMailLanguage(ctx, q, *ownerUserID)
}

// HostMailLanguageForEntity resolves the host language from a legal_entity id
// via its owner_user_id, falling back to DefaultHostMailLanguage ("cs").
func HostMailLanguageForEntity(ctx context.Context, q HostLangQuerier, legalEntityID int64) string {
	if q == nil || legalEntityID <= 0 {
		return DefaultHostMailLanguage
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT COALESCE(u.lang, '') FROM legal_entity le JOIN user_account u ON u.id = le.owner_user_id WHERE le.id = $1`, legalEntityID).Scan(&raw)
	if err != nil {
		return DefaultHostMailLanguage
	}
	return NormaliseHostMailLanguage(raw)
}
