package billingweb

// /admin/fakturace storno and the two zip exports (routes/admin_billing.py
// lines 104-143), brief 1559.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/billingjob"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

// stornoRefusals are the ValueError messages billing_invoices.storno and issue raise.
var stornoRefusals = []error{billingjob.ErrNotAnInvoice, billingjob.ErrAlreadyVoided, billingjob.ErrPaid,
	billingjob.ErrWorkspaceDeleted, billingjob.ErrBuyerMissing, billingjob.ErrNoPlan, billingjob.ErrBelowMinimum}

// invoicer returns an Invoicer attributed to the signed-in admin (and
// impersonator_user_id when previewing another workspace, matching db.set_current_actor).
func (c *call) invoicer() *billingjob.Invoicer {
	actorID := c.h.Account.ID
	var imp *int64
	if c.h.Impersonating {
		id := c.h.Account.ID
		imp = &id
	}
	return &billingjob.Invoicer{
		Pool:               c.pool,
		ActorUserID:        &actorID,
		ImpersonatorUserID: imp,
	}
}

// adminStorno serves POST /admin/fakturace/{invoice_id}/storno (billing_admin_storno, lines 104-120).
func (d deps) adminStorno(w http.ResponseWriter, r *http.Request) {
	if !d.csrf(w, r) {
		return
	}
	id, ok := invoiceIDParam(w, r)
	if !ok {
		return
	}
	c := d.login(w, r, gate{admin: true})
	if c == nil {
		return
	}
	reason := strings.TrimSpace(lastForm(r, "reason"))
	if rs := []rune(reason); len(rs) > 200 {
		reason = string(rs[:200])
	}
	if reason == "" {
		c.back(adminPage, hostweb.Flash{}, c.flash("billing.admin.storno.reason_missing", nil))
		return
	}
	// Not mailed: the invoice mail asks for payment. The host sees the storno on /predplatne.
	inv := c.invoicer()
	if _, err := inv.Storno(r.Context(), id, reason, c.today()); err != nil {
		for _, e := range stornoRefusals {
			if errors.Is(err, e) {
				c.back(adminPage, hostweb.Flash{}, c.flash("billing.admin.storno.refused_"+e.Error(), nil))
				return
			}
		}
		fail(w, err)
		return
	}
	c.back(adminPage, c.flash("billing.admin.storno.done", nil), hostweb.Flash{})
}

func startZip(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.WriteHeader(http.StatusOK)
}

// adminExportAll serves GET /admin/fakturace/export-vse (billing_admin_export_all, lines 123-130).
func (d deps) adminExportAll(w http.ResponseWriter, r *http.Request) {
	c := d.enter(w, r, gate{admin: true})
	if c == nil {
		return
	}
	tables, err := exportAllCSVTables(r.Context(), d.pool, c.today())
	if err != nil {
		fail(w, err)
		return
	}
	startZip(w, "ubyhost-billing-all.zip")
	bw := bufio.NewWriter(w)
	if err := writeAllCSVZip(bw, tables); err != nil {
		log.Printf("billing adminExportAll zip failed: %v", err)
		return
	}
	if err := bw.Flush(); err != nil {
		log.Printf("billing adminExportAll flush failed: %v", err)
		return
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
}

// ExportZip is billing_admin.export_zip (lines 103-110): faktury-YYYY-MM.csv and
// one PDF per document, exactly as stored. A document without its stored PDF is an error (a 500).
func ExportZip(r *http.Request, pool DB, month string) ([]byte, error) {
	invs, err := Invoices(r.Context(), pool, month)
	if err != nil {
		return nil, err
	}
	csvRows, err := buildExportCSVRows(invs)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := streamMonthExportZip(r.Context(), pool, month, invs, csvRows, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func streamMonthExportZip(ctx context.Context, pool DB, month string, invs []Invoice, csvRows [][]string, out io.Writer) error {
	zw := zip.NewWriter(out)
	cw, err := zw.Create("faktury-" + month + ".csv")
	if err != nil {
		return err
	}
	if err := writeCSV(cw, CSVHeader, csvRows); err != nil {
		return err
	}
	for _, row := range invs {
		f, err := getInvoiceFile(ctx, pool, row.ID)
		if err != nil {
			return err
		}
		if f == nil {
			return errors.New("platform_invoice_pdf_missing")
		}
		blob, err := f.pdfBytes()
		if err != nil {
			return err
		}
		pw, err := zw.Create("pdf/" + row.Number + ".pdf")
		if err != nil {
			return err
		}
		if _, err := pw.Write(blob); err != nil {
			return err
		}
	}
	return zw.Close()
}

// adminExport serves GET /admin/fakturace/export (billing_admin_export, lines 133-143).
func (d deps) adminExport(w http.ResponseWriter, r *http.Request) {
	c := d.enter(w, r, gate{admin: true})
	if c == nil {
		return
	}
	month := MonthOrCurrent(lastQuery(r, "mesic"), c.today())
	ctx := r.Context()
	invs, err := Invoices(ctx, d.pool, month)
	if err != nil {
		fail(w, err)
		return
	}
	csvRows, err := buildExportCSVRows(invs)
	if err != nil {
		fail(w, err)
		return
	}
	if len(invs) > 0 {
		ids := make([]int64, len(invs))
		for i, row := range invs {
			ids[i] = row.ID
		}
		var missing bool
		err := d.pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM platform_invoice WHERE id = ANY($1) AND (pdf_blob IS NULL OR octet_length(pdf_blob) = 0))`,
			ids,
		).Scan(&missing)
		if err != nil {
			fail(w, err)
			return
		}
		if missing {
			fail(w, errors.New("platform_invoice_pdf_missing"))
			return
		}
	}
	startZip(w, "ubyhost-faktury-"+month+".zip")
	bw := bufio.NewWriter(w)
	if err := streamMonthExportZip(ctx, d.pool, month, invs, csvRows, bw); err != nil {
		log.Printf("billing adminExport zip failed: %v", err)
		return
	}
	if err := bw.Flush(); err != nil {
		log.Printf("billing adminExport flush failed: %v", err)
		return
	}
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
}
