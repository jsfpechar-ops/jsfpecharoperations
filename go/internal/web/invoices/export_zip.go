package invoices

// Monthly Accountant Export ZIP: GET /invoices/export.zip?month=YYYY-MM.
// Bundles every issued invoice PDF, ISDOC 6.0.2 XML, and a UTF-8 BOM
// formula-safe CSV summary for the host's accountant. Buffers completely in
// memory before sending HTTP 200.

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

func init() { addRoutes(exportZipRoutes) }

func exportZipRoutes(d deps) []Route {
	return []Route{{"GET /invoices/export.zip", "/invoices/export.zip", d.exportZipHandler}}
}

// csvSafeCell neutralizes spreadsheet formula injection (leading =, +, -, @, tab, CR, LF).
func csvSafeCell(v string) string {
	trimmed := strings.TrimLeft(v, " ")
	if trimmed == "" {
		return v
	}
	switch trimmed[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + v
	}
	return v
}

func buildAccountantCSV(rows []invoiceRow, totals map[int64][2]int64) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel Czech diacritics
	w := csv.NewWriter(&buf)
	w.Comma = ';'
	header := []string{
		"Číslo dokladu", "Druh", "Datum vystavení", "DUZP", "Splatnost", "Uhrazeno",
		"Odběratel", "IČO odběratele", "DIČ odběratele", "Základ (Kč)", "DPH (Kč)", "Celkem (Kč)", "VS",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, inv := range rows {
		bv := totals[inv.ID]
		paid := inv.PaidOn
		if paid == "" && inv.MarkedPaidAt != "" {
			paid = isoDate(inv.MarkedPaidAt)
		}
		rec := []string{
			csvSafeCell(inv.Number),
			csvSafeCell(inv.Kind),
			csvSafeCell(inv.IssueDate),
			csvSafeCell(inv.DUZP),
			csvSafeCell(inv.DueDate),
			csvSafeCell(paid),
			csvSafeCell(inv.BuyerName),
			csvSafeCell(inv.BuyerICO),
			csvSafeCell(inv.BuyerDIC),
			halerDec(bv[0]),
			halerDec(bv[1]),
			halerDec(inv.TotalHaler),
			csvSafeCell(inv.VS),
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func parseExportMonth(raw string, fallback time.Time) time.Time {
	s := strings.TrimSpace(raw)
	if len(s) == 7 && s[4] == '-' {
		if t, err := time.Parse("2006-01", s); err == nil {
			return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		}
	}
	return time.Date(fallback.Year(), fallback.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func (d deps) exportZipHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	c := d.enter(w, r)
	if c == nil {
		return
	}
	ctx := r.Context()
	month := parseExportMonth(queryLast(r.URL.Query(), "month"), pragueDay(c.at))
	first, last := stayfee.PeriodBounds("monthly", month)
	monthStr := month.Format("2006-01")

	rs, err := d.pool.Query(ctx,
		`SELECT `+invoiceColumns+` FROM invoice
		 WHERE owner_user_id IS NOT DISTINCT FROM $1::bigint
		   AND issue_date >= $2 AND issue_date <= $3
		 ORDER BY issue_date ASC, id ASC`,
		ownerArg(c.owner), first.Format("2006-01-02"), last.Format("2006-01-02"))
	if err != nil {
		c.fail(err)
		return
	}
	var invs []invoiceRow
	for rs.Next() {
		inv, err := scanInvoice(rs)
		if err != nil {
			rs.Close()
			c.fail(err)
			return
		}
		invs = append(invs, inv)
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		c.fail(err)
		return
	}
	if len(invs) == 0 {
		c.back("/invoices?month="+monthStr, noFlash, c.flash("invoices.empty_title", nil))
		return
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	totals := make(map[int64][2]int64, len(invs))
	for _, inv := range invs {
		items, err := loadItems(ctx, d.pool, inv.ID)
		if err != nil {
			c.fail(err)
			return
		}
		var sumBase, sumVAT int64
		for _, it := range items {
			if it.Base != nil {
				sumBase += *it.Base
			} else {
				sumBase += it.Gross
			}
			if it.VAT != nil {
				sumVAT += *it.VAT
			}
		}
		totals[inv.ID] = [2]int64{sumBase, sumVAT}

		pdfBlob, err := downloadPDF(ctx, d.pool, inv.ID)
		if err != nil {
			c.fail(err)
			return
		}
		baseName := strings.TrimSuffix(safeInvoiceFilename(inv.Number), ".pdf")
		if err := addZipEntry(zw, "pdf/"+baseName+".pdf", pdfBlob, c.at); err != nil {
			c.fail(err)
			return
		}
		orig, err := loadOrigRef(ctx, d.pool, inv.CorrectsInvoiceID)
		if err != nil {
			c.fail(err)
			return
		}
		isdocBlob, err := BuildISDOC(inv, items, orig)
		if err != nil {
			c.fail(err)
			return
		}
		if err := addZipEntry(zw, "isdoc/"+baseName+".isdoc", isdocBlob, c.at); err != nil {
			c.fail(err)
			return
		}
	}
	csvBlob, err := buildAccountantCSV(invs, totals)
	if err != nil {
		c.fail(err)
		return
	}
	if err := addZipEntry(zw, "prehled-faktur-"+monthStr+".csv", csvBlob, c.at); err != nil {
		c.fail(err)
		return
	}
	if err := zw.Close(); err != nil {
		c.fail(err)
		return
	}
	if err := c.audit("invoices_export_zip", "month="+monthStr+" files="+strconv.Itoa(len(invs))); err != nil {
		c.fail(err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="faktury-`+monthStr+`.zip"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func addZipEntry(zw *zip.Writer, name string, data []byte, at time.Time) error {
	f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: at})
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}
