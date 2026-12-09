package billingweb

import (
	"net/http"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billing"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

// hostUltraTrial serves POST /predplatne/trial: the in-place Core-to-Ultra trial.
// It is offered only with UBYHOST_PMS_ENABLED=1 and UBYHOST_ULTRA_PUBLIC=1.
func (d deps) hostUltraTrial(w http.ResponseWriter, r *http.Request) {
	c := d.enter(w, r, gate{})
	if c == nil {
		return
	}
	if !billingOn(d.getenv) || !billing.PMSEnabled(d.getenv) || !billing.UltraPublicEnabled(d.getenv) {
		c.back("/predplatne", hostweb.Flash{}, c.flash("billing.order.error.state", nil))
		return
	}
	moved, err := billing.StartUltraTrial(c.ctx(), d.pool, c.h.Workspace.ID, c.at)
	if err != nil {
		fail(w, err)
		return
	}
	if !moved {
		c.back("/predplatne", hostweb.Flash{}, c.flash("billing.order.error.state", nil))
		return
	}
	_, end := billing.UltraTrialWindow(c.at)
	c.back("/predplatne", c.flash("billing.ultra_trial.done", map[string]any{"date": fmtDate(end)}), hostweb.Flash{})
}
