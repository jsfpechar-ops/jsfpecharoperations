# 2157 Report — Channels Hub, Ultra Nav & Live Channex Fix

- Implemented by Haiku 5.5 + verified live against `https://staging.channex.io`.
- Added `/channels` portfolio hub, Ultra sidebar `Channels` link (`nav.channels`), upgraded `/apartments/{id}/channels`, added `HasPMS`-gated `Channels` links on `/apartments` and `/apartments/{id}`.
- Fixed live Channex staging 422 validation error in `go/internal/pms/channex/provision.go` (`CreateRoomType` now sends `occ_children: 0, occ_infants: 0`).
- Live E2E Playwright test provisioned a real Channex staging property + room type + rate plan + one-time iframe token (`staging.channex.io/auth/exchange`), loaded the iframe, and cleaned up the test property (`DELETE 200`).
- Go tests (`layout`, `pmsweb`, `properties`, `channex`, `cmd/ubyhost-web`) and `test_ultra_pages_layout_lint_browser.py` (390/768/1280px) all pass.
