package pmsweb

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/hostweb"
)

const (
	AutopricePresetMaxOccupancy = "max_occupancy"
	AutopricePresetBalanced     = "balanced"
	AutopricePresetMaxRate      = "max_rate"
)

var autopricePresets = []string{AutopricePresetMaxOccupancy, AutopricePresetBalanced, AutopricePresetMaxRate}

var (
	ErrAutopriceNotInteger       = errors.New("autoprice: price must be a whole number of CZK")
	ErrAutopriceFloorNotPositive = errors.New("autoprice: floor must be greater than zero")
	ErrAutopriceOrder            = errors.New("autoprice: prices must satisfy floor <= base <= ceiling")
	ErrAutopricePreset           = errors.New("autoprice: preset must be max_occupancy, balanced or max_rate")
)

// AutopriceConfig is the simple smart-pricing setup for one apartment: one toggle, three CZK bounds, one preset.
type AutopriceConfig struct {
	Enabled    bool
	FloorCZK   int64
	BaseCZK    int64
	CeilingCZK int64
	Preset     string
}

// ValidateAutopriceConfig checks the price order and the preset. It does not check Enabled.
func ValidateAutopriceConfig(c AutopriceConfig) error {
	if c.FloorCZK <= 0 {
		return ErrAutopriceFloorNotPositive
	}
	if c.FloorCZK > c.BaseCZK || c.BaseCZK > c.CeilingCZK {
		return ErrAutopriceOrder
	}
	if !slices.Contains(autopricePresets, c.Preset) {
		return ErrAutopricePreset
	}
	return nil
}

// ParseAutopriceForm reads the POST fields floor_czk, base_czk, ceiling_czk, preset and enabled.
// The config is returned only when it passes ValidateAutopriceConfig.
func ParseAutopriceForm(form url.Values) (AutopriceConfig, error) {
	cfg := AutopriceConfig{
		Enabled: form.Get("enabled") == "1",
		Preset:  strings.TrimSpace(form.Get("preset")),
	}
	prices := []struct {
		field string
		dst   *int64
	}{
		{"floor_czk", &cfg.FloorCZK},
		{"base_czk", &cfg.BaseCZK},
		{"ceiling_czk", &cfg.CeilingCZK},
	}
	for _, p := range prices {
		v, err := strconv.ParseInt(strings.TrimSpace(form.Get(p.field)), 10, 64)
		if err != nil {
			return AutopriceConfig{}, ErrAutopriceNotInteger
		}
		*p.dst = v
	}
	if err := ValidateAutopriceConfig(cfg); err != nil {
		return AutopriceConfig{}, err
	}
	return cfg, nil
}

// autopriceErrorKey maps a validation error to its i18n key.
func autopriceErrorKey(err error) string {
	switch {
	case errors.Is(err, ErrAutopriceNotInteger):
		return "autoprice.err.not_integer"
	case errors.Is(err, ErrAutopriceFloorNotPositive):
		return "autoprice.err.floor_positive"
	case errors.Is(err, ErrAutopriceOrder):
		return "autoprice.err.order"
	default:
		return "autoprice.err.preset"
	}
}

// AutopriceConfigStore saves the config for one apartment owned by ownerUserID.
type AutopriceConfigStore interface {
	SaveAutopriceConfig(ctx context.Context, apartmentID, ownerUserID int64, cfg AutopriceConfig, at time.Time) error
}

// AutopriceConfigDeps reuses the Channels login, plan, apartment, and CSRF checks.
type AutopriceConfigDeps struct {
	Channels ChannelsDeps
	Store    AutopriceConfigStore
}

// AutopriceCardData feeds templates/autoprice_config.tmpl.
type AutopriceCardData struct {
	SavePath string
	Config   AutopriceConfig
	Presets  []string
	Error    string
}

// AutopriceConfigSaveHandler handles POST /apartments/{id}/autoprice. Validation failures return 422
// with the localized message; success redirects back to the channels page.
func AutopriceConfigSaveHandler(deps AutopriceConfigDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := deps.Channels.now()
		sc, ok := deps.Channels.scope(w, r, at)
		if !ok {
			return
		}
		if !deps.Channels.csrfOK(w, r, at) {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		lang := hostweb.Lang(r)
		cfg, err := ParseAutopriceForm(r.PostForm)
		if err != nil {
			http.Error(w, channelsCatalog.T(lang, autopriceErrorKey(err), nil), http.StatusUnprocessableEntity)
			return
		}
		if err := deps.Store.SaveAutopriceConfig(r.Context(), sc.aptID, sc.host.Workspace.ID, cfg, at); err != nil {
			log.Printf("autoprice save: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/apartments/"+strconv.FormatInt(sc.aptID, 10)+"/channels", http.StatusSeeOther)
	}
}
