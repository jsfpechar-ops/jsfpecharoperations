# Pages: Properties (`/apartments`, `apartments.html`), Property form (`/apartments/new`, `apartment_form.html`), Property detail (`/apartments/{id}`, `_property_*.html`)

Master version: 2.0.0. Adds only.

## Properties list
- nav: `apartments`; body_kind: `list`; title key: `apartments.title`; meta: `dashboard.last_synced` when known
- primary action: `apartments.add` -> `/apartments/new`
- secondary actions: `dashboard.sync_calendars` (form post, `refresh-cw`)
- tabs: (`apartments.tab.properties`, `/apartments`), (`entities.title`, `/entities`), (`smart_locks.title`, `/smart-locks` when a lock account exists)
- toolbar: search = property name; chips = none; filters = none; actions = none (count line is the meta)
- columns: Property (`property_dot` + name, "Inactive" neutral badge); Business entity (link); Calendars (n, right); Stays (n, right); Setup (badge); menu
- phone card: line 1 name + setup badge; line 2 entity; line 3 calendars and stays counts
- badges: `action` = setup missing items ("Fix 2 items"); `done` = ready for reporting; `neutral` = inactive
- row menu: Open, Bookings and calendars, Settings, Copy guest link, Archive
- secondary section under the list: "Property summaries" (existing `#property-summaries`) as a `section` with a `table` (guest link, timing), max 6 columns

## Property form (create)
- body_kind: `form`; title: `apartments.add`; back link: `apartments.title` -> `/apartments`
- fields: internal name; address (street, number pair; city, postcode pair; country select); check-in hour and check-out hour pair (time); business entity select with help_tip; expected guests default
- primary: `common.save` (sticky on phone); secondary: `confirm.cancel` quiet
- errors next to fields after 422; values kept

## Property detail (`/apartments/{id}`, `apartment_detail.tmpl`, briefs 2163–2166)
- body_kind: `detail`; hub (`/apartments/{id}` or `?view=settings`) renders the status strip (`prop-strip-v2`), setup/ready cards when active, an Airbnb-style 8-row settings index (`prop-hub-list` / `prop-hub-row` showing status dot, title, 1-line live state, and chevron), and a quiet Archive card (`prop-archive-card`) last with a red-outline Archive button (or Restore when archived).
- Drill-down sub-pages (`/apartments/{id}?view=settings&section=<slug>`) render inside a single 720 px lane (`.prop-subpage-lane`) with an `airbnb-header` back link (`← <Property name>` -> `?view=settings`), zero stacked `<details class="prop-sec">` accordions, zero inline `style=""`, single-level `ui-section-card`s, and one primary Save per form (working without JS).
- Canonical slugs: `basics`, `messages`, `police`, `autopilot`, `calendars`, `fee`, `lock`. **Guest guide:** the hub row links to `/apartments/{id}/guide` (no settings sub-page); legacy `?view=settings&section=guide` returns 303 to that URL (`apartment_detail.go`). Backward-compatible aliases: `property` -> `basics`, `guests` -> `messages`, `reporting` / `automation` -> `police`, `?view=bookings` -> `calendars`.
- `section=autopilot` renders the Autopilot trust level radio cards (`.trust-ladder-choices` / `.trust-ladder-card`, `flex-shrink: 0` on radio inputs) with an inline `?` help tip and mobile bottom clearance above the tabbar/help FAB.
- `section=fee` preserves the 4-step Stay fee flow, "More details" (`ui-details-box`), guest pay rails + QR preview, and host signature dialog without JS.
- `section=lock` (door access): TTLock connect wizard, manual/entry codes, and two 0–6 h selects (`door_code_early_hours`, `door_code_late_hours`) that set TTLock PIN validity before/after stay times; overlap warning preview uses the same window. Saved **permanent** entry codes render masked in HTML; the eye control POSTs `action=reveal` with CSRF to `/apartments/{id}/access` and swaps in the decrypted code (`guide_access.go`, brief 2171) — the PIN is never in the initial page source.

## Businesses (`/entities`, `entities.html`, brief 0140)
- nav: `entities`; body_kind: `list` (the businesses table keeps the desktop table at 1280; a `settings` lane would turn it into cards); title `entities.title`; meta `entities.lede`; back link `entities.back` -> `/apartments` (or `common.back` -> `next`)
- tabs: the Properties tabs, Business & legal details current
- the edit and add forms keep their markup; each form's Save is the page's `cta` (`ui-btn ui-btn-primary`)

## Tests
- `test_host_fit_browser.py`, `test_host_geometry.py`; screenshots 390 and 1280 of list and form plus list and form skeletons

## Smart locks (`/smart-locks`, `smart_locks.html`, brief 0145)
- nav: `smart_locks`; body_kind: `list` (same lane as the other Properties tabs); title `smart_locks.title`; meta `smart_locks.lede`
- tabs: the Properties tabs above, Smart locks current
- one primary per state: Connect (no account), Check connection in the share block (no locks), Check connection under the list (locks); the "add more" share block's Check is `secondary`
- sections (`ui-section`): How it works, Setup, Share, Add more (details), Lock list; Remove is `danger` with the existing confirm
