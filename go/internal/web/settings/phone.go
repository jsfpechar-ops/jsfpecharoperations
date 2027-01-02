package settings

// The phone group of /settings (brief 1704c), the Go twin of the
// `group == 'phone'` block of templates/settings.html: the PWA install row
// (the buttons are driven by static JS). Web push is retired, so the push row
// never renders.

import (
	"context"
	"net/http"
	"time"

	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/session"
	"github.com/jsfpechar-ops/jsfpecharoperations/go/internal/web/auth/authpage"
)

// PushDevice is one row of push.devices_for: the id, the coarse device name
// ("" shows push.device_unknown) and the stored UTC creation stamp.
type PushDevice struct {
	ID        int64
	Device    string
	CreatedAt string
}

// PhoneData is the context of the phone group.
type PhoneData struct {
	PasskeysAvailable bool   // passkeys.available(): the iOS passkey hint
	PushAvailable     bool   // _push_available: web push on and no admin preview
	PushKey           string // push.public_key(), only when PushAvailable
	Devices           []PushDevice
}

// loadPhone builds PhoneData with the install row only; push is off.
func loadPhone(ctx context.Context, d deps, h *session.Host, _ *http.Request, _ time.Time, p *pageData) error {
	p.Phone = &PhoneData{PasskeysAvailable: authpage.PasskeysAvailable(d.getenv)}
	return nil
}
