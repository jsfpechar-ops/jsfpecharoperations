# TTLock Open Platform: facts UbyHost relies on

Checked: 2026-10-07 by the orchestrator. Re-check before changing `App/app/ttlock.py`.

Sources (the orchestrator sandbox cannot reach the TTLock doc hosts, so every fact comes from material the owner supplied):

- **[G]** Official `/v3/keyboardPwd/get` page, pasted by the owner (`euapi.ttlock.com`).
- **[CD]** Official `/v3/keyboardPwd/change` and `/v3/keyboardPwd/delete` pages, pasted by the owner (`euapi.ttlock.com`).
- **[X]** "TTLock / Sciener Open Platform API Documentation", a markdown export the owner uploaded. It uses the host `api.sciener.com` and looks like an older doc version (see the conflict under "Random passcode").
- **[EU]** Official pages pasted by the owner, 2026-10-07: Get access token, Refresh access token, User register, Get the lock list, Get lock details, Get all created passcodes of a lock, Get a passcode, Get the eKey list of an account, Send ekey, Get one ekey, Get ekeys of a lock, Key authorization, Get the eKey unlocking link (all on `euapi.ttlock.com`).
- **[FAQ]** Official FAQ, `https://euopen.ttlock.com/documentPages/htmlPages/example/FAQEn.html`, PDF supplied by the owner 2026-10-08. Cited as [FAQ x.y] by section and question.
- **[GW]** Official guide pages "Unlock via network (Gateway)" and "Lock Records Notify", pasted by the owner 2026-10-08.
- **[LT]** Official pages "Get lock time" and "Adjust lock time", pasted by the owner 2026-10-08.
- **[O]** Owner statement.

UbyHost uses the EU host `https://euapi.ttlock.com` for every call [G][CD].

## How the gateway fits

- UbyHost only ever talks to the TTLock cloud, and every call names the lock by `lockId`. No call takes a gateway id [EU].
- A TTLock Bluetooth lock cannot reach the internet itself. The gateway finds nearby locks of the **same administrator account** and pairs with them automatically. The server picks the gateway with the best signal for each remote operation. One gateway can serve any number of locks [GW].
- A random code from `get` does not travel through the gateway. The lock checks it by itself [EU].
- `add`, `change` and `delete` with type `2` go cloud, then gateway, then lock over Bluetooth [CD][GW].
- **Remote operations are slow.** The gateway may need several seconds to connect over Bluetooth. TTLock's own timeout for a remote operation is **30 seconds**; a client that gives up sooner may never see the answer [GW]. UbyHost uses 35 s for these calls and 5 s for cloud-only calls.
- **One remote operation per lock at a time.** A second request while the first is running "is destined to fail" [GW]. UbyHost sends gateway calls only from the worker, one at a time.
- A weak signal, or someone touching the keypad during the operation, makes it fail [GW]. UbyHost retries.
- Through the gateway, the cloud can also unlock and lock, read the lock state and battery, and **query and calibrate the lock time** [GW]. UbyHost uses none of these now; remote time calibration is a possible later fix for clock drift.
- Proven on a real lock (owner, 2026-10-10): a never-typed random code that is deleted no longer opens the door.

## Request basics

- Every call is a form-encoded `POST` (`application/x-www-form-urlencoded`) and returns JSON [X][G].
- Every API call carries `clientId` and `accessToken`, plus `date`, the current time in ms [X].
- `date` must be within ±5 minutes of TTLock's server time, or the call fails with `80000` [X]. The server clock must be NTP-synced.
- Success on write calls is `{"errcode": 0, ...}`. Calls that return data (`get`, `add`) return the data with no `errcode` [X][G][CD].

## Auth and tokens

