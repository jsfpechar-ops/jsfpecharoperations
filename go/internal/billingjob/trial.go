package billingjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	_ "time/tzdata" // the Prague zone must exist even on a bare container

	"github.com/jackc/pgx/v5"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mail"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/mailnotify"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/ubyport"
)

const trialDays = 30

type trialCounts struct{ started, reminded, active, paused int }

// runTrial is billing_trial.run: start due trials, send the reminders, end
// finished trials. day is the date billing_jobs.run passes down.
func (r *Runner) runTrial(ctx context.Context, day time.Time) (trialCounts, error) {
	var c trialCounts
	if !BillingEnabled() {
		return c, nil
	}
	pendingOwners, err := r.ownerIDs(ctx, `SELECT owner_user_id FROM billing_account WHERE status = 'trial_pending' ORDER BY owner_user_id`)
	if err != nil {
		return c, err
	}
	for _, owner := range pendingOwners {
		started, err := r.startTrial(ctx, owner, day)
		if err != nil {
			return c, err
		}
		if started {
			c.started++
		}
	}
	if err := r.recoverStrandedUltraOrders(ctx, day); err != nil {
		return c, err
	}
	if err := r.reconcileLegacyUltraTrials(ctx); err != nil {
		return c, err
	}
	if err := r.recoverUnsentInvoices(ctx, day); err != nil {
		return c, err
	}
	rows, err := r.Pool.Query(ctx,
		`SELECT owner_user_id, COALESCE(trial_ends_at, ''), COALESCE(plan, '') FROM billing_account
		 WHERE status = 'trialing' ORDER BY owner_user_id`)
	if err != nil {
		return c, err
	}
	type trialing struct {
		owner      int64
		ends, plan string
	}
	var list []trialing
	for rows.Next() {
		var t trialing
		if err := rows.Scan(&t.owner, &t.ends, &t.plan); err != nil {
			rows.Close()
			return c, err
		}
		list = append(list, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return c, err
	}
	for _, t := range list {
		ends, err := parseDate(t.ends)
		if err != nil {
			return c, err
		}
		left := int(ends.Sub(day).Hours() / 24)
		switch {
		case left < 0:
			if r.afterExpiryListRead != nil {
				r.afterExpiryListRead(t.owner)
			}
			state, err := r.finishTrial(ctx, t.owner, day)
			if err != nil {
				return c, err
			}
			switch state {
			case "active":
				c.active++
			case "paused":
				c.paused++
			}
		case (left == 7 || left == 3 || left == 0) && t.plan == "":
			ok, err := r.billingTrialMail(ctx, t.owner, left, day10(t.ends))
			if err != nil {
				return c, err
			}
			if ok {
				c.reminded++
			}
		}
	}
	return c, nil
}

func (r *Runner) ownerIDs(ctx context.Context, query string) ([]int64, error) {
	rows, err := r.Pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// startTrial is billing_trial.start: recover a pending trial from its verified
// date. Free trials are standard and Max only: a pending Ultra order is never
// trialled and is activated as paid by billing.Place. The trial write and its audit row commit together,
// so a competing job cannot reset a started trial.
func (r *Runner) startTrial(ctx context.Context, owner int64, day time.Time) (bool, error) {
	var stamp *string
	err := r.Pool.QueryRow(ctx,
		`SELECT email_verified_at FROM user_account WHERE id = $1 AND active = 1`, owner).Scan(&stamp)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if stamp == nil || *stamp == "" {
		return false, nil
	}
	first, last, err := activationDates(*stamp)
	if err != nil {
		return false, err
	}
	if first.After(day) {
		return false, nil
	}
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx,
		`UPDATE billing_account SET status = 'trialing', trial_started_at = $1, trial_ends_at = $2, updated_at = $3
		 WHERE owner_user_id = $4 AND status = 'trial_pending' AND trial_started_at IS NULL AND trial_ends_at IS NULL
		   AND COALESCE(plan, '') IN ('', 'standard', 'max')`,
		first.Format(isoDate), last.Format(isoDate), ubyport.UTCNow(), owner)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := audit(ctx, tx, "system", "billing_status", "trial_pending->trialing", &owner); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// activationDates is billing_trial.activation_dates: the local date of the stamp,
// and the local date containing the stamp plus thirty days in UTC.
func activationDates(stamp string) (first, last time.Time, err error) {
	moment, err := parseStamp(stamp)
	if err != nil {
		return first, last, err
	}
	zone, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return first, last, err
	}
	return Today(moment.In(zone)), Today(moment.UTC().AddDate(0, 0, trialDays).In(zone)), nil
}

// parseStamp is datetime.fromisoformat; a stamp without an offset is UTC.
func parseStamp(stamp string) (time.Time, error) {
	text := strings.Replace(strings.TrimSpace(stamp), " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", isoDate} {
		if t, err := time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid isoformat string %q", stamp)
}

// recoverStrandedUltraOrders activates paid Ultra orders that were saved while
// pending before billing.Place activated them at once. Ultra never trials, so
// these rows have no trial dates. An order that already has a stored period
// keeps it, so the invoice for that period is reused rather than issued again.
func (r *Runner) recoverStrandedUltraOrders(ctx context.Context, day time.Time) error {
	owners, err := r.ownerIDs(ctx, `SELECT owner_user_id FROM billing_account
		WHERE status = 'trial_pending' AND plan = 'ultra' AND trial_started_at IS NULL
		  AND trial_ends_at IS NULL ORDER BY owner_user_id`)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		from, to, ok, err := r.activateStrandedUltra(ctx, owner, day)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		id, err := r.invoicer().IssueForPeriod(ctx, owner, from, to, day)
		if err != nil {
			slog.Error("stranded ultra invoice issue", "owner_user_id", owner, "err", err)
			continue
		}
		if err := r.invoicer().Send(ctx, id); err != nil {
			slog.Error("stranded ultra invoice send", "owner_user_id", owner, "invoice_id", id, "err", err)
		}
	}
	return nil
}

// reconcileLegacyUltraTrials takes rows written as plan='ultra' while still
// trialing off the Ultra trial: it restores the last plan on a paid order
// (standard or max), else standard, and keeps the trial. Rows that no longer
// match are skipped, so repeated passes are harmless.
func (r *Runner) reconcileLegacyUltraTrials(ctx context.Context) error {
	owners, err := r.ownerIDs(ctx, `SELECT owner_user_id FROM billing_account
		WHERE plan = 'ultra' AND status = 'trialing' ORDER BY owner_user_id`)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		plan := "standard"
		var last string
		err := r.Pool.QueryRow(ctx, `SELECT split_part(detail, ' ', 1) FROM audit
			WHERE owner_user_id = $1 AND action = 'billing_order' AND split_part(detail, ' ', 1) IN ('standard', 'max')
			ORDER BY id DESC LIMIT 1`, owner).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if last != "" {
			plan = last
		}
		tag, err := r.Pool.Exec(ctx, `UPDATE billing_account SET plan = $1, updated_at = $2
			WHERE owner_user_id = $3 AND plan = 'ultra' AND status = 'trialing'`, plan, ubyport.UTCNow(), owner)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		if err := audit(ctx, r.Pool, "system", "billing_plan", "ultra->"+plan, &owner); err != nil {
			slog.Error("legacy ultra trial audit", "owner_user_id", owner, "err", err)
		}
	}
	return nil
}

