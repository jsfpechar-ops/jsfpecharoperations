package pms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

const (
	ariMaxAttempts = 8
	ariFetchLimit  = 200
	ariMaxPasses   = 50
	ariKindAvail   = "availability"
	ariKindRestr   = "restrictions"
)

var ariBackoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// ARIQueue is the narrow store the worker needs. MarkPushing must claim only rows
// still in state pending, in one atomic UPDATE, so a row is never pushed twice.
type ARIQueue interface {
	Pending(ctx context.Context, now time.Time, limit int) ([]ARIOutboxItem, error)
	MarkPushing(ctx context.Context, ids []int64, listedAt time.Time) ([]int64, error)
	MarkSynced(ctx context.Context, ids []int64, at time.Time, verified bool) error
	ReleaseStale(ctx context.Context, ids []int64) ([]int64, error)
	Retry(ctx context.Context, id int64, attempts int, availableAt time.Time, lastError string) error
	Fail(ctx context.Context, id int64, attempts int, lastError string) error
}

// PropertyErrorMarker marks a property map as errored when the provider refuses
// credentials (401/403) so retries pause and the reconnect banner surfaces.
// MarkPropertyMapErrorForOutbox fences the demotion on the outbox row's own
// claimed_reconnect_gen, so a reconnect that landed between ReleaseStale and
// this call does not demote the fresh generation. Returns true when the map
// was demoted; false when a newer reconnect kept it in its current status.
type PropertyErrorMarker interface {
	MarkPropertyMapErrorForOutbox(ctx context.Context, outboxID int64, lastError string, at time.Time) (bool, error)
}

// VerifyingMapStore lists property maps awaiting provider verification and
// promotes one to active.
type VerifyingMapStore interface {
	VerifyingPropertyMaps(ctx context.Context) ([]PropertyMapRecord, error)
	MarkPropertyMapActiveGen(ctx context.Context, ownerID, apartmentID, gen int64, at time.Time) error
	MarkPropertyMapErrorGen(ctx context.Context, ownerID, apartmentID, gen int64, lastError string, at time.Time) (bool, error)
}

// ARIAvailabilityProbe is a real provider read. Only its success proves the
// connection works, so it is the sole path that promotes a verifying map without ARI traffic.
type ARIAvailabilityProbe interface {
	GetAvailability(ctx context.Context, propertyID, dateFrom, dateTo string) ([]AvailabilityUpdate, error)
}

// ExceptionSink records an agent_exception for the owner.
type ExceptionSink interface {
	RaiseException(ctx context.Context, ownerUserID int64, code, severity, detail string) error
}

type ARIPusher interface {
	PushAvailability(ctx context.Context, updates []AvailabilityUpdate) error
	PushRestrictions(ctx context.Context, updates []RestrictionUpdate) error
}

type ARIWorker struct {
	Queue      ARIQueue
	Pusher     ARIPusher
	Exceptions ExceptionSink
	Limiter    *RateLimiter
	Now        func() time.Time
}

// Drain pushes pending ARI rows in FIFO order until nothing more can be sent now.
// A property that hits a retryable error is skipped for the rest of the call, so
// its later rows cannot overtake the row that is backing off.
func (w *ARIWorker) Drain(ctx context.Context) error {
	if err := w.verifyMaps(ctx); err != nil {
		return err
	}
	blocked := map[int64]bool{}
	for pass := 0; pass < ariMaxPasses; pass++ {
		listedAt := w.Now()
		items, err := w.Queue.Pending(ctx, w.Now(), ariFetchLimit)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		progressed := false
		for _, batch := range ariBatches(items) {
			apt := batch[0].ApartmentID
			if blocked[apt] {
				continue
			}
			retry, err := w.pushBatch(ctx, batch, listedAt)
			if err != nil {
				return err
			}
			if retry {
				blocked[apt] = true
				continue
			}
			progressed = true
		}
		if !progressed {
			return nil
		}
	}
	return nil
}

// ariBatches groups consecutive rows with the same apartment and kind. Availability
// and restrictions never share a batch.
func ariBatches(items []ARIOutboxItem) [][]ARIOutboxItem {
	var out [][]ARIOutboxItem
	for i, it := range items {
		if i == 0 || it.ApartmentID != items[i-1].ApartmentID || it.Kind != items[i-1].Kind {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], it)
	}
	return out
}

