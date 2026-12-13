package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/guideimport"
)

func listingLookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func listingImportWith(env map[string]string, mockStaging bool) GuideListingImport {
	return NewGuideListingImport(nil, func(k string) string { return env[k] }, listingLookup(env), time.Now, mockStaging)
}

func TestGuideListingImportModePrecedence(t *testing.T) {
	cases := []struct {
		name        string
		env         map[string]string
		mockStaging bool
		want        ListingImportMode
	}{
		{"token set", map[string]string{"UBYHOST_APIFY_TOKEN": "apify-test"}, false, ListingImportApify},
		{"token wins over mock", map[string]string{"UBYHOST_APIFY_TOKEN": "apify-test"}, true, ListingImportApify},
		{"blank token is unset", map[string]string{"UBYHOST_APIFY_TOKEN": "   "}, true, ListingImportMock},
		{"mock without token", map[string]string{}, true, ListingImportMock},
		{"neither", map[string]string{}, false, ListingImportOff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := listingImportWith(tc.env, tc.mockStaging).Mode(); got != tc.want {
				t.Fatalf("mode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGuideListingImportOffNeverTouchesThePool(t *testing.T) {
	g := listingImportWith(map[string]string{}, false)
	_, err := g.Request(context.Background(), 1, 2, "https://www.airbnb.com/rooms/1", time.Now())
	if !errors.Is(err, ErrListingImportOff) {
		t.Fatalf("err = %v, want ErrListingImportOff", err)
	}
}

func TestGuideListingImportRefusesBadLinkBeforeTouchingThePool(t *testing.T) {
	g := listingImportWith(map[string]string{}, true)
	for _, raw := range []string{"", "https://example.com/listing", "http://www.airbnb.com/rooms/1", "https://www.booking.com/searchresults.html"} {
		if _, err := g.Request(context.Background(), 1, 2, raw, time.Now()); !errors.Is(err, ErrListingImportLink) {
			t.Errorf("%q: err = %v, want ErrListingImportLink", raw, err)
		}
	}
	g = listingImportWith(map[string]string{"UBYHOST_APIFY_TOKEN": "apify-test"}, false)
	if _, err := g.Request(context.Background(), 1, 2, "https://example.com/listing", time.Now()); !errors.Is(err, ErrListingImportLink) {
		t.Fatalf("apify mode: err = %v, want ErrListingImportLink", err)
	}
}

func TestListingImportErrorMapping(t *testing.T) {
	cases := []struct {
		key  string
		want error
	}{
		{"flash.error.guide_import_off", ErrListingImportOff},
		{"flash.error.guide_import_busy", ErrListingImportBusy},
		{guideLinkErr, ErrListingImportLink},
		{"flash.error.guide_import_booking_path", ErrListingImportLink},
		{"flash.error.guide_import_airbnb_path", ErrListingImportLink},
		{"flash.error.guide_import_limit", ErrListingImportRefused},
		{"flash.error.guide_import_budget", ErrListingImportRefused},
		{"flash.error.guide_import_same", ErrListingImportRefused},
	}
	for _, tc := range cases {
		if got := listingImportError(guideErr(tc.key)); !errors.Is(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.key, got, tc.want)
		}
	}
	plain := errors.New("db down")
	if got := listingImportError(plain); errors.Is(got, ErrListingImportRefused) || !errors.Is(got, plain) {
		t.Errorf("plain error must pass through unchanged, got %v", got)
	}
	wrapped := fmt.Errorf("outer: %w", guideErr("flash.error.guide_import_busy"))
	if got := listingImportError(wrapped); !errors.Is(got, ErrListingImportBusy) {
		t.Errorf("wrapped guide error lost its key: %v", got)
	}
}

func TestGuideKindTitleIsCzech(t *testing.T) {
	if got := GuideKindTitle("wifi", "cs"); got != "Wi-Fi" {
		t.Errorf("wifi title = %q, want Wi-Fi", got)
	}
	if got := GuideKindTitle("parking", "cs"); got != "Parkování" {
		t.Errorf("parking title = %q, want Parkování", got)
	}
}

func TestEveryImportTopicIsAGuideTopic(t *testing.T) {
	known := map[string]bool{}
	for _, topic := range GuideTopics() {
		known[topic] = true
	}
	for _, k := range guideimport.Kinds {
		if !known[k.Topic] {
			t.Errorf("import kind %q uses topic %q, which is not a guide topic", k.Kind, k.Topic)
		}
	}
}
