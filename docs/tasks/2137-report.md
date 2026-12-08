# 2137 report: Ultra Today command center (builder layer)

Status: review. Branch `cursor/pms-whitelabel-nextpax-plan-074c`. Not pushed.

## Files changed

| Path | Change | Lines |
|---|---|---|
| `go/internal/web/hostweb/ultra_today.go` | new: tiles, priority, queue merge, `BuildUltraToday`, store interface | 168 |
| `go/internal/web/hostweb/ultra_today_pg.go` | new: `PGUltraTodayStore` (3 owner-scoped queries) | 113 |
| `go/internal/web/hostweb/ultra_today_i18n.json` | new: CS and EN keys, zero dashes | n/a |
| `go/internal/web/hostweb/ultra_today_test.go` | new: 7 tests | 195 |
| `docs/tasks/2137-report.md` | new: this report | n/a |

Not touched: `dashboard.go`, `dashboard.tmpl`, `i18n.json`, `testdata/dashboard_golden.json`.

## Deviations

1. **Wiring is deferred.** `dashboard.go` (409 lines) is above the 350-line edit limit. The 3-line `BuildUltraToday` call and the `.HasPMS` template block await a full-read edit in a follow-up brief.
2. **Store split into `ultra_today_pg.go`.** It keeps each Go file under 240 lines.
3. **`LoadUltraToday` is replaced** by the narrow `UltraTodayStore` interface plus `BuildUltraToday`.
4. **Tone mapping (interpretation).** Needs reply is `coral` when above 0. Police due is `action` when above 0. Channel alerts is `ok` at 0 and `warn` above 0. Arriving today has no tone.
5. **Channel alerts** count is open `pms_*` exceptions plus `pms_property_map` rows with status `error`.
6. **Hrefs are assumed.** Thread links use `/inbox/{id}`, which is verified in the router. The tile hrefs are unverified guesses.

## Command tails (§6)

- `go test -race -count=1 ./internal/web/hostweb/...`: `ok ... hostweb 1.281s`. Existing golden tests unchanged and green.
- `go test -race -v -run Ultra`: 7 of 7 PASS.
- `go vet ./internal/web/hostweb/...`: exit 0.
- `gofmt -l ultra_today*.go`: no output.
- `python3 scripts/context_lint.py`: `context lint: OK`. WARN lines are pre-existing brief-overlap notices.

## §7 acceptance

- [x] Existing hostweb tests green, including the golden test. Not modified.
- [ ] Ultra dashboard shows 4 tiles and a unified queue on the page. Builder is done. Page wiring is deferred (deviation 1).
- [x] Cross-tenant isolation verified by fake store, and `owner_user_id = $1` asserted in every query.
- [x] CS/EN parity and zero em dashes in `ultra_today_i18n.json`.
- [x] `-race` clean.

## Next step

Follow-up brief: a full-read edit to `dashboard.go` (add `BuildUltraToday` call) and `dashboard.tmpl` (render `.HasPMS` block), then a browser and 390/768/1280 screenshot gate.
