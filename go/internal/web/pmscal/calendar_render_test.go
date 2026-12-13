package pmscal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
)

func renderCalendarHTML(t *testing.T, query string) string {
	t.Helper()
	deps, _ := newTestDeps("ultra", connectedStore(), true)
	deps.Render = func(w http.ResponseWriter, r *http.Request, _ *session.Host, data calendarPageData, status int) error {
		w.WriteHeader(status)
		return layout.RenderPinnedCSRF(w, r, layout.Env{Getenv: ultraEnv, Now: fixedNow}, nil, layout.Page{}, calendarTemplates, "calendar", data)
	}
	rec := httptest.NewRecorder()
	CalendarPageHandler(deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar?"+query, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status %d body %q", query, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func TestCalendarTemplateRendersProductionLookForEveryView(t *testing.T) {
	cases := []struct {
		query string
		want  []string
		deny  []string
	}{
		{
			query: "apartment_id=1&view=month&month=2026-12",
			want:  []string{`class="dashboard-calendar pmscal-cal"`, `class="cal-segment cal-view-segment"`, `class="cal-segment cal-scale-segment"`, `class="cal-body"`, `class="cal-weekdays"`, `class="cal-day-number"`, `data-pmscal-grid`, `value="year"`},
			deny:  []string{"pmscal-pill", "pmscal-mstay", "pmscal-mcell-num", "pmscal-mgrid"},
		},
		{
			query: "apartment_id=1&view=week&start=2026-12-10",
			want:  []string{`class="cal-body"`, `class="cal-week-days"`, `value="week" aria-pressed="true"`},
			deny:  []string{"pmscal-mstay"},
		},
		{
			query: "apartment_id=1&view=year&year=2026",
			want:  []string{`class="cal-year-grid"`, `class="cal-mini"`, `class="cal-mini-grid"`, `value="year" aria-pressed="true"`},
			deny:  []string{"pmscal-pill", "pmscal-mgrid"},
		},
		{
			query: "apartment_id=1&view=gantt&days=365&start=2026-01-01",
			want:  []string{`class="cal-segment cal-window-segment"`, `name="days" value="365"`, `class="cal-gantt-scroll"`, `class="pmscal-row pmscal-row-head"`, `class="pmscal-cell`},
			deny:  []string{"pmscal-cells", "cal-gantt-header"},
		},
	}
	for _, c := range cases {
		html := renderCalendarHTML(t, c.query)
		for _, w := range c.want {
			if !strings.Contains(html, w) {
				t.Errorf("%s: missing %q", c.query, w)
			}
		}
		for _, d := range c.deny {
			if strings.Contains(html, d) {
				t.Errorf("%s: retired markup %q present", c.query, d)
			}
		}
	}
}

func TestCalendarStaysRenderAsContinuingProductionPills(t *testing.T) {
	bars := []TimelineBar{{ReservationID: 7, ApartmentID: 1, Channel: "BDC", Summary: "Anna", DateFrom: "2026-12-08", DateTo: "2026-12-11"}}
	deps, _ := newTestDeps("ultra", connectedStore(), true)
	deps.Store = timelineFakeStore{fakeStore: deps.Store.(*fakeStore), bars: bars}
	deps.Render = func(w http.ResponseWriter, r *http.Request, _ *session.Host, data calendarPageData, status int) error {
		w.WriteHeader(status)
		return layout.RenderPinnedCSRF(w, r, layout.Env{Getenv: ultraEnv, Now: fixedNow}, nil, layout.Page{}, calendarTemplates, "calendar", data)
	}
	rec := httptest.NewRecorder()
	CalendarPageHandler(deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/calendar?apartment_id=1&month=2026-12", nil))
	html := rec.Body.String()
	if !strings.Contains(html, `class="cal-event continues-end" data-cal-color="blue"`) {
		t.Fatalf("first night of the stay must square off its right edge only")
	}
	if !strings.Contains(html, `class="cal-event continues-start continues-end" data-cal-color="blue"`) {
		t.Fatalf("middle night of the stay must square off both edges")
	}
	if !strings.Contains(html, `<span>Anna</span>`) {
		t.Fatalf("guest label missing on the first night")
	}
}

type timelineFakeStore struct {
	*fakeStore
	bars []TimelineBar
}

func (f timelineFakeStore) LoadTimelineBars(context.Context, int64, string, string) ([]TimelineBar, error) {
	return f.bars, nil
}
