package trustladder

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrApartmentNotFound = errors.New("trustladder: apartment not found for owner")
	ErrInvalidScope      = errors.New("trustladder: owner and apartment ids are required")
)

func SettingKey(apartmentID int64) string {
	return fmt.Sprintf("trust_level_apt_%d", apartmentID)
}

func ParseLevel(raw string) (Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "manual":
		return LevelManual, true
	case "assisted", "supervised":
		return LevelSupervised, true
	case "autopilot", "immediate":
		return LevelAutopilot, true
	default:
		return "", false
	}
}

func DisplayKey(l Level) string {
	switch l {
	case LevelSupervised:
		return "assisted"
	case LevelAutopilot:
		return "autopilot"
	default:
		return "manual"
	}
}

func LoadPropertyLevel(ctx context.Context, pool *pgxpool.Pool, apartmentID int64) (Level, error) {
	if pool == nil || apartmentID <= 0 {
		return LevelSupervised, nil
	}

	var raw string
	err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, SettingKey(apartmentID)).Scan(&raw)
	if err == nil {
		if lvl, ok := ParseLevel(raw); ok {
			return lvl, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return LevelManual, err
	}

	var mode string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(automation_mode, 'scheduled') FROM apartment WHERE id = $1`, apartmentID).Scan(&mode); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LevelManual, ErrApartmentNotFound
		}
		return LevelManual, err
	}
	return LevelFromAutomationMode(mode), nil
}

func SavePropertyLevel(ctx context.Context, pool *pgxpool.Pool, ownerID, apartmentID int64, level Level, actor string, now time.Time) error {
	if pool == nil {
		return errors.New("trustladder: database pool is required")
	}
	if ownerID <= 0 || apartmentID <= 0 {
		return ErrInvalidScope
	}

	var owned int64
	err := pool.QueryRow(ctx, `SELECT id FROM apartment WHERE id = $1 AND owner_user_id = $2`, apartmentID, ownerID).Scan(&owned)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrApartmentNotFound
	}
	if err != nil {
		return err
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	value := DisplayKey(level)
	if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, SettingKey(apartmentID), value); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, $2, 'trust_level_changed', $3, $4, NULL, NULL)`,
		now.UTC().Format("2006-01-02T15:04:05+00:00"), actor, fmt.Sprintf("apartment=%d level=%s", apartmentID, value), ownerID,
	); err != nil {
		return err
	}

	return tx.Commit(ctx)
}
