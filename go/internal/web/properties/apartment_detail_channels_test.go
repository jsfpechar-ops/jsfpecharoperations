package properties

import (
	"strings"
	"testing"
)

// TestApartmentDetailHubChannelsAndDoorAccess checks the merged property hub:
// with PMS on, the channels strip item points at the in-page channels card,
// the card is rendered in hub mode, and the door-access item still opens the
// lock sub-page.
func TestApartmentDetailHubChannelsAndDoorAccess(t *testing.T) {
	pool := testPool(t)
	adWorld(t, pool)
	mustExec(t, pool, `INSERT INTO billing_account (owner_user_id, status, plan, billing_interval, addon_ttlock, updated_at)
		VALUES (130001, 'active', 'ultra', 'month', 0, $1)`, stamp0)
	mux := adMux(pool, map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"})

	body := adGet(mux, "/apartments/130201", 130001, 0, "en").Body.String()
	adCheck(t, "hub with channels", body, []string{
		`data-strip="channels" data-state="`,
		`href="#sec-channels"`,
		`<section class="ui-section-card ui-channels prop-channels" id="sec-channels" data-prop-channels>`,
		`data-channels-health`, `data-channels-progress`,
		`href="/apartments/130201/channels"`,
		`action="/apartments/130201/channels/sync"`,
		`data-strip="door" data-state="off"`,
		`href="/apartments/130201?view=settings&amp;section=lock"`,
		`data-hub-row="lock"`,
	}, nil)
	if n := strings.Count(body, `id="sec-channels"`); n != 1 {
		t.Errorf("channels card rendered %d times, want once", n)
	}

	lock := adGet(mux, "/apartments/130201?view=settings&section=lock", 130001, 0, "en").Body.String()
	if strings.Contains(lock, `id="sec-channels"`) {
		t.Error("channels card leaked into the lock sub-page")
	}
	adCheck(t, "lock sub-page", lock, []string{`data-settings-section="lock"`}, nil)
}

// With the PMS runtime on but the Ultra gate dark, an Ultra account gets no
// channels strip item and no channels card, while the rest of the hub stays.
func TestApartmentDetailHubDarkUltraHasNoChannels(t *testing.T) {
	pool := testPool(t)
	adWorld(t, pool)
	mustExec(t, pool, `INSERT INTO billing_account (owner_user_id, status, plan, billing_interval, addon_ttlock, updated_at)
		VALUES (130001, 'active', 'ultra', 'month', 0, $1)`, stamp0)
	mux := adMux(pool, map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_PUBLIC": "1"})
	body := adGet(mux, "/apartments/130201", 130001, 0, "en").Body.String()
	if strings.Contains(body, `data-strip="channels"`) || strings.Contains(body, `id="sec-channels"`) {
		t.Error("channels strip or card rendered with the Ultra gate dark")
	}
	if !strings.Contains(body, `data-strip="door"`) || !strings.Contains(body, `data-hub-row="lock"`) {
		t.Error("door access disappeared from the hub")
	}
}

// Without PMS the channels card and its strip item stay out of the hub.
func TestApartmentDetailHubHasNoChannelsWithoutPMS(t *testing.T) {
	pool := testPool(t)
	adWorld(t, pool)
	mux := adMux(pool, map[string]string{"UBYHOST_PMS_ENABLED": "0"})
	body := adGet(mux, "/apartments/130201", 130001, 0, "en").Body.String()
	if strings.Contains(body, `id="sec-channels"`) || strings.Contains(body, `data-strip="channels"`) {
		t.Error("channels card or strip item rendered without PMS")
	}
}
