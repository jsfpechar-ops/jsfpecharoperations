package inbox

import (
	"context"
	"errors"
	"fmt"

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
	workspace, err := loadWorkspaceLeonPolicy(ctx, db, ownerID)
	if err != nil {
		return ai.LeonAutonomyPolicy{}, err
	}
	if apartmentID == nil {
		return workspace, nil
	}
	flat, ok, err := readLeonPolicyRow(ctx, db, ownerID, apartmentID)
	if err != nil {
		return ai.LeonAutonomyPolicy{}, err
	}
	if !ok {
		return workspace, nil
	}
	return EffectiveLeonPolicy(workspace, flat, true), nil
}

func loadWorkspaceLeonPolicy(ctx context.Context, db leonPolicyDB, ownerID int64) (ai.LeonAutonomyPolicy, error) {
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

// LeonPolicyTxStore runs Leon policy and correction writes in one transaction.
type LeonPolicyTxStore interface {
	WithLeonPolicyTx(ctx context.Context, ownerID int64, fn func(db leonPolicyDB) error) error
}

// leonTopicColumns maps each writable matrix row to its leon_autonomy_policy column.
// Complaints, refunds and damage is locked to Escalate and has no column here.
var leonTopicColumns = map[ai.LeonTopic]string{
	ai.LeonTopicWifiCheckIn: "wifi_checkin",
	ai.LeonTopicHouseRules:  "house_rules",
	ai.LeonTopicEarlyLate:   "early_late",
	ai.LeonTopicExtensions:  "extensions_pricing",
	ai.LeonTopicCleaner:     "cleaner_maintenance",
}

// WithLeonPolicyTx runs fn in one transaction. It locks the owner's user_account
// row first, so every Leon policy and correction write for that owner runs in turn.
func (s *PGStore) WithLeonPolicyTx(ctx context.Context, ownerID int64, fn func(db leonPolicyDB) error) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM user_account WHERE id = $1 FOR UPDATE`, ownerID); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpsertTopicOverride writes one topic setting for a flat, or the workspace when apartmentID is nil.
// It never writes the other topics, so concurrent corrections to different topics do not overwrite each other.
func (s *PGStore) UpsertTopicOverride(ctx context.Context, ownerID int64, apartmentID *int64, topic ai.LeonTopic, level ai.LeonTopicSetting, at string) error {
	return s.WithLeonPolicyTx(ctx, ownerID, func(db leonPolicyDB) error {
		return upsertLeonTopicOverride(ctx, db, ownerID, apartmentID, topic, level, at)
	})
}

// upsertLeonTopicOverride seeds a missing flat row from the effective policy, then
// updates only the one topic column. A seeded flat row marks every topic 'inherit',
// so only explicit corrections pin a topic on the flat.
func upsertLeonTopicOverride(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64, topic ai.LeonTopic, level ai.LeonTopicSetting, at string) error {
	column, ok := leonTopicColumns[topic]
	if !ok {
		return fmt.Errorf("leon topic %q has no policy column", topic)
	}
	_, hasRow, err := readLeonPolicyRow(ctx, db, ownerID, apartmentID)
	if err != nil {
		return err
	}
	if !hasRow {
		seed, err := loadEffectiveLeonPolicy(ctx, db, ownerID, apartmentID)
		if err != nil {
			return err
		}
		if apartmentID != nil {
			seed = inheritingFlatSeed(seed)
		}
		if err := saveLeonPolicyRow(ctx, db, ownerID, apartmentID, seed, at); err != nil {
			return err
		}
	}
	tag, err := db.Exec(ctx, `UPDATE leon_autonomy_policy SET `+column+` = $1, updated_at = $2
		WHERE owner_user_id = $3 AND apartment_id IS NOT DISTINCT FROM $4::bigint`,
		string(level), at, ownerID, apartmentID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("leon policy row for owner %d not updated", ownerID)
	}
	return nil
}

// leonInherit is the PG-only storage value for a flat topic that follows the workspace.
// It is never a user-selectable setting and never reaches ParseLeonTopicSetting.
const leonInherit ai.LeonTopicSetting = "inherit"

// EffectiveLeonPolicy applies workspace precedence. A workspace with autopilot off
// stops every flat, whatever the flat row says. A flat topic stored as 'inherit'
// takes the workspace setting; an explicit flat topic keeps its own value.
func EffectiveLeonPolicy(workspace, flat ai.LeonAutonomyPolicy, hasFlat bool) ai.LeonAutonomyPolicy {
	if !hasFlat {
		return cloneLeonPolicy(workspace)
	}
	out := flat
	out.Autopilot = flat.Autopilot && workspace.Autopilot
	if flat.Confidence == ai.LeonConfidenceInherit || flat.Confidence == "" {
		out.Confidence = workspace.Confidence
	}
	out.Topics = make(map[ai.LeonTopic]ai.LeonTopicSetting, len(workspace.Topics)+len(flat.Topics))
	for topic, setting := range workspace.Topics {
		out.Topics[topic] = setting
	}
	for topic, setting := range flat.Topics {
		if setting == leonInherit || setting == "" {
			continue
		}
		out.Topics[topic] = setting
	}
	return out
}

func cloneLeonPolicy(p ai.LeonAutonomyPolicy) ai.LeonAutonomyPolicy {
	out := p
	out.Topics = make(map[ai.LeonTopic]ai.LeonTopicSetting, len(p.Topics))
	for topic, setting := range p.Topics {
		out.Topics[topic] = setting
	}
	return out
}

// inheritingFlatSeed keeps the flat's mode and quiet hours but marks confidence and
// every matrix topic 'inherit', so later workspace changes still reach the flat.
func inheritingFlatSeed(p ai.LeonAutonomyPolicy) ai.LeonAutonomyPolicy {
	out := cloneLeonPolicy(p)
	out.Confidence = ai.LeonConfidenceInherit
	for topic := range leonTopicColumns {
		out.Topics[topic] = leonInherit
	}
	return out
}

// saveGuideCardRow inserts a host-confirmed Guide card. A non-nil apartmentID that
// the owner does not hold makes the insert affect no rows, which returns ErrThreadNotFound.
func saveGuideCardRow(ctx context.Context, db leonPolicyDB, ownerID int64, apartmentID *int64, card ai.DistillGuideProposal, at string) (int64, error) {
	var aptArg any
	if apartmentID != nil {
		aptArg = *apartmentID
	}
	var id int64
	err := db.QueryRow(ctx, sqlSaveGuideCard, aptArg, ownerID, card.Topic, card.Title, card.Location,
		card.Steps, card.WatchOut, at).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrThreadNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("inbox save guide card: %w", err)
	}
	return id, nil
}

func saveLeonSettingsRow(ctx context.Context, db leonPolicyDB, ownerID int64, cfg ai.WorkspaceLeonTone, at string) error {
	_, err := db.Exec(ctx, `INSERT INTO workspace_leon_settings (owner_user_id, tone, czech_addressing, auto_reply_level, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (owner_user_id) DO UPDATE SET
			tone = excluded.tone,
			czech_addressing = excluded.czech_addressing,
			auto_reply_level = excluded.auto_reply_level,
			updated_at = excluded.updated_at`,
		ownerID, cfg.Tone, cfg.CzechAddressing, cfg.AutoReplyLevel, at)
	return err
}

func sameApartment(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
