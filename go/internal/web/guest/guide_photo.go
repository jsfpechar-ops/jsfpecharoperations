package guest

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// serveGuidePhoto returns true when a stored guide photo was written.
func (h *GuideHandlers) serveGuidePhoto(w http.ResponseWriter, r *http.Request, aptID int64, level string, itemID, photoID int64) bool {
	cards, err := h.store.GuestGuideCards(r.Context(), aptID, level)
	if err != nil {
		return false
	}
	allowed := false
	for _, g := range cards {
		// Only a written (state == "done") card serves photos; facts-only cards are drafts.
		if g.Card.ID == itemID && g.State == "done" {
			allowed = true
			break
		}
	}
	if !allowed {
		return false
	}
	photo, err := h.lookupPhoto(r, aptID, itemID, photoID)
	if err != nil || photo == "" {
		return false
	}
	f, err := os.Open(photo)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	var head [512]byte
	n, readErr := f.Read(head[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return false
	}
	ctype := http.DetectContentType(head[:n])
	switch ctype {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	hdr := w.Header()
	hdr.Set("Content-Type", ctype)
	hdr.Set("X-Content-Type-Options", "nosniff")
	for k, v := range photoHeaders {
		hdr.Set(k, v)
	}
	http.ServeContent(w, r, filepath.Base(photo), st.ModTime(), f)
	return true
}

func (h *GuideHandlers) lookupPhoto(r *http.Request, aptID, itemID, photoID int64) (string, error) {
	if h.pool != nil {
		var fileName string
		err := h.pool.QueryRow(r.Context(), `SELECT p.file_name
			FROM guide_photo p
			JOIN guide_item i ON i.id = p.item_id
			WHERE i.apartment_id = $1 AND i.id = $2 AND p.id = $3 AND i.state = 'done'`,
			aptID, itemID, photoID).Scan(&fileName)
		if err == nil {
			base := filepath.Base(fileName)
			if fileName != "" && base == fileName && base != "." && base != ".." && !strings.ContainsAny(fileName, "/\\") {
				primary := filepath.Join(guestDataDir(h.getenv), "guide_photos", base)
				if st, statErr := os.Stat(primary); statErr == nil && st.Mode().IsRegular() {
					return primary, nil
				}
			}
			// Do not fall through to legacy path if a DB row existed with a traversal name.
			if fileName != base || strings.ContainsAny(fileName, "/\\") {
				return "", nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	if legacyDir := strings.TrimSpace(h.getenv("UBYHOST_GUIDE_PHOTOS_DIR")); legacyDir != "" {
		legacy := filepath.Join(legacyDir, strconv.FormatInt(aptID, 10), strconv.FormatInt(itemID, 10), strconv.FormatInt(photoID, 10)+".jpg")
		if st, statErr := os.Stat(legacy); statErr == nil && st.Mode().IsRegular() {
			return legacy, nil
		}
	}
	return "", nil
}
