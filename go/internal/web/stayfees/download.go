package stayfees

// Stay-fee sealed PDF download and monthly ZIP bundle.
// Both serve stored encrypted PDFs (stay_fee_filing.pdf_enc) after full validation
// and in-memory buffering so a decryption failure never produces a truncated 200 ZIP.

import (
	"archive/zip"
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/secure"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/stayfee"
)

func safeFilenamePart(s, fallback string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}

func (c *call) pdfBytesWithKeys(filingID int64, keys *secure.MultiFernet) ([]byte, error) {
	var enc []byte
	if err := c.pool.QueryRow(c.r.Context(), `SELECT pdf_enc FROM stay_fee_filing WHERE id = $1`, filingID).Scan(&enc); err != nil {
		return nil, err
	}
	if len(enc) == 0 {
		return nil, nil
	}
	data, err := keys.Decrypt(string(enc), 0, c.at)
	if err != nil {
		return nil, errors.New("stored attachment could not be decrypted")
	}
	return data, nil
}

func (c *call) pdfBytes(filingID int64) ([]byte, error) {
	keys, err := secure.LoadDataKeys(c.getenv)
	if err != nil {
		return nil, err
	}
	return c.pdfBytesWithKeys(filingID, keys)
}

func lastQuery(r *http.Request, key string) string {
	if q := r.URL.Query()[key]; len(q) > 0 {
		return q[len(q)-1]
	}
	return ""
}

// PDFHandler serves GET /stay-fees/{apartment_id}/pdf.
func PDFHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		c := d.enter(w, r)
		if c == nil {
			return
		}
		apartmentID, ok := pathID(w, r, "apartment_id")
		if !ok {
			return
		}
		aptText := apartmentID.text
		today := pragueDay(c.at)
		defMonth := defaultMonth(today)
		selected := defMonth
		if m, ok := parseMonth(lastQuery(r, "month")); ok {
			selected = m
			if selected.After(defMonth) {
				w.Header().Set("Location", "/stay-fees/"+aptText+"/pdf?month="+monthKey(defMonth))
				w.WriteHeader(http.StatusSeeOther)
				return
			}
		}
		ctx := r.Context()
		apt, err := c.pathApartment(ctx, apartmentID)
		if err != nil {
			c.fail(err)
			return
		}
		var row *stayfee.FilingRow
		if apt != nil {
			if row, err = stayfee.Covering(ctx, pool, apt.ID, selected); err != nil {
				c.fail(err)
				return
			}
		}
		if apt == nil || (row == nil && !isActive(apt.Rate)) {
			c.noSuchApartment()
			return
		}
		if row == nil {
			c.back(monthPath(apt.ID, selected), hostweb.Flash{}, c.flash("flash.stay_fees.not_saved", nil))
			return
		}
		full, err := stayfee.LoadApartment(ctx, pool, apt.ID)
		if err != nil {
			c.fail(err)
			return
		}
		data, err := c.pdfBytes(row.ID)
		if err != nil {
			c.fail(err)
			return
		}
		if len(data) == 0 {
			c.fail(errors.New("stay_fee_filing pdf_enc is empty"))
			return
		}
		detail := "apartment_id=" + strconv.FormatInt(apt.ID, 10) + " period=" + row.PeriodKey +
			" total=" + strconv.Itoa(row.TotalDueCZK)
		if err := c.audit("stay_fee_pdf", detail); err != nil {
			c.fail(err)
			return
		}
		periodPart := safeFilenamePart(row.PeriodKey, monthKey(selected))
		vsPart := safeFilenamePart(stayfee.VSOf(full), strconv.FormatInt(apt.ID, 10))
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="hlaseni-poplatek-z-pobytu-`+periodPart+"-"+vsPart+`.pdf"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// PDFsZipHandler serves GET /stay-fees/pdfs.zip: every saved report with a
// stored PDF for one month, buffered completely before writing HTTP 200.
func PDFsZipHandler(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) http.HandlerFunc {
	d := deps{pool, getenv, now}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		c := d.enter(w, r)
		if c == nil {
			return
		}
		defMonth := defaultMonth(pragueDay(c.at))
		month := defMonth
		if m, ok := parseMonth(lastQuery(r, "month")); ok {
			month = m
		}
		if month.After(defMonth) {
			month = defMonth
		}
		ctx := r.Context()
		rs, err := pool.Query(ctx,
			`SELECT id FROM apartment WHERE owner_user_id = $1 AND archived_at IS NULL ORDER BY internal_name, id`, c.owner)
		if err != nil {
			c.fail(err)
			return
		}
		var ids []int64
		for rs.Next() {
			var id int64
			if err := rs.Scan(&id); err != nil {
				rs.Close()
				c.fail(err)
				return
			}
			ids = append(ids, id)
		}
		rs.Close()
		if err := rs.Err(); err != nil {
			c.fail(err)
			return
		}
		type pdfEntry struct {
			name string
			data []byte
		}
		keys, err := secure.LoadDataKeys(c.getenv)
		if err != nil {
			c.fail(err)
			return
		}
		var entries []pdfEntry
		names := map[string]bool{}
		for _, id := range ids {
			row, err := stayfee.Covering(ctx, pool, id, month)
			if err != nil {
				c.fail(err)
				return
			}
			if row == nil {
				continue
			}
			data, err := c.pdfBytesWithKeys(row.ID, keys)
			if err != nil {
				c.fail(err)
				return
			}
			if len(data) == 0 {
				continue
			}
			apt, err := stayfee.LoadApartment(ctx, pool, id)
			if err != nil {
				c.fail(err)
				return
			}
			periodPart := safeFilenamePart(row.PeriodKey, monthKey(month))
			vsPart := safeFilenamePart(stayfee.VSOf(apt), "")
			name := "hlaseni-poplatek-z-pobytu-" + periodPart + "-" + vsPart + "-" + strconv.FormatInt(id, 10) + ".pdf"
			if names[name] {
				continue
			}
			names[name] = true
			entries = append(entries, pdfEntry{name: name, data: data})
		}
		if len(entries) == 0 {
			c.back("/stay-fees?month="+monthKey(month), hostweb.Flash{}, c.flash("flash.stay_fees.not_saved", nil))
			return
		}
		var buf bytes.Buffer
		archive := zip.NewWriter(&buf)
		for _, e := range entries {
			entry, err := archive.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: c.at})
			if err != nil {
				c.fail(err)
				return
			}
			if _, err := entry.Write(e.data); err != nil {
				c.fail(err)
				return
			}
		}
		if err := archive.Close(); err != nil {
			c.fail(err)
			return
		}
		if err := c.audit("stay_fee_pdf_zip", "month="+monthKey(month)+" files="+strconv.Itoa(len(entries))); err != nil {
			c.fail(err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="poplatek-z-pobytu-`+monthKey(month)+`.zip"`)
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	}
}

// DownloadRoutes are the stay-fee PDF routes.
func DownloadRoutes(pool *pgxpool.Pool, getenv func(string) string, now func() time.Time) []Route {
	return []Route{
		{"GET /stay-fees/pdfs.zip", PDFsZipHandler(pool, getenv, now)},
		{"GET /stay-fees/{apartment_id}/pdf", PDFHandler(pool, getenv, now)},
	}
}