// recoverUnsentInvoices queues the invoice mail again for invoices issued in the
// seven days up to the runner's day that have no outbox row, for example when
// Send failed after the invoice was committed. The window keeps historical
// invoices from being mailed again and lets golden replays stay deterministic.
func (r *Runner) recoverUnsentInvoices(ctx context.Context, day time.Time) error {
	if !MailEnabled() {
		return nil
	}
	cutoff := day.UTC().AddDate(0, 0, -7).Format(isoDate)
	until := day.UTC().Format(isoDate)
	rows, err := r.Pool.Query(ctx, `SELECT pi.id FROM platform_invoice pi
		WHERE pi.kind = 'invoice' AND pi.voided = 0 AND pi.owner_user_id IS NOT NULL
		  AND pi.issue_date >= $1 AND pi.issue_date <= $2
		  AND NOT EXISTS (SELECT 1 FROM email_outbox e WHERE e.idempotency_key = 'billing-invoice-' || pi.id::text)
		ORDER BY pi.id`, cutoff, until)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := r.invoicer().Send(ctx, id); err != nil {
			slog.Error("unsent invoice recovery", "invoice_id", id, "err", err)
		}
	}
	return nil
}

// activateStrandedUltra moves one stranded Ultra account to active and stores
// its period in one transaction, so a refused transition never leaves a period
// behind. ok is false when the account is not activated.
func (r *Runner) activateStrandedUltra(ctx context.Context, owner int64, day time.Time) (from, to string, ok bool, err error) {
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return "", "", false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "billing_account", int32(owner)); err != nil {
		return "", "", false, err
	}
	var interval, storedFrom, storedTo string
	err = tx.QueryRow(ctx,
		`SELECT COALESCE(billing_interval, ''), COALESCE(period_start, ''), COALESCE(period_end, '')
		 FROM billing_account WHERE owner_user_id = $1 AND status = 'trial_pending' AND plan = 'ultra'`, owner,
	).Scan(&interval, &storedFrom, &storedTo)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if interval == "" {
		slog.Error("stranded ultra order not activated", "owner_user_id", owner)
		return "", "", false, nil
	}
	if storedFrom != "" && storedTo == "" {
		slog.Error("stranded ultra order has a period start but no period end", "owner_user_id", owner)
		return "", "", false, nil
	}
	old, moved, err := setStatusTx(ctx, tx, owner, "active")
	if err != nil {
		return "", "", false, err
	}
	if !moved {
		slog.Error("stranded ultra order: refused transition", "owner_user_id", owner)
		return "", "", false, nil
	}
	if storedFrom == "" {
		from, to = day.Format(isoDate), periodEnd(day, interval).Format(isoDate)
		if _, err := tx.Exec(ctx,
			`UPDATE billing_account SET period_start = $1, period_end = $2, updated_at = $3 WHERE owner_user_id = $4`,
			from, to, ubyport.UTCNow(), owner); err != nil {
			return "", "", false, err
		}
	} else {
		from, to = day10(storedFrom), day10(storedTo)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", false, err
	}
	if err := audit(ctx, r.Pool, "system", "billing_status", old+"->active", &owner); err != nil {
		slog.Error("stranded ultra audit", "owner_user_id", owner, "err", err)
	}
	return from, to, true, nil
}