- `POST /oauth2/token` with `clientId`, `clientSecret`, `username`, `password` (MD5, 32 lowercase hex characters) [EU]. The EU page uses camelCase names. [X] uses `client_id` and `client_secret`. UbyHost uses the EU names.
- `username` is a TTLock app account, or the prefixed username returned by the User Register API. The developer account must not be used [EU].
- Response: `access_token`, `uid`, `expires_in` (default 7,776,000 s = 90 days), `refresh_token` [EU].
- An expired access token gives `10004` [EU].
- Refresh: the same URL with `clientId`, `clientSecret`, `grant_type=refresh_token`, `refresh_token`. The response carries `access_token`, `expires_in`, `refresh_token` [EU]. A refresh token is valid for 10 years from its creation [EU]. UbyHost always stores the returned pair.
- `POST /v3/user/register` with `clientId`, `clientSecret`, `username` (letters and digits only, for example a random hex string), MD5 `password`, `date`. Returns a prefixed `username` such as `abcd_c042f4db...`. The prefix is fixed per developer app and only namespaces its users. The token call then uses the prefixed name [EU]. The platform's intended use: the app keeps the mapping to its own users and TTLock never learns who they are [EU]. UbyHost therefore registers a random string, never the host's e-mail.
- An eKey can be sent to "an account registered in TTLock APP or user registered by cloud API: User register" [EU, Send ekey]. So a prefixed API user can receive a shared lock. The owner's own test used a normal app account [O]; sharing to a prefixed user from the app screen is still to be tried once.
- Send ekey's `createUser=1` makes an account whose password is the last 6 characters of the username [EU]. UbyHost never uses it.
- `POST /v3/user/delete` removes such a user [X].
- The monthly quota is 30,000 calls per developer app, shared by every UbyHost host [O]. Paid tiers (screenshot of the developer console, owner, 2026-10-07): 500,000 for US$88/year, 2,000,000 for US$188/year, and up to 80,000,000 for US$988/year. UbyHost stays on the free tier [O].
- No other rate limit is shown in the console [O]. `30006` still exists for a frequency limit [X].

## Secrets in TTLock responses (never store, never log)

- `/v3/lock/detail` returns `noKeyPwd`, the lock's **super passcode**, which opens the door at any time [EU]. UbyHost never calls this endpoint.
- `/v3/lock/list`, `/v3/key/list` and `/v3/key/get` return `lockData`, "used to operate the lock" [EU]. `/v3/key/list` and `/v3/key/get` also return `noKeyPwd` (the super passcode), and the doc example shows it even on a common, authorized eKey [EU]. UbyHost keeps only the fields it needs while parsing and never logs a raw response.
- `/v3/key/getUnlockLink` makes a link that opens the door remotely, if the eKey has remote unlock enabled [EU]. UbyHost never calls it.
- `/v3/lock/listKeyboardPwd` returns every code's digits (`keyboardPwd`) [EU]. UbyHost reads only `keyboardPwdId`, `keyboardPwdName`, `startDate` and `endDate` from it.

## Error codes

