package briefing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/deadlines"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/exceptions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
)

const (
	optInKeyPrefix   = "morning_brief_enabled_"
	defaultInterval  = 15 * time.Minute
	defaultSendHour  = 7
	morningBriefKind = "morning_brief"
)

// OptInSettingKey is the settings row that holds one owner's opt-in flag.
func OptInSettingKey(ownerID int64) string {
	return fmt.Sprintf("%s%d", optInKeyPrefix, ownerID)
}

// EnabledFromEnv reports whether the morning brief background task is switched on.
func EnabledFromEnv(getenv func(string) string) bool {
	switch strings.ToLower(strings.TrimSpace(getenv("UBYHOST_MORNING_BRIEF_ENABLED"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// IsOptedIn reports whether the owner has turned the morning brief on.
func IsOptedIn(ctx context.Context, pool *pgxpool.Pool, ownerID int64) (bool, error) {
	var value string
	err := pool.QueryRow(ctx, `SELECT COALESCE(value, '') FROM settings WHERE key = $1`,
		OptInSettingKey(ownerID)).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("briefing: read opt-in: %w", err)
	}
	return value == "1" || value == "true", nil
}

// SetOptIn stores the opt-in flag and writes an audit row in one transaction.
func SetOptIn(ctx context.Context, pool *pgxpool.Pool, ownerID int64, enabled bool, actor string, now time.Time) error {
	value := "0"
	if enabled {
		value = "1"
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("briefing: begin opt-in: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		OptInSettingKey(ownerID), value); err != nil {
		return fmt.Errorf("briefing: upsert opt-in: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit (at, actor, action, detail, owner_user_id, actor_user_id, impersonator_user_id)
		VALUES ($1, $2, 'morning_brief_toggled', $3, $4, $4, NULL)`,
		utcStamp(now), actor, "enabled="+strconv.FormatBool(enabled), ownerID); err != nil {
		return fmt.Errorf("briefing: audit opt-in: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("briefing: commit opt-in: %w", err)
	}
	return nil
}

func utcStamp(now time.Time) string {
	return now.UTC().Format("2006-01-02T15:04:05+00:00")
}

func isEnglish(lang string) bool {
	return strings.EqualFold(strings.TrimSpace(lang), "en")
}

func severityLabel(sev string, en bool) string {
	switch sev {
	case exceptions.SeverityCritical:
		if en {
			return "critical"
		}
		return "kritické"
	case exceptions.SeverityWarning:
		if en {
			return "warning"
		}
		return "upozornění"
	default:
		return "info"
	}
}

// FormatEmail renders the daily brief. It carries no guest names, contact
// details or identity numbers: only counts, property names, stay dates and
// exception titles.
func FormatEmail(b DailyBriefing, lang, appBaseURL string) (subject, textBody, htmlBody string) {
	en := isEnglish(lang)
	headline := b.HeadlineCS
	subject = "Ranní přehled UbyHost"
	labels := map[string]string{
		"arrivals": "Příjezdy v příštích 48 hodinách",
		"none":     "Žádné příjezdy.",
		"open":     "Otevřené položky",
		"nothing":  "Žádné otevřené položky.",
		"zt":       "Zero-touch podání za posledních 30 dní",
		"zt_line":  "%.0f %% z %d pobytů bez zásahu hosta nebo hostitele.",
		"cta":      "Otevřít přehled",
	}
	if en {
		headline = b.HeadlineEN
		subject = "UbyHost morning brief"
		labels = map[string]string{
			"arrivals": "Arrivals in the next 48 hours",
			"none":     "No arrivals.",
			"open":     "Open items",
			"nothing":  "No open items.",
			"zt":       "Zero-touch filing over the last 30 days",
			"zt_line":  "%.0f %% of %d stays filed without manual work.",
			"cta":      "Open your dashboard",
		}
	}
	dashboardURL := strings.TrimRight(appBaseURL, "/") + "/"
	zt := fmt.Sprintf(labels["zt_line"], b.ZeroTouchRatePct, b.TotalStays30d)

	var tb strings.Builder
	tb.WriteString(headline + "\n\n")
	tb.WriteString(labels["arrivals"] + ":\n")
	if len(b.ArrivalsNext48h) == 0 {
		tb.WriteString("  " + labels["none"] + "\n")
	}
	for _, a := range b.ArrivalsNext48h {
		fmt.Fprintf(&tb, "  - %s (%s - %s)\n", a.PropertyName, a.DateFrom, a.DateTo)
	}
	tb.WriteString("\n" + labels["open"] + ":\n")
	if len(b.Exceptions) == 0 {
		tb.WriteString("  " + labels["nothing"] + "\n")
	}
	for _, ex := range b.Exceptions {
		fmt.Fprintf(&tb, "  - %s [%s] %s\n", ex.Title, severityLabel(ex.Severity, en), ex.PropertyName)
	}
	tb.WriteString("\n" + labels["zt"] + ":\n  " + zt + "\n\n")
	tb.WriteString(labels["cta"] + ": " + dashboardURL + "\n")
	textBody = tb.String()

	mailLang := "cs"
	catLabel := "Ranní přehled"
	if en {
		mailLang = "en"
		catLabel = "Morning brief"
	}
	blocks := []string{
		mailnotify.BlockHeading(subject),
		mailnotify.BlockParagraph(headline, false),
	}
	if len(b.ArrivalsNext48h) == 0 {
		blocks = append(blocks, mailnotify.BlockSection(labels["arrivals"], labels["none"]))
	} else {
		rows := make([]mailnotify.PanelRow, 0, len(b.ArrivalsNext48h))
		for _, a := range b.ArrivalsNext48h {
			rows = append(rows, mailnotify.PanelRow{
				Label: a.PropertyName,
				Value: a.DateFrom + " – " + a.DateTo,
			})
		}
		blocks = append(blocks, mailnotify.BlockActionPanel(labels["arrivals"], rows, nil, ""))
	}
	if len(b.Exceptions) == 0 {
		blocks = append(blocks, mailnotify.BlockSection(labels["open"], labels["nothing"]))
	} else {
		rows := make([]mailnotify.PanelRow, 0, len(b.Exceptions))
		for _, ex := range b.Exceptions {
			rows = append(rows, mailnotify.PanelRow{
				Label: "[" + severityLabel(ex.Severity, en) + "] " + ex.PropertyName,
				Value: ex.Title,
			})
		}
		blocks = append(blocks, mailnotify.BlockActionPanel(labels["open"], rows, nil, ""))
	}
	blocks = append(blocks,
		mailnotify.BlockCallout(labels["zt"], zt, "info"),
		mailnotify.BlockActionButton(dashboardURL, labels["cta"]),
	)
	htmlBody = mailnotify.RenderShell(mailnotify.RenderShellParams{
		PublicBaseURL: strings.TrimRight(appBaseURL, "/"),
		Lang:          mailLang,
		Title:         subject,
		Preheader:     headline,
		CategoryLabel: catLabel,
		Blocks:        blocks,
		FooterLines:   []any{"UbyHost"},
		FallbackURL:   dashboardURL,
		FallbackLabel: mailnotify.HostLinkFallback(mailLang),
	})
	return subject, textBody, htmlBody
}

// EnqueueForOwner queues at most one brief per owner per Prague calendar day.
// It returns false when today's brief is already in email_outbox.
func EnqueueForOwner(ctx context.Context, pool *pgxpool.Pool, ownerID int64, toEmail, lang, appBaseURL string, now time.Time) (bool, error) {
	if pool == nil {
		return false, errors.New("briefing: nil pool")
	}
	todayPrague := deadlines.LocalNow(now).Format("2006-01-02")
	key := fmt.Sprintf("morning_brief:%d:%s", ownerID, todayPrague)

	var existing int64
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM email_outbox WHERE idempotency_key = $1`, key).Scan(&existing); err != nil {
		return false, fmt.Errorf("briefing: check outbox: %w", err)
	}
	if existing > 0 {
		return false, nil
	}

	brief, err := BuildDailyBriefing(ctx, pool, ownerID, now)
	if err != nil {
		return false, err
	}
	subject, textBody, htmlBody := FormatEmail(brief, lang, appBaseURL)
	payload, err := json.Marshal(map[string]string{"text": textBody, "html": htmlBody})
	if err != nil {
		return false, fmt.Errorf("briefing: encode payload: %w", err)
	}

	ts := utcStamp(now)
	tag, err := pool.Exec(ctx, `INSERT INTO email_outbox (idempotency_key, kind, reservation_id, apartment_id, owner_user_id,
		to_email, cc_email, subject, payload, state, attempts, next_attempt_at, created_at, updated_at)
		VALUES ($1, $2, NULL, NULL, $3, $4, NULL, $5, $6, 'queued', 0, $7, $7, $7)
		ON CONFLICT (idempotency_key) DO NOTHING`,
		key, morningBriefKind, ownerID, toEmail, subject, string(payload), ts)
	if err != nil {
		return false, fmt.Errorf("briefing: enqueue: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RunOnce queues today's brief for every opted-in owner with an active
// account and an email address. It returns how many briefs were queued.
func RunOnce(ctx context.Context, pool *pgxpool.Pool, appBaseURL string, now time.Time) (int, error) {
	if pool == nil {
		return 0, errors.New("briefing: nil pool")
	}
	rows, err := pool.Query(ctx, `
WITH opted AS (
    SELECT CAST(REPLACE(s.key, 'morning_brief_enabled_', '') AS BIGINT) AS owner_id
    FROM settings s
    WHERE s.key ~ '^morning_brief_enabled_[0-9]+$' AND s.value IN ('1', 'true')
)
SELECT u.id, u.email, COALESCE(u.lang, 'cs')
FROM opted o
JOIN user_account u ON u.id = o.owner_id
WHERE COALESCE(u.email, '') <> '' AND COALESCE(u.active, 1) <> 0
ORDER BY u.id`)
	if err != nil {
		return 0, fmt.Errorf("briefing: list opted-in owners: %w", err)
	}
	type target struct {
		id    int64
		email string
		lang  string
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.email, &t.lang); err != nil {
			rows.Close()
			return 0, fmt.Errorf("briefing: scan owner: %w", err)
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("briefing: owner rows: %w", err)
	}

	queued := 0
	failed := 0
	for _, t := range targets {
		ok, err := EnqueueForOwner(ctx, pool, t.id, t.email, t.lang, appBaseURL, now)
		if err != nil {
			failed++
			slog.Warn("morning brief enqueue failed", "owner_id", t.id)
			continue
		}
		if ok {
			queued++
		}
	}
	slog.Info("morning brief run", "queued", queued, "failed", failed,
		"date_prague", deadlines.LocalNow(now).Format("2006-01-02"))
	if failed > 0 {
		return queued, fmt.Errorf("briefing: %d owner(s) failed to enqueue", failed)
	}
	return queued, nil
}

// Worker runs RunOnce every Interval once the Prague clock reaches SendHourPrague.
// Zero values fall back to a 15 minute interval and a 07:00 send hour.
type Worker struct {
	Pool           *pgxpool.Pool
	AppBaseURL     string
	Interval       time.Duration
	SendHourPrague int
	Now            func() time.Time
}

func (w Worker) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Run ticks until ctx is cancelled. Each tick is idempotent per owner and day.
func (w Worker) Run(ctx context.Context) {
	interval := w.Interval
	if interval <= 0 {
		interval = defaultInterval
	}
	sendHour := w.SendHourPrague
	if sendHour <= 0 || sendHour > 23 {
		sendHour = defaultSendHour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		now := w.now()
		if deadlines.LocalNow(now).Hour() >= sendHour {
			if _, err := RunOnce(ctx, w.Pool, w.AppBaseURL, now); err != nil {
				slog.Warn("morning brief run failed", "error", err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
