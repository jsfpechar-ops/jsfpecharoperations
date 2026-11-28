package ai

// POST /apartments/{id}/guide/publish — explicit Turn on / Turn off for the guest guide.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

func init() {
	guideAdd("POST", "/apartments/{id}/guide/publish", (*guideServer).publishPost)
}

// GuidePublished reads apartment.guide_published for guest visibility gates.
func GuidePublished(ctx context.Context, pool *pgxpool.Pool, aptID int64) (bool, error) {
	var pub bool
	err := pool.QueryRow(ctx, `SELECT guide_published FROM apartment WHERE id = $1`, aptID).Scan(&pub)
	return pub, err
}

func (s *guideServer) guidePublished(ctx context.Context, aptID int64) (bool, error) {
	return GuidePublished(ctx, s.pool, aptID)
}

// GuideGuestVisible is true when the host turned the guide on and at least one card is Done.
func GuideGuestVisible(published bool, rows []guideItem) bool {
	if !published {
		return false
	}
	for _, r := range rows {
		if r.State == "done" {
			return true
		}
	}
	return false
}

// GuideGuestVisibleLeon is the LeonItem variant of GuideGuestVisible.
func GuideGuestVisibleLeon(published bool, items []LeonItem) bool {
	if !published {
		return false
	}
	for _, it := range items {
		if it.State == "done" {
			return true
		}
	}
	return false
}

func (s *guideServer) publishPost(w http.ResponseWriter, r *http.Request) {
	q, ok := s.enter(w, r)
	if !ok {
		return
	}
	if _, ok := s.home(w, q); !ok {
		return
	}
	ctx := r.Context()
	action, _ := guideFormValue(r, "action")
	var on bool
	switch action {
	case "on":
		on = true
	case "off":
		on = false
	default:
		q.back(w, q.base(), hostweb.Flash{}, hostweb.Flash{})
		return
	}
	if _, err := s.pool.Exec(ctx, `UPDATE apartment SET guide_published = $1 WHERE id = $2`, on, q.apt); err != nil {
		guideFail(w, err)
		return
	}
	idText := strconv.FormatInt(q.apt, 10)
	auditAction := "guide_publish_off"
	msg := "flash.guest_guide.publish_off"
	if on {
		auditAction = "guide_publish_on"
		var done int
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM guide_item WHERE apartment_id = $1 AND state = 'done'`, q.apt).Scan(&done); err != nil {
			guideFail(w, err)
			return
		}
		if done < 1 {
			msg = "flash.guest_guide.publish_on_waiting"
		} else {
			msg = "flash.guest_guide.publish_on"
		}
	}
	if err := s.audit(ctx, q, auditAction, "apartment="+idText); err != nil {
		guideFail(w, err)
		return
	}
	q.back(w, q.base(), q.flash(msg, nil), hostweb.Flash{})
}
