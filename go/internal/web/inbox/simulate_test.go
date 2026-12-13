package inbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

type recordingSimulator struct {
	bodies []string
	thread []int64
}

func (r *recordingSimulator) SimulateGuestMessage(_ context.Context, _, threadID int64, body string) error {
	r.bodies = append(r.bodies, body)
	r.thread = append(r.thread, threadID)
	return nil
}

func simulateDeps(mode string, sim GuestSimulator) (InboxDeps, *fakeStore) {
	st := newFakeStore()
	st.threads[7] = Thread{ID: 7, Provider: "channex", ExternalID: "mock-th-prop-1-1"}
	st.owners[7] = ownerID
	deps := testDeps(st, nil, "ultra")
	env := map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1", "UBYHOST_CHANNEX_MODE": mode, "UBYHOST_DEPLOYMENT": "staging"}
	deps.Getenv = func(k string) string { return env[k] }
	deps.Simulator = sim
	return deps, st
}

func postSimulate(deps InboxDeps, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/inbox/_staging/simulate-guest-message", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	InboxSimulateGuestMessageHandler(deps).ServeHTTP(rec, req)
	return rec
}

func validSimulateForm() url.Values {
	return url.Values{"_csrf": {"ok"}, "thread_id": {"7"}, "sample": {"wifi"}}
}

func TestSimulateGuestMessageIs404WhenMockOff(t *testing.T) {
	sim := &recordingSimulator{}
	deps, _ := simulateDeps("", sim)
	rec := postSimulate(deps, validSimulateForm())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404 when UBYHOST_CHANNEX_MODE is off", rec.Code)
	}
	if len(sim.bodies) != 0 {
		t.Fatal("simulator ran while mock mode is off")
	}
}

func TestSimulateGuestMessageIs404WithoutSimulator(t *testing.T) {
	deps, _ := simulateDeps("mock", nil)
	if rec := postSimulate(deps, validSimulateForm()); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404 without a wired simulator", rec.Code)
	}
}

func TestSimulateGuestMessageRejectsBadCSRFAndSample(t *testing.T) {
	sim := &recordingSimulator{}
	deps, _ := simulateDeps("mock", sim)

	noCSRF := validSimulateForm()
	noCSRF.Del("_csrf")
	if rec := postSimulate(deps, noCSRF); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status %d, want 403", rec.Code)
	}

	badSample := validSimulateForm()
	badSample.Set("sample", "<script>")
	if rec := postSimulate(deps, badSample); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown sample status %d, want 400", rec.Code)
	}
	if len(sim.bodies) != 0 {
		t.Fatal("simulator ran for a rejected request")
	}
}

func TestSimulateGuestMessageInjectsSampleInMockMode(t *testing.T) {
	sim := &recordingSimulator{}
	deps, _ := simulateDeps("mock", sim)
	rec := postSimulate(deps, validSimulateForm())
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/inbox/7" {
		t.Fatalf("redirect %q, want /inbox/7", loc)
	}
	if len(sim.bodies) != 1 || sim.bodies[0] != SimulateSamples["wifi"] || sim.thread[0] != 7 {
		t.Fatalf("simulator calls bodies=%v threads=%v", sim.bodies, sim.thread)
	}
}

func TestSimulateGuestMessageUnknownThreadIs404(t *testing.T) {
	sim := &recordingSimulator{}
	deps, _ := simulateDeps("mock", sim)
	form := validSimulateForm()
	form.Set("thread_id", "999")
	if rec := postSimulate(deps, form); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown thread status %d, want 404", rec.Code)
	}
	if len(sim.bodies) != 0 {
		t.Fatal("simulator ran for a thread the host does not own")
	}
}

func TestInboxPageShowsSimulateFlagOnlyInMockMode(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want bool
	}{{"", false}, {"mock", true}} {
		sim := &recordingSimulator{}
		deps, _ := simulateDeps(tc.mode, sim)
		var seen bool
		deps.Render = func(w http.ResponseWriter, _ *http.Request, _ *session.Host, data pageData) error {
			seen = data.SimulateGuest
			w.WriteHeader(http.StatusOK)
			return nil
		}
		req := httptest.NewRequest(http.MethodGet, "/inbox", nil)
		rec := httptest.NewRecorder()
		InboxListHandler(deps).ServeHTTP(rec, req)
		if seen != tc.want {
			t.Fatalf("mode %q: SimulateGuest=%v, want %v", tc.mode, seen, tc.want)
		}
	}
}
