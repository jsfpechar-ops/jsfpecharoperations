# 2122: Phone logo mark in /menu, favicon cache key, and clearer push copy

Status: review
Depends on: none | Base commit: 534170464 | Branch: cursor/havel-calendar-phone-fixes-e45d
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Display the new UbyHost logo mark (`ubyhost-mark.png?v=20261125-logo`) in the phone `/menu` header, add the `?v=20261125-logo` cache key to the `/favicon.ico` redirect, and sharpen the Web Push notification copy in `cs`, `en`, and `vi`.

## 2. Context

In `go/internal/web/properties/templates/menu.tmpl`:

```html
<div class="mh"><h1 class="big">{{t "nav.menu"}}</h1><a class="me-av" href="/settings" aria-label="{{t "nav.account"}}">{{.Initial}}</a></div>
```

In `go/internal/web/public/utility.go`:

```go
func faviconHandler(d DepsUtility) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/favicon.png", http.StatusTemporaryRedirect)
	}
}
```

In `go/internal/pushsend/i18n.json`, the 4 urgent push kinds (`filing_problem`, `deadline_at_risk`, `door_code`, `cancelled_with_guests`) use placeholders `%(property)s`, `%(date)s`, `%(deadline)s`.

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/properties/templates/menu.tmpl` | edit | Show `<img class="mark" src="/static/ubyhost-mark.png?v=20261125-logo" alt="" width="24" height="24">` beside the `/menu` title |
| `go/internal/web/public/utility.go` | edit | Redirect `/favicon.ico` to `"/static/favicon.png?v=" + pwaIconKey` |
| `go/internal/pushsend/i18n.json` | edit | Make push notification bodies slightly clearer and more actionable in `en`, `cs`, `vi` while preserving exact placeholder names |
| `go/internal/web/public/unit_test.go` / `go/internal/web/public/testdata/utility_golden.json` / `go/internal/pushsend/pushsend_test.go` / `go/internal/web/properties/testdata/pages_golden.json` | edit (if needed) | Update any exact golden assertions affected by the above 3 edits |

## 4. Steps

1. Update `go/internal/web/properties/templates/menu.tmpl` so `.mh` displays the UbyHost logo mark next to the `Menu` heading cleanly (`<div class="mh"><div class="mh-brand"><img class="mark" src="/static/ubyhost-mark.png?v=20261125-logo" alt="" width="24" height="24"><h1 class="big">{{t "nav.menu"}}</h1></div><a class="me-av" ...`). Add minimal inline/CSS alignment only if needed (check if `.mh-brand` needs `display:flex;align-items:center;gap:10px` in `App/app/static/comfy-phone.css` or inline style).
2. Update `faviconHandler` in `go/internal/web/public/utility.go` to redirect to `"/static/favicon.png?v=" + pwaIconKey`.
3. Update `go/internal/pushsend/i18n.json` bodies to be clearer and action-oriented (keeping exact `%(property)s`, `%(date)s`, `%(deadline)s` placeholders):
   - `en`:
     - `filing_problem.body`: `"%(property)s: UbyPort rejected the police report. Open to review and retry."`
     - `deadline_at_risk.body`: `"%(property)s (arrival %(date)s): guests not reported yet. Due %(deadline)s."`
     - `door_code.body`: `"%(property)s (arrival %(date)s): door code still missing. Open to issue or enter one."`
     - `cancelled_with_guests.body`: `"%(property)s (%(date)s): stay cancelled with registered guests; nothing will be reported."`
   - `cs`:
     - `filing_problem.body`: `"%(property)s: UbyPort hlášení nepřijal. Otevřete pro kontrolu a opakování."`
     - `deadline_at_risk.body`: `"%(property)s (příjezd %(date)s): hosté zatím nejsou nahlášeni. Lhůta %(deadline)s."`
     - `door_code.body`: `"%(property)s (příjezd %(date)s): chybí kód ke dveřím. Otevřete pro vydání nebo zadání."`
     - `cancelled_with_guests.body`: `"%(property)s (%(date)s): zrušený pobyt měl registrované hosty, nic se nenahlásí."`
   - `vi`:
     - `filing_problem.body`: `"%(property)s: UbyPort không chấp nhận khai báo. Mở để kiểm tra và gửi lại."`
     - `deadline_at_risk.body`: `"%(property)s (ngày đến %(date)s): khách chưa được khai báo. Hạn chót %(deadline)s."`
     - `door_code.body`: `"%(property)s (ngày đến %(date)s): chưa có mã cửa. Mở để cấp hoặc nhập mã."`
     - `cancelled_with_guests.body`: `"%(property)s (%(date)s): lượt lưu trú bị hủy đã có khách đăng ký, sẽ không khai báo gì."`
4. Run Go tests for `public`, `pushsend`, and `properties`, updating golden files if they assert the exact old strings.

## 5. Do not touch

- Do not touch `sw.js`, `manifest.webmanifest` icon files, or push delivery logic.

## 6. Commands

```bash
cd /agent/repos/jsfpecharoperations/go && go test ./internal/web/public/... ./internal/pushsend/... ./internal/web/properties/... 2>&1 | tail -30
```

## 7. Acceptance

- [ ] `/menu` renders `/static/ubyhost-mark.png?v=20261125-logo`.
- [ ] `/favicon.ico` redirects to `/static/favicon.png?v=20261125-logo`.
- [ ] Push copy in `go/internal/pushsend/i18n.json` is updated across `cs`, `en`, `vi`.
- [ ] Go tests for `public`, `pushsend`, `properties` pass.

## 8. Stop and ask

Stop and write a `blocked` report if an anchor is missing or a test fails twice.

## 9. Report

Write `docs/tasks/2122-report.md` (<= 600 tokens) and set `Status: review`.
