package stayfees

// GET /stay-fees: routes/stay_fees.py stay_fees_list (lines 165-260) with the
// template stay_fees.html. Brief 1581.

import (
	"context"
	"html/template"
	"net/http"
	"strconv"
	"sync"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb/layout"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

// pgFeeStatuses is STAY_FEE_STATUSES: the status filter (value, label key).
var pgFeeStatuses = [][2]string{
	{"attention", "stay_fees.needs_setup"},
	{"waiting", "stay_fees.status.in_progress"},
	{"ready", "stay_fees.status.ready"},
	{"saved", "stay_fees.status.saved"},
}

const pgIssuePeriodRunning = "stay_fees.issue.period_running"

// rowStatus is _row_status.
func pgRowStatus(unset, frozen bool, issues []string) string {
	switch {
	case unset:
		return "attention"
	case frozen:
		return "saved"
	case len(issues) == 1 && issues[0] == pgIssuePeriodRunning:
		return "waiting"
	case len(issues) > 0:
		return "attention"
	}
	return "ready"
}

// pgCopySource is the property a not yet set up one can take its council setup from.
type pgCopySource struct {
	ID                         int64
	Name, Cadence, VS, Account string
	Rate                       int64
	AuthorityName, Databox     string
}

// pgListRow is one entry of `periods` in the template.
type pgListRow struct {
	ID                        int64
	Name, Obec                string
	Unset                     bool
	Status                    string
	Issues                    []string
	Step                      int
	Cadence                   string
	RateCZK                   int
	Liable, Exempt            int
	TotalDisplay              string
	Version                   int
	PeriodLabel               string
	TableLabel                string
	PayTotalCZK               int
	PayTotalDisplay           string
	PayQR                     template.URL
	PayAccount, PayVS         string
	CopyFrom                  *pgCopySource
	ReportURL, PDFURL, SetURL string
}

type pgListData struct {
	EmailsOn      bool
	Filter        pgFilterView
	Rows          []pgListRow
	MonthKey      string
	FeeReturn     string
	HasProperties bool
	FilterActive  bool
	BulkReady     []int64
	BulkSaved     int
	AllUnset      bool
}

// listApartments is the apartment query of the list: live, not archived properties by name.
func (c *call) pgListApartments() ([]apartment, map[int64]*pgCopySource, error) {
	rows, err := c.pool.Query(c.r.Context(),
		`SELECT id, COALESCE(internal_name, ''), COALESCE(addr_obec, ''), stay_fee_rate_czk,
		   COALESCE(stay_fee_cadence, ''), COALESCE(stay_fee_vs, ''), COALESCE(stay_fee_council_account, ''),
		   COALESCE(stay_fee_council_iban, ''), COALESCE(stay_fee_authority_name, ''),
		   COALESCE(stay_fee_authority_databox, '')
		 FROM apartment WHERE owner_user_id = $1 AND archived_at IS NULL AND active = 1
		 ORDER BY internal_name, id`, c.owner)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var list []apartment
	sources := map[int64]*pgCopySource{}
	for rows.Next() {
		var a apartment
		var cadence, vs, account, iban, authority, databox string
		if err := rows.Scan(&a.ID, &a.Name, &a.Obec, &a.Rate, &cadence, &vs, &account, &iban, &authority, &databox); err != nil {
			return nil, nil, err
		}
		if account == "" {
			account = iban
		}
		list = append(list, a)
		sources[a.ID] = &pgCopySource{ID: a.ID, Name: a.Name, Cadence: cadence, VS: vs, Account: account,
			Rate: a.Rate, AuthorityName: authority, Databox: databox}
	}
	return list, sources, rows.Err()
}

func init() {
	pageAdd("GET /stay-fees", func(d deps) http.HandlerFunc { return d.pgListPage })
}

func (d deps) pgListPage(w http.ResponseWriter, r *http.Request) {
	c := d.enter(w, r)
	if c == nil {
		return
	}
	var cancelShell func()
	c.r, cancelShell = layout.PreloadShell(c.r, layout.Env{Pool: c.pool, Getenv: c.getenv, Now: c.at}, c.h)
	defer cancelShell()
	if err := c.pgList(); err != nil {
		c.fail(err)
	}
}

func (c *call) pgList() error {
	ctx := c.r.Context()
	today := pragueDay(c.at)
	def := defaultMonth(today)
	month := pgParseFilter(c.r.URL.Query(), today, def, nil, nil).Month
	keys, err := secure.LoadDataKeys(c.getenv)
	if err != nil {
		return err
	}
	dec := stayfee.FernetDecrypter(keys)

	var (
		apartments   []apartment
		sources      map[int64]*pgCopySource
		errApts      error
		periods      []*stayfee.Period
		errPeriods   error
		emailsOn     bool
		errEmails    error
		settingsHref string
		errSettings  error
		initWG       sync.WaitGroup
	)
	initWG.Add(4)
	go func() {
		defer initWG.Done()
		apartments, sources, errApts = c.pgListApartments()
	}()
	go func() {
		defer initWG.Done()
		periods, errPeriods = c.pgOwnerPeriods(dec, month)
	}()
	go func() {
		defer initWG.Done()
		emailsOn, errEmails = c.pgEmailsEnabled()
	}()
	go func() {
		defer initWG.Done()
		settingsHref, errSettings = c.pgFinanceSettingsHref()
	}()
	initWG.Wait()
	for _, e := range []error{errApts, errPeriods, errEmails, errSettings} {
		if e != nil {
			return e
		}
	}

	ids := make([]int64, len(apartments))
	for i, a := range apartments {
		ids[i] = a.ID
	}
	statusKeys := make([]string, len(pgFeeStatuses))
	for i, s := range pgFeeStatuses {
		statusKeys[i] = s[0]
	}
	view := pgParseFilter(c.r.URL.Query(), today, def, statusKeys, ids)
	month = view.Month
	feeReturn := pgListReturn(c.r.URL.RawQuery)
	monthQ := monthKey(month)
	configured := map[int64]bool{}
	entities := map[int64]*stayfee.Entity{}
	for _, p := range periods {
		configured[p.Apartment.ID] = true
		if eid := p.Apartment.LegalEntityID; eid != 0 {
			entities[eid] = nil
		}
	}
	if len(entities) > 0 {
		entityIDs := make([]int64, 0, len(entities))
		for eid := range entities {
			entityIDs = append(entityIDs, eid)
		}
		var mu sync.Mutex
		var wg sync.WaitGroup
		wctx, cancel := context.WithCancel(ctx)
		defer cancel()
		sem := make(chan struct{}, 4)
		var firstErr error
		for _, eid := range entityIDs {
			eid := eid
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-wctx.Done():
					return
				}
				ent, err := stayfee.LoadEntity(wctx, c.pool, dec, eid, false)
				mu.Lock()
				if err != nil {
					if firstErr == nil {
						firstErr = err
						cancel()
					}
				} else {
					entities[eid] = ent
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
	}

	rows := make([]pgListRow, len(periods))
	if len(periods) > 0 {
		var mu sync.Mutex
		var wg sync.WaitGroup
		wctx, cancel := context.WithCancel(ctx)
		defer cancel()
		sem := make(chan struct{}, 4)
		var firstErr error
		for i, p := range periods {
			i, p := i, p
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-wctx.Done():
					return
				}
				ap := p.Apartment
				group := stayfee.ReportGroup(ap, month, p, "")
				ic := stayfee.IssueContext{Entity: entities[ap.LegalEntityID]}
				if !group.First.IsZero() {
					row, err := stayfee.ForeignOverlap(wctx, c.pool, group.Anchor.ID, group.Cadence, group.First)
					if err != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = err
							cancel()
						}
						mu.Unlock()
						return
					}
					ic.ForeignOverlap = row != nil
				}
				issues := stayfee.ReportIssues(group, today, ic)
				if !p.Frozen && !p.First.IsZero() {
					n, err := stayfee.UnsignedStays(wctx, c.pool, dec, ap.ID, p.First, p.Last, p)
					if err != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = err
							cancel()
						}
						mu.Unlock()
						return
					}
					if n > 0 {
						issues = append(issues, "stay_fees.issue.unsigned")
					}
				}
				row := pgListRow{
					ID: ap.ID, Name: ap.InternalName, Obec: ap.AddrObec, Issues: issues,
					Cadence: p.Cadence, RateCZK: p.RateCZK, Liable: p.LiableNights, Exempt: p.ExemptNights,
					TotalDisplay: stayfee.FormatCZK(p.TotalCZK), Version: p.Version,
					PeriodLabel: pgPeriodLabel(c.lang, group.Cadence, month), TableLabel: pgPeriodLabel(c.lang, p.Cadence, month),
					PayTotalCZK: group.TotalCZK, PayTotalDisplay: stayfee.FormatCZK(group.TotalCZK),
				}
				if p.Frozen {
					if pay := stayfee.PaymentDetails(group); pay != nil {
						var err error
						if row.PayQR, err = pgQrOf(pay.SPAYD); err != nil {
							mu.Lock()
							if firstErr == nil {
								firstErr = err
								cancel()
							}
							mu.Unlock()
							return
						}
						row.PayAccount, row.PayVS = pay.Account, pay.VS
						if row.PayAccount == "" {
							row.PayAccount = pay.IBANDisplay
						}
					}
					row.Step = 2
					if p.PaidAt != "" {
						row.Step = 3
					}
				} else {
					row.Step = 1
				}
				row.Status = pgRowStatus(false, p.Frozen, issues)
				rows[i] = row
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
	}
	for _, a := range apartments {
		if configured[a.ID] {
			continue
		}
		row := pgListRow{ID: a.ID, Name: a.Name, Obec: a.Obec, Unset: true, Status: "attention"}
		for _, cand := range apartments {
			if feeCopySource(a, cand) {
				row.CopyFrom = sources[cand.ID]
				break
			}
		}
		rows = append(rows, row)
	}
	kept := rows[:0]
	for _, row := range rows {
		if (view.ApartmentID == 0 || row.ID == view.ApartmentID) && (view.Status == "" || row.Status == view.Status) {
			kept = append(kept, row)
		}
	}
	rows = kept
	pgSortByName(rows, func(r pgListRow) string { return r.Name }, func(r pgListRow) int64 { return r.ID })

	data := pgListData{
		Filter:   pgFilterContext(c.lang, view, "/stay-fees", today, apartments, pgFeeStatuses),
		MonthKey: monthQ, FeeReturn: feeReturn, HasProperties: len(apartments) > 0,
		FilterActive: month != def || view.ApartmentID != 0 || view.Status != "",
		AllUnset:     true,
	}
	for i := range rows {
		row := &rows[i]
		idq := strconv.FormatInt(row.ID, 10)
		row.SetURL = pgFeeSettingsURL(row.ID, feeReturn)
		row.ReportURL = "/stay-fees/" + idq + "?month=" + monthQ
		row.PDFURL = "/stay-fees/" + idq + "/pdf?month=" + monthQ
		if row.Unset {
			continue
		}
		data.AllUnset = false
		switch row.Status {
		case "ready":
			data.BulkReady = append(data.BulkReady, row.ID)
		case "saved":
			data.BulkSaved++
		}
	}
	data.Rows = rows
	data.EmailsOn = emailsOn
	page := layout.Page{Title: pageT(c.lang, "stay_fees.title"), Nav: "stay_fees", Section: "stay_fees",
		FinanceSettingsHref: settingsHref, BodyKind: "list", V2: true, HowKey: "stay_fees", TurboCache: "cache"}
	return c.pgRender(page, "stay_fees", data)
}

// emailsEnabled is stay_fee_auto.emails_enabled for the workspace owner.
func (c *call) pgEmailsEnabled() (bool, error) {
	var optOut int64
	err := c.pool.QueryRow(c.r.Context(), `SELECT COALESCE(stay_fee_emails_opt_out, 0) FROM user_account WHERE id = $1`,
		c.owner).Scan(&optOut)
	if err != nil {
		if pgIsNoRows(err) {
			return false, nil
		}
		return false, err
	}
	return optOut == 0, nil
}