// finishTrial is billing_trial.finish: active on the ordered plan, else paused.
// It runs under the billing account lock that billing.Place also takes, and it
// rechecks the status, the plan and the trial end there. A paid activation that
// committed after the expiry list was read is left alone. The returned state is
// "" when the account no longer needs the expiry.
func (r *Runner) finishTrial(ctx context.Context, owner int64, day time.Time) (string, error) {
	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, "billing_account", int32(owner)); err != nil {
		return "", err
	}
	acc, err := loadAccount(ctx, tx, owner)
	if err != nil {
		return "", err
	}
	if acc == nil {
		return "", errors.New("billing account vanished")
	}
	if acc.Status != "trialing" || acc.TrialEndsAt == "" {
		return "", nil
	}
	ends, err := parseDate(acc.TrialEndsAt)
	if err != nil {
		return "", err
	}
	if int(ends.Sub(day).Hours()/24) >= 0 {
		return "", nil
	}
	state := "paused"
	if acc.Plan != nil && *acc.Plan != "" && acc.Interval != nil && *acc.Interval != "" {
		state = "active"
		start := ends.AddDate(0, 0, 1)
		if _, err := tx.Exec(ctx,
			`UPDATE billing_account SET period_start = $1, period_end = $2, updated_at = $3 WHERE owner_user_id = $4`,
			start.Format(isoDate), periodEnd(start, *acc.Interval).Format(isoDate), ubyport.UTCNow(), owner); err != nil {
			return "", err
		}
	}
	old, moved, err := setStatusTx(ctx, tx, owner, state)
	if err != nil {
		return "", err
	}
	if !moved {
		return "", nil
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	if err := audit(ctx, r.Pool, "system", "billing_status", old+"->"+state, &owner); err != nil {
		return state, err
	}
	return state, nil
}

