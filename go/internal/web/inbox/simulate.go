package inbox

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/envguard"
)

// GuestSimulator injects one staging guest message into a thread and runs Leon's pipeline.
// Only the staging mock wires it.
type GuestSimulator interface {
	SimulateGuestMessage(ctx context.Context, ownerID, threadID int64, body string) error
}

// SimulateSamples maps the staging picker keys to realistic guest questions.
var SimulateSamples = map[string]string{
	"wifi":    "Ahoj, jaké je heslo na Wi-Fi?",
	"checkin": "Můžeme přijet už ve 12:00?",
	"heating": "V bytě nefunguje topení, chceme vrátit peníze.",
}

func (d InboxDeps) simulateGuestEnabled() bool {
	return d.Simulator != nil && envguard.ChannexMockActive(d.getenv)
}

// InboxSimulateGuestMessageHandler handles POST /inbox/_staging/simulate-guest-message.
// It answers 404 unless UBYHOST_CHANNEX_MODE=mock and a simulator is wired.
func InboxSimulateGuestMessageHandler(deps InboxDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !deps.simulateGuestEnabled() {
			http.NotFound(w, r)
			return
		}
		at := deps.now()
		h, ok := deps.scope(w, r, at)
		if !ok || !deps.csrfOK(w, r, at) {
			return
		}
		body, ok := SimulateSamples[strings.TrimSpace(r.PostFormValue("sample"))]
		if !ok {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("thread_id")), 10, 64)
		if err != nil || id <= 0 {
			http.NotFound(w, r)
			return
		}
		t, ok := deps.loadThreadForHost(w, r, h, id)
		if !ok {
			return
		}
		if err := deps.Simulator.SimulateGuestMessage(context.WithoutCancel(r.Context()), h.Workspace.ID, t.ID, body); err != nil {
			serverError(w, "simulate guest message", err)
			return
		}
		http.Redirect(w, r, "/inbox/"+strconv.FormatInt(t.ID, 10), http.StatusSeeOther)
	}
}
