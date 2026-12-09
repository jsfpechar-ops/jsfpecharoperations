package inbox

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

// LeonPolicyStore reads and writes the Leon autonomy policy and its correction log.
type LeonPolicyStore interface {
	GetLeonPolicy(ctx context.Context, ownerID int64, apartmentID *int64) (ai.LeonAutonomyPolicy, error)
	SaveLeonPolicy(ctx context.Context, ownerID int64, apartmentID *int64, p ai.LeonAutonomyPolicy, at string) error
	LogLeonCorrection(ctx context.Context, ownerID int64, apartmentID *int64, topic ai.LeonTopic, action, at string) error
}

// leonPolicyDB is the query surface shared by the pool and a transaction.
type leonPolicyDB interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// loadEffectiveLeonPolicy resolves the policy for a flat: its own row, else the
// workspace row, else the legacy auto_reply_level. A flat row replaces the
// workspace row as a whole.
func loadEffectiveLeonPolicy(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64) (ai.LeonAutonomyPolicy, error) {
	if apartmentID != nil {
		p, ok, err := readLeonPolicyRow(ctx, db, ownerID, apartmentID)
		if err != nil {
			return ai.LeonAutonomyPolicy{}, err
		}
		if ok {
			return p, nil
		}
	}
	p, ok, err := readLeonPolicyRow(ctx, db, ownerID, nil)
	if err != nil {
		return ai.LeonAutonomyPolicy{}, err
	}
	if ok {
		return p, nil
	}
	var level int
	err = db.QueryRow(ctx, `SELECT auto_reply_level FROM workspace_leon_settings WHERE owner_user_id = $1`, ownerID).Scan(&level)
	if errors.Is(err, pgx.ErrNoRows) {
		level = 1
	} else if err != nil {
		return ai.LeonAutonomyPolicy{}, err
	}
	return ai.LegacyAutonomyPolicy(level), nil
}

func readLeonPolicyRow(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64) (ai.LeonAutonomyPolicy, bool, error) {
	var mode, wifi, rules, early, ext, clean, complaints, confidence, quietStart, quietEnd string
	err := db.QueryRow(ctx, `SELECT mode, wifi_checkin, house_rules, early_late, extensions_pricing,
		cleaner_maintenance, complaints_refunds, confidence, quiet_start, quiet_end
		FROM leon_autonomy_policy WHERE owner_user_id = $1 AND apartment_id IS NOT DISTINCT FROM $2::bigint`,
		ownerID, apartmentID,
	).Scan(&mode, &wifi, &rules, &early, &ext, &clean, &complaints, &confidence, &quietStart, &quietEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return ai.LeonAutonomyPolicy{}, false, nil
	}
	if err != nil {
		return ai.LeonAutonomyPolicy{}, false, err
	}
	return ai.LeonAutonomyPolicy{
		Autopilot: mode == "autopilot",
		Topics: map[ai.LeonTopic]ai.LeonTopicSetting{
			ai.LeonTopicWifiCheckIn: ai.LeonTopicSetting(wifi),
			ai.LeonTopicHouseRules:  ai.LeonTopicSetting(rules),
			ai.LeonTopicEarlyLate:   ai.LeonTopicSetting(early),
			ai.LeonTopicExtensions:  ai.LeonTopicSetting(ext),
			ai.LeonTopicCleaner:     ai.LeonTopicSetting(clean),
			ai.LeonTopicComplaints:  ai.LeonTopicSetting(complaints),
		},
		Confidence: confidence,
		QuietStart: quietStart,
		QuietEnd:   quietEnd,
	}, true, nil
}

func saveLeonPolicyRow(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64, p ai.LeonAutonomyPolicy, at string) error {
	mode := "suggest"
	if p.Autopilot {
		mode = "autopilot"
	}
	conflict := "(owner_user_id) WHERE apartment_id IS NULL"
	if apartmentID != nil {
		conflict = "(owner_user_id, apartment_id) WHERE apartment_id IS NOT NULL"
	}
	_, err := db.Exec(ctx, `INSERT INTO leon_autonomy_policy (owner_user_id, apartment_id, mode, wifi_checkin, house_rules,
		early_late, extensions_pricing, cleaner_maintenance, complaints_refunds, confidence, quiet_start, quiet_end, updated_at)
		VALUES ($1, $2::bigint, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT `+conflict+` DO UPDATE SET
			mode = EXCLUDED.mode,
			wifi_checkin = EXCLUDED.wifi_checkin,
			house_rules = EXCLUDED.house_rules,
			early_late = EXCLUDED.early_late,
			extensions_pricing = EXCLUDED.extensions_pricing,
			cleaner_maintenance = EXCLUDED.cleaner_maintenance,
			complaints_refunds = EXCLUDED.complaints_refunds,
			confidence = EXCLUDED.confidence,
			quiet_start = EXCLUDED.quiet_start,
			quiet_end = EXCLUDED.quiet_end,
			updated_at = EXCLUDED.updated_at`,
		ownerID,
		apartmentID,
		mode,
		string(p.Setting(ai.LeonTopicWifiCheckIn)),
		string(p.Setting(ai.LeonTopicHouseRules)),
		string(p.Setting(ai.LeonTopicEarlyLate)),
		string(p.Setting(ai.LeonTopicExtensions)),
		string(p.Setting(ai.LeonTopicCleaner)),
		string(p.Setting(ai.LeonTopicComplaints)),
		p.Confidence,
		p.QuietStart,
		p.QuietEnd,
		at,
	)
	return err
}

func logLeonCorrection(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64, topic ai.LeonTopic, action, at string) error {
	_, err := db.Exec(ctx, `INSERT INTO leon_correction_log (owner_user_id, apartment_id, topic, action, created_at)
		VALUES ($1, $2::bigint, $3, $4, $5)`, ownerID, apartmentID, string(topic), action, at)
	return err
}

// GetLeonPolicy returns the effective policy for a flat, or the workspace when apartmentID is nil.
func (s *PGStore) GetLeonPolicy(ctx context.Context, ownerID int64, apartmentID *int64) (ai.LeonAutonomyPolicy, error) {
	return loadEffectiveLeonPolicy(ctx, s.Pool, ownerID, apartmentID)
}

// SaveLeonPolicy upserts the policy row for a flat, or the workspace when apartmentID is nil.
func (s *PGStore) SaveLeonPolicy(ctx context.Context, ownerID int64, apartmentID *int64, p ai.LeonAutonomyPolicy, at string) error {
	return saveLeonPolicyRow(ctx, s.Pool, ownerID, apartmentID, p, at)
}

// LogLeonCorrection records a one-tap correction without any guest text.
func (s *PGStore) LogLeonCorrection(ctx context.Context, ownerID int64, apartmentID *int64, topic ai.LeonTopic, action, at string) error {
	return logLeonCorrection(ctx, s.Pool, ownerID, apartmentID, topic, action, at)
}