// verifyMaps promotes each verifying map only after a successful provider read,
// and marks it error on 401/403. Maps in other states are not touched.
func (w *ARIWorker) verifyMaps(ctx context.Context) error {
	store, okStore := w.Queue.(VerifyingMapStore)
	probe, okProbe := w.Pusher.(ARIAvailabilityProbe)
	if !okStore || !okProbe {
		return nil
	}
	maps, err := store.VerifyingPropertyMaps(ctx)
	if err != nil {
		return err
	}
	now := w.Now().UTC()
	from := now.Format(time.DateOnly)
	to := now.AddDate(0, 0, 1).Format(time.DateOnly)
	for _, pm := range maps {
		if err := w.Limiter.Wait(ctx, strconv.FormatInt(pm.ApartmentID, 10)); err != nil {
			return err
		}
		_, err := probe.GetAvailability(ctx, pm.ExternalPropertyID, from, to)
		switch {
		case err == nil:
			if err := store.MarkPropertyMapActiveGen(ctx, pm.OwnerUserID, pm.ApartmentID, pm.ReconnectGen, now); err != nil {
				return err
			}
		case errors.Is(err, ErrForbidden):
			if err := w.markVerifyForbidden(ctx, pm, now); err != nil {
				return err
			}
		default:
			slog.Warn("pms verification probe failed; map stays verifying",
				"apartment_id", pm.ApartmentID, "error_class", ariErrorClass(err))
		}
	}
	return nil
}

func (w *ARIWorker) markVerifyForbidden(ctx context.Context, pm PropertyMapRecord, at time.Time) error {
	if store, ok := w.Queue.(VerifyingMapStore); ok {
		applied, err := store.MarkPropertyMapErrorGen(ctx, pm.OwnerUserID, pm.ApartmentID, pm.ReconnectGen, "provider refused credentials", at)
		if err != nil || !applied {
			return err
		}
	}
	if w.Exceptions == nil {
		return nil
	}
	return w.Exceptions.RaiseException(ctx, pm.OwnerUserID, "pms_channel_reconnect", "critical",
		"provider refused credentials during verification; reconnect channel")
}

// pushBatch returns retry=true when the batch was requeued with backoff.
// listedAt is when the batch was read; a map changed after that is not claimed.
func (w *ARIWorker) pushBatch(ctx context.Context, batch []ARIOutboxItem, listedAt time.Time) (bool, error) {
	ids := make([]int64, 0, len(batch))
	for _, it := range batch {
		ids = append(ids, it.ID)
	}
	claimed, err := w.Queue.MarkPushing(ctx, ids, listedAt)
	if err != nil {
		return false, err
	}
	mine := filterClaimed(batch, claimed)
	if len(mine) == 0 {
		return true, nil
	}
	now := w.Now()
	sent, err := w.send(ctx, mine)
	if err != nil {
		return w.requeue(ctx, mine, now, err)
	}
	return false, w.Queue.MarkSynced(ctx, idsOf(mine), now, sent)
}

// send reports sent=true only when a non-empty update reached the provider. A
// batch that compresses to nothing is a no-op and must not verify a map.
func (w *ARIWorker) send(ctx context.Context, batch []ARIOutboxItem) (bool, error) {
	if err := w.Limiter.Wait(ctx, strconv.FormatInt(batch[0].ApartmentID, 10)); err != nil {
		return false, err
	}
	today := w.Now().UTC().Format(time.DateOnly)
	switch batch[0].Kind {
	case ariKindAvail:
		var in []AvailabilityUpdate
		for _, it := range batch {
			var part []AvailabilityUpdate
			if err := json.Unmarshal([]byte(it.PayloadJSON), &part); err != nil {
				return false, err
			}
			in = append(in, part...)
		}
		for i := range in {
			if in[i].Availability < 0 {
				in[i].Availability = 0
			}
		}
		if out := CompressAvailability(in, today); len(out) > 0 {
			return true, w.Pusher.PushAvailability(ctx, out)
		}
		return false, nil
	case ariKindRestr:
		var in []RestrictionUpdate
		for _, it := range batch {
			var part []RestrictionUpdate
			if err := json.Unmarshal([]byte(it.PayloadJSON), &part); err != nil {
				return false, err
			}
			in = append(in, part...)
		}
		if out := CompressRestrictions(in, today); len(out) > 0 {
			return true, w.Pusher.PushRestrictions(ctx, out)
		}
		return false, nil
	default:
		return false, fmt.Errorf("pms: unknown ari kind %q", batch[0].Kind)
	}
}