| Code | Meaning | UbyHost reaction |
|---|---|---|
| `10003` | Token does not exist | Refresh once, retry once |
| `10004` | Token unauthorized, expired or revoked. For an authorized admin it can also mean the top admin revoked the rights [FAQ 2.9] | Refresh once, retry once. A second `10004` means access was revoked: pause door codes for that account, host mail |
| `10011` | Refresh token invalid | Account to `reauth_needed`, host mail, no retry |
| `10007` | Username or password wrong | Show on the connect form, no retry |
| `10000`, `10001` | Client id or secret wrong | Owner alert (server config), stop all calls |
| `10005`, `30001`, `-2018`, `20002` | No permission, or not the lock admin | Host mail ("UbyHost has no admin rights on this lock"), no retry |
| `30006` | API call frequency exceeded | Back off, owner alert |
| `30007` | Monthly call limit exceeded; calls are refused until the 1st of the month, Beijing time [O, TTLock 2026-10-12]. Upgrade: Developer Account, Basic Information, Developer Version | Same as UbyHost's own `budget` stop (0069) |
| `80000` | `date` off by more than 5 minutes | Owner alert (server clock), retry later |
| `-2012` | Lock not connected to any gateway | Retry with backoff. For a delete, host mail after 1 h |
| `-3037` | Official list (owner, 2026-10-26): the lock is busy. [FAQ 5.4] also links it to a gateway that went offline unnoticed | Retry with backoff |
| `-3002`, `-3003` | Gateway offline / gateway busy | Retry with backoff (kind `offline`, no list lookup on a delete) |
| `-3036`, `-3037`, `-3035`, `-2025` | Lock offline / busy, Wi-Fi lock power saving, lock frozen | Retry with backoff (kind `offline`) |
| `-1007` | No password data of this lock: the passcode is not on the lock | Delete: one list call confirms it, then revoked (kind `code_missing`); a list answering `-1007` is unknown, never empty (the delete is retried) |
| `-1003`, `-4043`, `-4037`, `-3034`, `-4067` | Lock missing, function not supported, gateway missing, network not configured, NB device not registered | Kind `lock_setup`: retried slowly like a transient answer (a delete until `valid_to`), host mail at the usual threshold (a move: at the first failure); the host fixes the lock setup in the TTLock app |
| `-4063`, `30008` | Delete locks first (account delete), wrong region host | Kind `config`: no retry, host mail that sends the host to support (`30008` is the server's API base setting) |
| `-2009`, `-2032`, `-3006`, `-3045`, `80002` | Invalid passcode, too simple, length, unsupported digit, invalid JSON | Kind `bug`; `-2032` first gets one new random PIN. Full table: plan `ttlock-door-codes.md` 3.1 |
| `-4056` | Lock storage full | Host mail |
| `90000`, `1` | TTLock internal error, generic failure | Retry with backoff |
| `-3` | Invalid parameter | Log, no retry (a UbyHost bug) |
| `-1026` | Official (TTLock support, 2026-10-12): "Passcode with this validity period has been generated before and deleted." A type-3 code for exactly this lock and period was made and then deleted; that period can never get a type-3 code again. Seen on staging 2026-10-08 | Do not retry `get`. Worker calls `add`. Host mail is informational (0067). See the plan §6 |
| `-3008` | A passcode that has never been used on the lock cannot be changed (confirmed by TTLock support 2026-10-12: a random code does not exist on the lock until first use). Once typed, a random code becomes a custom code and can be changed or deleted | UbyHost does not call `change` on a type-3 code |

Source for every code: [X], table "System Error Codes", plus [FAQ] where marked. The official "API Error Codes" list, pasted by the owner 2026-10-26, adds the gateway and lock codes above. The reactions are UbyHost design, not TTLock text.

## Random passcode (get)

- `POST /v3/keyboardPwd/get` with `clientId`, `accessToken`, `lockId`, `keyboardPwdType`, optional `keyboardPwdName`, `startDate` (required), optional `endDate`, `date` [EU].
- No `keyboardPwdVersion` on the EU page [EU]. [X] lists it as required, but [X] is the older doc. UbyHost does not send it.
- Type `3` (period) must be used at least once within 24 h after the start time, or it is invalidated [EU].
- The code is made by a cloud algorithm. No gateway is needed. It cannot be customised. Length is 6 to 9 digits and depends on the period [EU].
- Validity is accurate to the hour. 19:20 becomes 19:00. Send whole hours. Over one year, the period must be whole months [EU].
- Response `{"keyboardPwd": "0563456", "keyboardPwdId": 10236}`. The code is a string and can start with 0 [EU].

## Finding locks and codes

- `/v3/key/list` (form POST) with `pageNo`, `pageSize` (max 1000), optional `lockAlias`, `groupId` lists every eKey the caller holds, including locks others shared with it [EU]. This is the lock picker's source for the UbyHost user.
- `/v3/key/list` item fields UbyHost reads: `lockId`, `lockAlias` (the name the host sees), `keyRight` (1 = authorized admin, so it may create codes), `keyStatus` (`110401` = normal; `110405` frozen, `110408` deleted, `110410` reset), `startDate`, `endDate` (the eKey's own validity), `remoteEnable` (1 yes, 2 no), `electricQuantity` (battery), `timezoneRawOffset` [EU]. It does **not** carry `hasGateway` [EU].
- A lock is offered in the picker only if `keyRight = 1` and `keyStatus = 110401`. If a later refresh shows another status or the lock is gone, door codes for that property pause and the host gets a mail.
- `timezoneRawOffset` should be 3,600,000 (Prague without daylight saving). Any other value shows a warning next to the lock in the picker, at no extra call.
- `/v3/lock/list` returns only locks where the caller is the **top administrator** [EU], so UbyHost does not use it.
- `/v3/lock/list` fields, for reference: `lockId`, `lockName`, `lockAlias`, `lockMac`, `electricQuantity`, `featureValue`, `hasGateway`, `lockData`, `groupId`, `groupName`, `date` [EU].
- `/v3/lock/listKeyboardPwd` with `lockId`, `pageNo`, `pageSize` (max 200), `orderBy` (required: 0 by name, 1 newest first, 2 by name reversed), optional `searchStr` (fuzzy match on the code name, or exact match on the code) [EU]. A retry after a timeout searches `searchStr=UH-<door_code.id>` and adopts the match.
- Item fields: `keyboardPwdId`, `lockId`, `keyboardPwd`, `keyboardPwdName`, `keyboardPwdType`, `startDate`, `endDate`, `sendDate`, `isCustom`, `senderUsername` [EU].
- `timezoneRawOffset` is the lock's offset from UTC in ms [EU]. The `/v3/lock/detail` example shows UTC+8, a common factory default. A lock set to the wrong time zone would shift every code window. The pilot still tests a code at the exact start hour.

## What the FAQ adds about codes

- **A random code is unknown to the lock until its first use.** Deleting a never-used random code over Bluetooth answers "data does not exist", because "the random password must be used once on the lock to be recorded" [FAQ 4.1]. Owner test 2026-10-10: a never-typed random code was deleted, then typed, and the door did not open. So a delete does stop an unused random code [O].
- **One random timed code per time range.** For type 3, "only one password can be generated within the same time range", and an expired timed code and a new one cannot share a range [FAQ 4.4, 4.5]. Codes on different days must differ by at least one hour at the start or the end. A stay cancelled and rebooked for the same dates and hours therefore cannot get a fresh random code. UbyHost does not shift the window and does not reuse the old PIN. It creates a custom code for that stay ([plan](plans/ttlock-door-codes.md) §6).
- Rounding: a same-day range rounds to half hours, a multi-day range to whole hours, a range over a year to months [FAQ 4.4]. Because multi-day random codes stay on whole hours, per-property `door_code_buffer_hours` offers 1 h (default: 1 h before check-in and 1 h after check-out) or 0 h (exact check-in and check-out times).
- **Custom codes** (`add`) are timed or permanent, accurate to the minute, have **no 24 h first-use rule**, and have no limit per time range [FAQ 4.4]. They stay on the lock after they expire until deleted. When the lock's memory is full, the oldest code is pushed out [FAQ 4.6]. Adding a code that already exists on the lock fails with "same password already exists" [FAQ 4.7]. With `addType=2` the lock must be online (gateway or Wi-Fi) [FAQ 4.8].
- **Lock clock.** A wrong lock time makes codes invalid. Fix: TTLock app, lock, Settings, Lock Time, calibrate [FAQ 4.2, 4.8]. Unlocking with the app over Bluetooth also calibrates it [FAQ 1.10].
- Gateway status: the server notices an offline gateway after about 10 minutes, and the app notifies the admin after 30 minutes offline [FAQ 5.8, 5.11].
- Authorized admins have every right except deleting the lock, re-authorizing, and changing the admin's own unlock code [FAQ 1.9].
- The monthly call limit is per application [FAQ 2.7].

## Lock clock

- The lock checks every code against its own clock. A wrong clock can make a valid code fail [LT][FAQ 4.2].
- `/v3/lock/queryDate` (`lockId`) returns the lock's time as `date` in ms. `/v3/lock/updateDate` (`lockId`, `date`) sets it and returns the new time. Both need a gateway or a Wi-Fi lock [LT], so they count as gateway calls (35 s, worker only).
- Routine cadence (Go `doorcodes`): one `queryDate` per lock every 30 days (~1 call/month/lock), plus one immediate sweep right after each `Europe/Prague` DST switch (last Sunday of March / October). `updateDate` is called only when drift exceeds 2 minutes. Transient failures retry after 24 h via `ttlock_clock_retry_after:<lock_id>`.

## Delete and change

- `POST /v3/keyboardPwd/delete` with `lockId`, `keyboardPwdId`, `deleteType=2` deletes a random or custom code remotely on a Wi-Fi lock or a lock with a gateway [CD][X]. Requires a V4 passcode lock [X].
- `POST /v3/keyboardPwd/change` with `lockId`, `keyboardPwdId`, `changeType=2` changes the name, the period (`startDate` and `endDate` together) or the code (`newKeyboardPwd`) remotely [CD][X]. Requires a V4 passcode lock [X].

## Admin sharing

- A second TTLock account that received a lock as **authorized admin** can create passcodes on it [O, tested in the TTLock app 2026-10-07]. UbyHost uses one dedicated TTLock account for the pilot, with the rental locks shared to it [O].

## Custom passcode (add)

- `POST /v3/keyboardPwd/add` with `keyboardPwd`, `startDate`, `endDate`, `addType=2` (gateway) returns `keyboardPwdId`. V4 passcode locks only [X].
- UbyHost calls it only after a type-3 `get` returns `-1026`, and only from the worker. The normal stay still uses `get` [O, 2026-10-10]. The digits are 7 long and do not start with 0, because this API takes the passcode as a number [X].

## Unlock records, not used

- `POST /v3/lockRecord/list` with `lockId`, optional `startDate` and `endDate`, `pageNo`, `pageSize` (max 100) returns records with `recordType` (4 = passcode unlock), `success`, `keyboardPwd`, `lockDate`, `serverDate` [X]. The developer console has a per-app **Callback URL** that pushes unlock records to a URL [O, console screenshot 2026-10-08]. UbyHost leaves it empty: unlock times say when guests come and go, and no feature needs them. The callback receives each record with `username` (the code's name or the app user), `keyboardPwd` (the digits) and `lockDate` [GW], so it would hold guests' comings and goings plus codes. It only works for locks whose administrator got a token with UbyHost's client id [GW].

## What TTLock support confirmed (2026-10-12)

1. **Same period, old code not deleted:** `get` returns the same code, because one period has one code. UbyHost never hands it to a second stay (0069).
2. **Deleting a never-used random code** with `deleteType=2` sends the lock a command to block it. With the gateway offline the call fails; nothing is queued.
3. **Time zones:** the servers apply none. Only the lock has `timezoneRawOffset`; a code works by the lock's clock and the code's period. UbyHost sends instants (ms) computed from Prague time with daylight saving (`ttlock.stay_window`, zoneinfo), so the clock change is handled.
4. **Lock memory:** about 150 codes, by model. Expired codes stay but are overwritten by new ones, oldest expired first; a valid code is never pushed out. With every slot valid, the lock answers "running out of memory" (`-4056`). The API cannot report free space. No cleanup of old custom codes is needed.
5. **A typed random code** becomes a custom code and can be changed or deleted.
6. **Error list:** TTLock will publish an updated list (promised for the week of 2026-10-12).
7. **Call limit:** `30007`, see the error table.
8. **Platform use:** one developer app may serve many hosts; TTLock suggests separate apps per project.
9. **Sharing to the API user:** the app's Authorized Admin screen accepts the prefixed user, and that user can log in to the TTLock app. Its stored password is therefore a door key: encrypted at rest, never shown (plan §8.2).
10. **Data:** EU users' data is stored in Germany; TTLock does not think it meets GDPR standards ([DOOR_CODES_LEGAL](privacy/DOOR_CODES_LEGAL.md) §4).

Still unknown: whether an authorization-code (redirect) login exists ([X] lists `10002`, `10008`, `10009`); not needed with the UbyHost-made user.

## Reading TTLock logs and testing the gateway (server runbook)

Learned 2026-10-26. Never use the TTLock developer client secret or a host login for this: UbyHost already holds one TTLock login per host (table `lock_account`, password encrypted, never shown). Run the checks through the app instead.

1. Open the Lightsail console, click the instance, click **Connect using SSH** (browser window; no key needed).
2. `cd /opt/ubyhost/deploy/lightsail`
3. Use `./scripts/ttlock-check.sh`:

| Word | What it answers |
|---|---|
| `logs [HOURS]` | TTLock lines from web and worker (default 24 h). Empty is normal: the worker logs TTLock only when it makes a call. The `door_codes` job line with `created=0 issued=0 failed=0` means nothing was due. |
| `accounts` | Account id, owner id, `hjhfa_uh...` username and status per host. Which id belongs to which host is told by the lock list below. |
| `locks ID` | Locks that account sees. The lock id must be in the answer, otherwise the host has not shared it. |
| `gateway ID LOCK` | Gateway test, up to 35 s. A lock time means it works. |

Error meaning: `-2012` the lock is not paired under any gateway (the gateway being online is not enough: in the TTLock app, Gateway, the G2, the lock must be listed under it; also try the G2 within 1 to 2 m, walls and metal doors cut range); `-3002` gateway offline; `-3003` gateway busy; `-3036` lock offline (batteries); `-3037` lock busy, try again; `10011` refresh token invalid (see Error codes). Full table: Error codes above.

Docker keeps only 5 x 10 MB per service, so older lines are gone ([OPERATIONS: Logs](OPERATIONS.md#logs)).

### Easier access later (open, needs an owner decision)

- **Now, no third party:** the browser SSH plus `ttlock-check.sh` above. Two commands, nothing leaves the server.
- **If it is still too much:** ship the Docker logs to Better Stack Logs (free tier, web search, phone app, email alerts) with their Vector collector as one extra container. Cost: a new container (dependency, needs a line in [decisions](context/decisions.md)) and a new outbound request (give the reason in the PR). Logs are PII-free by design (OPERATIONS: Logs), but they contain lock ids and error codes, so check the lines first. Setup would be a brief for Haiku plus about 5 owner clicks (create the Better Stack source, copy its token into `.env`, deploy).
- **Better than any tool:** have the app log one line per TTLock call (path, priority, errcode, lock id) and raise an alert (kind in OPERATIONS "Alert kinds") when `-2012` repeats. That is an `App/` change, so it needs a brief.

