package inbox

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/statemachine"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/ai"
)

const ownerID int64 = 7

// draftID is the leon draft message of thread 1 in fixtureStore.
const draftID int64 = 2

var fixedNow = time.Date(2026, 12, 8, 19, 0, 0, 0, time.UTC)

type guideCall struct {
	owner int64
	apt   *int64
	card  ai.DistillGuideProposal
}

// fakeStore mirrors the PGStore owner scoping and state-machine rules in memory.
type fakeStore struct {
	mu      sync.Mutex
	threads map[int64]Thread
	owners  map[int64]int64
	msgs    map[int64][]Message
	apts    map[int64]int64
	resv    map[int64]int64
	guides  []guideCall
	nextID  int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		threads: map[int64]Thread{}, owners: map[int64]int64{}, msgs: map[int64][]Message{},
		apts: map[int64]int64{5: ownerID, 9: 99}, resv: map[int64]int64{555: ownerID, 900: 99},
	}
}

func (f *fakeStore) ListThreads(_ context.Context, owner int64, filter string) ([]Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Thread
	for id, t := range f.threads {
		if f.owners[id] != owner || (filter == "inquiries" && !t.IsInquiry) || (filter == "needs_me" && !t.NeedsHost) {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (f *fakeStore) GetThread(_ context.Context, owner, id int64) (Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if !ok || f.owners[id] != owner {
		return Thread{}, ErrThreadNotFound
	}
	return t, nil
}

func (f *fakeStore) ListMessages(_ context.Context, owner, id int64) ([]Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owners[id] != owner {
		return nil, nil
	}
	return append([]Message(nil), f.msgs[id]...), nil
}

// LinkThreadToBooking refuses a foreign thread, an already linked thread, and a
// reservation the owner does not hold, as the SQL EXISTS clause does.
func (f *fakeStore) LinkThreadToBooking(_ context.Context, owner, id, reservationID int64, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if !ok || f.owners[id] != owner || t.ReservationID != nil || f.resv[reservationID] != owner {
		return false, nil
	}
	t.ReservationID = &reservationID
	t.IsInquiry = false
	f.threads[id] = t
	return true, nil
}

func (f *fakeStore) TransitionMessageState(_ context.Context, owner, msgID int64, from, to, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for tid, list := range f.msgs {
		for i := range list {
			if list[i].ID == msgID && f.owners[tid] == owner && list[i].State == from && statemachine.Allowed("inbox_message.state", from, to) {
				list[i].State = to
				return true, nil
			}
		}
	}
	return false, nil
}

func (f *fakeStore) InsertDraft(_ context.Context, owner, threadID int64, body, kind, sources, _ string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.owners[threadID] != owner {
		return 0, ErrThreadNotFound
	}
	f.nextID++
	f.msgs[threadID] = append(f.msgs[threadID], Message{ID: f.nextID, ThreadID: threadID, Sender: "leon",
		Body: body, State: "draft", LeonKind: kind, SourcesJSON: sources})
	return f.nextID, nil
}

func (f *fakeStore) SaveGuideCard(_ context.Context, owner int64, apt *int64, card ai.DistillGuideProposal, _ string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if apt != nil && f.apts[*apt] != owner {
		return 0, ErrThreadNotFound
	}
	f.guides = append(f.guides, guideCall{owner: owner, apt: apt, card: card})
	return int64(len(f.guides)), nil
}

func (f *fakeStore) addThread(t Thread, owner int64) {
	f.threads[t.ID] = t
	f.owners[t.ID] = owner
}

func (f *fakeStore) addMessage(threadID int64, m Message) {
	f.nextID++
	m.ID = f.nextID
	m.ThreadID = threadID
	f.msgs[threadID] = append(f.msgs[threadID], m)
}

func (f *fakeStore) state(msgID int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, list := range f.msgs {
		for _, m := range list {
			if m.ID == msgID {
				return m.State
			}
		}
	}
	return ""
}

type fakeSender struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (s *fakeSender) SendThreadMessage(_ context.Context, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.err
}

func (s *fakeSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type fakeDrafter struct{ d Draft }

func (f fakeDrafter) Draft(context.Context, int64, Thread, []Message) (Draft, error) {
	return f.d, nil
}

// fixtureStore message IDs: 1 guest "sent", 2 leon draft, 3 leon "sending" (thread 1);
// 4 leon draft in thread 2, which belongs to another owner.
func fixtureStore() *fakeStore {
	st := newFakeStore()
	apt := int64(5)
	st.addThread(Thread{ID: 1, ApartmentID: &apt, Guest: "Eva", Channel: "ABB", IsInquiry: true, NeedsHost: true}, ownerID)
	st.addThread(Thread{ID: 2, Guest: "Other", Channel: "BDC"}, 99)
	st.addThread(Thread{ID: 3, Guest: "Nobody", Channel: "BDC"}, ownerID)
	st.addMessage(1, Message{Sender: "guest", Body: "Hi", State: "sent"})
	st.addMessage(1, Message{Sender: "leon", Body: "Draft text", State: "draft", SourcesJSON: `["c12","javascript:x"]`})
	st.addMessage(1, Message{Sender: "leon", Body: "Sending now", State: "sending"})
	st.addMessage(2, Message{Sender: "leon", Body: "Foreign", State: "draft"})
	return st
}

func host(plan string) *session.Host {
	ws := session.Account{ID: ownerID, Username: "ws@example.com"}
	return &session.Host{Account: session.Account{ID: 1, Username: "host@example.com"}, Workspace: ws,
		WorkspaceBilling: &session.BillingInfo{Loaded: true, Plan: plan, Status: "active"}}
}

func testDeps(st *fakeStore, sender ThreadSender, plan string) InboxDeps {
	return InboxDeps{
		Getenv: func(k string) string {
			return map[string]string{"UBYHOST_PMS_ENABLED": "1", "UBYHOST_ULTRA_ENABLED": "1"}[k]
		},
		Now:   func() time.Time { return fixedNow },
		Login: func(http.ResponseWriter, *http.Request, time.Time) (*session.Host, error) { return host(plan), nil },
		CSRF: func(w http.ResponseWriter, r *http.Request, _ time.Time) bool {
			if r.PostFormValue("_csrf") != "ok" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return false
			}
			return true
		},
		Store:  st,
		Sender: sender,
		Render: func(w http.ResponseWriter, _ *http.Request, _ *session.Host, _ pageData) error {
			w.WriteHeader(http.StatusOK)
			return nil
		},
	}
}
