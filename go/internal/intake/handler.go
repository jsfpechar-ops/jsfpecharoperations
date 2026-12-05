package intake

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/actions"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/telemetry"
)

const (
	intakeSecretEnv    = "UBYHOST_INTAKE_SECRET"
	intakeSigHeader    = "X-UbyHost-Intake-Signature"
	intakeSecretHeader = "X-UbyHost-Intake-Secret"
	intakeMaxBodyBytes = 256 << 10
)

// HandlerDeps are the collaborators of BookingEmailHandler. Idempotency
// defaults to actions.PGIdempotencyStore on Pool when nil.
type HandlerDeps struct {
	Pool        *pgxpool.Pool
	Getenv      func(string) string
	Now         func() time.Time
	Idempotency actions.IdempotencyStore
}

// BookingEmailRequest is the JSON body a forwarder posts for one booking email.
type BookingEmailRequest struct {
	OwnerUserID int64  `json:"owner_user_id"`
	ApartmentID int64  `json:"apartment_id,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	Subject     string `json:"subject"`
	Body        string `json:"body"`
}

// BookingEmailResponse is the JSON answer for an accepted booking email.
type BookingEmailResponse struct {
	OK            bool          `json:"ok"`
	Replayed      bool          `json:"replayed"`
	ReservationID int64         `json:"reservation_id"`
	ApartmentID   int64         `json:"apartment_id"`
	Parsed        ParsedBooking `json:"parsed"`
}

type bookingStay struct {
	ReservationID int64 `json:"reservation_id"`
	ApartmentID   int64 `json:"apartment_id"`
}

// VerifyAuth checks the HMAC-SHA256 signature of rawBody when sigHeader carries
// a "sha256=" digest, otherwise the shared secret in secretHeader. Both
// comparisons run in constant time.
func VerifyAuth(secret string, rawBody []byte, sigHeader, secretHeader string) bool {
	if strings.HasPrefix(sigHeader, "sha256=") {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(rawBody)
		want := hex.EncodeToString(mac.Sum(nil))
		got := strings.TrimPrefix(sigHeader, "sha256=")
		return hmac.Equal([]byte(want), []byte(got))
	}
	if secretHeader != "" {
		return subtle.ConstantTimeCompare([]byte(secretHeader), []byte(secret)) == 1
	}
	return false
}

// BookingEmailHandler serves POST /intake/booking-email. It answers 404 while
// UBYHOST_INTAKE_SECRET is unset, so the route stays dormant until configured.
func BookingEmailHandler(deps HandlerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret := ""
		if deps.Getenv != nil {
			secret = strings.TrimSpace(deps.Getenv(intakeSecretEnv))
		}
		if secret == "" {
			http.NotFound(w, r)
			return
		}

		rawBody, err := io.ReadAll(io.LimitReader(r.Body, intakeMaxBodyBytes+1))
		if err != nil {
			writeIntakeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}
		if len(rawBody) > intakeMaxBodyBytes {
			writeIntakeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "payload_too_large"})
			return
		}
		if !VerifyAuth(secret, rawBody, r.Header.Get(intakeSigHeader), r.Header.Get(intakeSecretHeader)) {
			slog.Warn("intake_booking_email_unauthenticated")
			writeIntakeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}

		var req BookingEmailRequest
		if err := json.Unmarshal(rawBody, &req); err != nil || req.OwnerUserID <= 0 ||
			strings.TrimSpace(req.Subject+req.Body) == "" {
			writeIntakeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
			return
		}

		now := time.Now
		if deps.Now != nil {
			now = deps.Now
		}
		at := now()
		parsed := ParseBookingEmail(req.Subject+"\n"+req.Body, at)
		if parsed.CheckIn == "" || parsed.CheckOut == "" || parsed.Nights <= 0 {
			writeIntakeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error":          "unparseable_booking",
				"missing_fields": parsed.MissingFields,
			})
			return
		}
		if deps.Pool == nil {
			writeIntakeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal"})
			return
		}

		ctx := r.Context()
		aptID, status, err := resolveIntakeApartment(ctx, deps.Pool, req, parsed)
		if err != nil {
			slog.Error("intake_booking_email_apartment_lookup_failed", "owner_id", req.OwnerUserID)
			writeIntakeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal"})
			return
		}
		if status != 0 {
			writeIntakeJSON(w, status, map[string]any{"error": intakeResolveError(status)})
			return
		}

		idemKey := intakeIdempotencyKey(req, aptID, parsed)
		store := deps.Idempotency
		if store == nil {
			store = actions.PGIdempotencyStore{Pool: deps.Pool}
		}
		actor := actions.Actor{Type: "email_intake", OwnerUserID: req.OwnerUserID}

		res, replayed, err := actions.RunIdempotent(ctx, store, actor, "intake.booking_email", idemKey, 0, at,
			func(ctx context.Context) (bookingStay, error) {
				return insertIntakeStay(ctx, deps.Pool, req.OwnerUserID, aptID, idemKey, parsed, at)
			})
		if err != nil {
			slog.Error("intake_booking_email_failed", "owner_id", req.OwnerUserID)
			writeIntakeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal"})
			return
		}

		slog.Info("intake_booking_email_processed",
			"owner_id", req.OwnerUserID,
			"apartment_id", res.ApartmentID,
			"reservation_id", res.ReservationID,
			"channel", parsed.Channel,
			"replayed", replayed,
		)

		code := http.StatusCreated
		if replayed {
			code = http.StatusOK
		}
		writeIntakeJSON(w, code, BookingEmailResponse{
			OK:            true,
			Replayed:      replayed,
			ReservationID: res.ReservationID,
			ApartmentID:   res.ApartmentID,
			Parsed:        parsed,
		})
	}
}

// resolveIntakeApartment returns the apartment id, or a non-zero HTTP status
// when the apartment cannot be resolved.
func resolveIntakeApartment(ctx context.Context, pool *pgxpool.Pool, req BookingEmailRequest, parsed ParsedBooking) (int64, int, error) {
	if req.ApartmentID > 0 {
		var id int64
		err := pool.QueryRow(ctx,
			`SELECT id FROM apartment WHERE id = $1 AND owner_user_id = $2 AND archived_at IS NULL`,
			req.ApartmentID, req.OwnerUserID,
		).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, http.StatusNotFound, nil
		}
		if err != nil {
			return 0, 0, err
		}
		return id, 0, nil
	}

	rows, err := pool.Query(ctx,
		`SELECT id, COALESCE(internal_name,'') FROM apartment WHERE owner_user_id = $1 AND archived_at IS NULL ORDER BY id ASC LIMIT 50`,
		req.OwnerUserID,
	)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	type candidate struct {
		id   int64
		name string
	}
	var apts []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.name); err != nil {
			return 0, 0, err
		}
		apts = append(apts, c)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	hint := strings.ToLower(strings.TrimSpace(parsed.PropertyHint))
	if hint != "" {
		for _, c := range apts {
			if strings.Contains(strings.ToLower(c.name), hint) {
				return c.id, 0, nil
			}
		}
	}
	if len(apts) == 1 {
		return apts[0].id, 0, nil
	}
	return 0, http.StatusUnprocessableEntity, nil
}

func intakeResolveError(status int) string {
	if status == http.StatusNotFound {
		return "apartment_not_found"
	}
	return "property_not_resolved"
}

func intakeIdempotencyKey(req BookingEmailRequest, aptID int64, parsed ParsedBooking) string {
	if mid := strings.TrimSpace(req.MessageID); mid != "" {
		return "msg:" + sha256Hex(mid)[:32]
	}
	return "booking:" + sha256Hex(fmt.Sprintf("%d|%s|%s|%s|%s",
		aptID, parsed.Channel, parsed.ConfirmationCode, parsed.CheckIn, parsed.CheckOut))[:32]
}

func insertIntakeStay(ctx context.Context, pool *pgxpool.Pool, ownerID, aptID int64, idemKey string, parsed ParsedBooking, at time.Time) (bookingStay, error) {
	var guests any
	if parsed.GuestCount > 0 {
		guests = parsed.GuestCount
	}
	stamp := at.UTC().Format("2006-01-02T15:04:05+00:00")
	summary := strings.TrimSpace(parsed.Channel + " " + parsed.ConfirmationCode)
	uid := "intake:" + idemKey[:24]

	var id int64
	err := pool.QueryRow(ctx, `
		INSERT INTO reservation (apartment_id, source, uid, date_from, date_to, summary, declared_guests, status, created_at, updated_at)
		VALUES ($1, 'email_intake', $2, $3, $4, $5, $6, 'active', $7, $7) RETURNING id`,
		aptID, uid, parsed.CheckIn, parsed.CheckOut, summary, guests, stamp,
	).Scan(&id)
	if err != nil {
		return bookingStay{}, err
	}

	aptRef := aptID
	resRef := id
	if _, err := telemetry.RecordStayEvent(ctx, pool, telemetry.StayEvent{
		OwnerUserID:   ownerID,
		ApartmentID:   &aptRef,
		ReservationID: &resRef,
		Stage:         telemetry.StageCreated,
		ActorType:     "email_intake",
		Meta:          map[string]any{"channel": parsed.Channel, "confidence": parsed.Confidence},
		OccurredAt:    at,
	}); err != nil {
		slog.Warn("intake_stay_event_failed", "reservation_id", id)
	}

	return bookingStay{ReservationID: id, ApartmentID: aptID}, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeIntakeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
