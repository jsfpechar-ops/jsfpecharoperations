package inbox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/pms"
)

func TestInboxRefusesSendingEscalationDraftAndMarksAmbiguousFailureUnknownOutcome(t *testing.T) {
	st := newFakeStore()
	st.addThread(Thread{ID: 1, Guest: "Eva", Channel: "ABB", ExternalID: "ext-t1"}, ownerID)
	// Add an ask_host escalation draft — MUST NEVER be sendable — plus a normal answer draft ID 91!
	st.msgs[1] = append(st.msgs[1],
		Message{ID: 90, ThreadID: 1, Sender: "leon", Body: "Internal host escalation summary", State: "draft", LeonKind: "ask_host"},
		Message{ID: 91, ThreadID: 1, Sender: "leon", Body: "Wi-Fi is on the card.", State: "draft", LeonKind: "answer"},
	)
	// Check view hides non-answer escalations from Send form.
	tv := buildThreadView(st.threads[1], st.msgs[1])
	if tv.Draft != nil && tv.Draft.ID == 90 {
		t.Fatal("escalation ask_host draft must not be exposed as sendable Draft")
	}

	// Server-side Send must reject escalation draft ID 90 without calling provider!
	sender := &fakeSender{}
	d := testDeps(st, sender, "ultra")
	form := url.Values{"_csrf": {"ok"}, "message_id": {"90"}}
	req := httptest.NewRequest(http.MethodPost, "/inbox/1/send", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	InboxSendHandler(d).ServeHTTP(rec, req)
	if sender.calls != 0 {
		t.Fatalf("provider called %d times for ask_host escalation, want 0", sender.calls)
	}

	// Ambiguous upstream error on real answer draft ID 91 must mark unknown_outcome (not failed).
	sender.err = errors.Join(pms.ErrUpstream, errors.New("timeout"))
	form2 := url.Values{"_csrf": {"ok"}, "message_id": {"91"}}
	req2 := httptest.NewRequest(http.MethodPost, "/inbox/1/send", strings.NewReader(form2.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.SetPathValue("id", "1")
	rec2 := httptest.NewRecorder()
	InboxSendHandler(d).ServeHTTP(rec2, req2)
	m2, ok := findMessage(st.msgs[1], 91)
	if !ok || m2.State != "unknown_outcome" {
		t.Fatalf("ambiguous send failure state = %q, want unknown_outcome", m2.State)
	}

	// While message 91 is in unknown_outcome, InboxDraftHandler MUST refuse to
	// generate a new draft until the prior send outcome is resolved!
	drafterCalled := false
	d.Drafter = &stubDrafter{called: &drafterCalled}
	req3 := httptest.NewRequest(http.MethodPost, "/inbox/1/draft", strings.NewReader(url.Values{"_csrf": {"ok"}}.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3.SetPathValue("id", "1")
	rec3 := httptest.NewRecorder()
	InboxDraftHandler(d).ServeHTTP(rec3, req3)
	if drafterCalled {
		t.Fatal("InboxDraftHandler generated a new draft while an unresolved unknown_outcome send existed")
	}
}

type stubDrafter struct{ called *bool }

func (s *stubDrafter) Draft(_ context.Context, _ int64, _ Thread, _ []Message) (Draft, error) {
	*s.called = true
	return Draft{Body: "New draft", Kind: "answer"}, nil
}