// requeue returns true if any row went back to pending. Rows that reach
// ariMaxAttempts become failed and raise pms_ari_failed.
func (w *ARIWorker) requeue(ctx context.Context, rows []ARIOutboxItem, now time.Time, cause error) (bool, error) {
	class := ariErrorClass(cause)
	released, err := w.Queue.ReleaseStale(ctx, idsOf(rows))
	if err != nil {
		return false, err
	}
	if len(released) > 0 {
		slog.Info("ari push from an older reconnect generation released", "apartment_id", rows[0].ApartmentID, "rows", len(released))
		rows = withoutIDs(rows, released)
		if len(rows) == 0 {
			return true, nil
		}
	}
	if errors.Is(cause, ErrForbidden) {
		demoted := true
		if marker, ok := w.Queue.(PropertyErrorMarker); ok {
			applied, err := marker.MarkPropertyMapErrorForOutbox(ctx, rows[0].ID, "provider refused credentials", now)
			if err != nil {
				return false, err
			}
			demoted = applied
		}
		for _, it := range rows {
			if err := w.Queue.Retry(ctx, it.ID, it.Attempts, now, class); err != nil {
				return false, err
			}
		}
		if demoted && w.Exceptions != nil {
			if err := w.Exceptions.RaiseException(ctx, rows[0].OwnerUserID, "pms_channel_reconnect", "critical",
				"provider refused credentials during ARI sync; reconnect channel"); err != nil {
				return false, err
			}
		}
		if demoted {
			slog.Warn("ari push forbidden; marked property for reconnect", "apartment_id", rows[0].ApartmentID, "kind", rows[0].Kind)
		} else {
			slog.Info("ari push forbidden from an older reconnect generation; demotion skipped", "apartment_id", rows[0].ApartmentID, "kind", rows[0].Kind)
		}
		return true, nil
	}
	retry := false
	for _, it := range rows {
		attempts := it.Attempts + 1
		if attempts >= ariMaxAttempts {
			if err := w.Queue.Fail(ctx, it.ID, attempts, class); err != nil {
				return retry, err
			}
			if err := w.Exceptions.RaiseException(ctx, it.OwnerUserID, "pms_ari_failed", "critical",
				"ari push failed after 8 attempts: "+class); err != nil {
				return retry, err
			}
			continue
		}
		retry = true
		if err := w.Queue.Retry(ctx, it.ID, attempts, now.Add(ariDelay(attempts)), class); err != nil {
			return retry, err
		}
	}
	slog.Warn("ari push failed", "apartment_id", rows[0].ApartmentID, "kind", rows[0].Kind,
		"error_class", class, "rows", len(rows))
	return retry, nil
}

func withoutIDs(rows []ARIOutboxItem, drop []int64) []ARIOutboxItem {
	gone := make(map[int64]bool, len(drop))
	for _, id := range drop {
		gone[id] = true
	}
	var out []ARIOutboxItem
	for _, it := range rows {
		if !gone[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

func ariDelay(attempts int) time.Duration {
	i := attempts - 1
	if i >= len(ariBackoff) {
		i = len(ariBackoff) - 1
	}
	return ariBackoff[i]
}

func ariErrorClass(err error) string {
	switch {
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrUpstream):
		return "upstream"
	default:
		return "push_failed"
	}
}

func filterClaimed(batch []ARIOutboxItem, claimed []int64) []ARIOutboxItem {
	set := make(map[int64]bool, len(claimed))
	for _, id := range claimed {
		set[id] = true
	}
	var out []ARIOutboxItem
	for _, it := range batch {
		if set[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

func idsOf(rows []ARIOutboxItem) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, it := range rows {
		ids = append(ids, it.ID)
	}
	return ids
}