// billingTrialMail is mail_notify.billing_trial: one reminder per stage, key
// billing-trial-<owner>-<end>-<days>; true when a mail row exists or was queued.
func (r *Runner) billingTrialMail(ctx context.Context, owner int64, daysLeft int, ends string) (bool, error) {
	lang := mailnotify.HostMailLanguage(ctx, r.Pool, owner)
	stats, err := r.loadTrialStats(ctx, owner)
	if err != nil {
		return false, err
	}
	content := mail.BuildBillingTrialWithStatsLang(AppBaseURL(), PublicBaseURL(), OperatorEmail(), lang, daysLeft, mailnotify.FormatDateLocale(lang, ends), stats)
	return r.queueServiceMail(ctx, "billing_trial", fmt.Sprintf("billing-trial-%d-%s-%d", owner, ends, daysLeft), owner, lang, content)
}

func (r *Runner) loadTrialStats(ctx context.Context, owner int64) (mail.TrialStats, error) {
	var stats mail.TrialStats
	if err := r.Pool.QueryRow(ctx,
		`SELECT
			COUNT(*) FILTER (WHERE g.archived_at IS NULL),
			COUNT(*) FILTER (WHERE g.archived_at IS NULL AND g.submit_state = 'sent')
		 FROM guest g
		 JOIN reservation r ON r.id = g.reservation_id
		 JOIN apartment a ON a.id = r.apartment_id
		 WHERE a.owner_user_id = $1
		   AND r.archived_at IS NULL
		   AND COALESCE(r.source, '') != 'demo'`, owner).Scan(&stats.Guests, &stats.Filed); err != nil {
		return stats, err
	}
	var rawSelection *string
	err := r.Pool.QueryRow(ctx,
		`SELECT signup_selection_json FROM user_account WHERE id = $1`, owner).Scan(&rawSelection)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return stats, err
	}
	if rawSelection != nil {
		stats.SelectedPlan, stats.SelectedInterval = parseSignupSelection(*rawSelection)
	}
	return stats, nil
}

func parseSignupSelection(raw string) (plan, interval string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return "", ""
	}
	if p, ok := m["plan"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "standard", "max":
			plan = strings.ToLower(strings.TrimSpace(p))
		}
	}
	if iv, ok := m["interval"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(iv)) {
		case "month", "year":
			interval = strings.ToLower(strings.TrimSpace(iv))
		}
	}
	return plan, interval
}

// queueServiceMail is mail.enqueue for the trial and overdue mails: to the billing
// recipient, a copy to the operator, payload {text, html, lang, reply_to}. Python
// returns None (not counted) when mail is off or there is no recipient, and logs and
// carries on when the insert fails; so does this.
func (r *Runner) queueServiceMail(ctx context.Context, kind, key string, owner int64, lang string, content mail.Content) (bool, error) {
	if !MailEnabled() {
		return false, nil
	}
	to, err := r.invoicer().Recipient(ctx, owner)
	if err != nil {
		return false, err
	}
	to = ubyport.NormaliseEmail(to)
	if to == "" {
		return false, nil
	}
	payload := fmt.Sprintf(`{"text": %s, "html": %s, "lang": %s, "reply_to": %s}`,
		ubyport.PyString(content.Text), ubyport.PyString(content.HTML), ubyport.PyString(lang), ubyport.PyString(OperatorEmail()))
	id, err := ubyport.EnqueueMail(ctx, r.Pool, ubyport.OutboxMail{
		Kind: kind, Key: key, OwnerUserID: &owner, To: to,
		CC: ubyport.NormaliseEmail(OperatorEmail()), Subject: content.Subject, Payload: payload,
	})
	if err != nil {
		slog.Error("billing mail not queued", "kind", kind, "owner_user_id", owner, "error", err)
		return false, nil
	}
	return id > 0, nil
}
