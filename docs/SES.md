# Amazon SES for guest e-mail

UbyHost sends a small set of **transactional** messages (claim / continue link,
one day-before guest reminder, host incomplete-registration warning, completion
receipt with host CC, and the host submission-problem notice described below).
Production uses **Amazon SES in `eu-central-1`**. Staging on Render stays on the
**console** backend forever.

Every message UbyHost sends is **multipart/alternative**: a plain-text part that
stands on its own plus an HTML part built on a shared shell in
`App/app/mail_notify.py` — the UbyHost logo, the relevant details, and a button
pointing at the one link the message is about. The text part is always present,
always carries the same absolute links, and never says "view this in HTML", so
nothing is lost in a client that strips markup. The HTML part adds no remotely
fetched resource other than the logo: no tracking pixel, no link rewriting, no
`@media` rules and no dark-mode styling.

Kinds that carry HTML today: `claim`, `claim_resend`, `completion`,
`reminder_guest`, `reminder_host`, `submission_problem`, `invoice_issued`,
`workspace_deletion`, `deadline_at_risk` and `deadline_digest` (WP23 filing
watchdog: the host's one warning per stay at risk, and the operator digest to
`UBYHOST_OPERATOR_EMAIL`), and `guest_question` (0351: the host's one batched mail
about open guest questions). Every kind the app
can send is in that list: there is no plain-text-only message. The
**host submission-problem** notice additionally names the
reason UbyPort gave and links to each affected stay and to the Doručenka; see
[OPERATIONS.md](OPERATIONS.md) for when it is sent.

Host-facing copy is written in **English** regardless of the host's UI language;
guest-facing copy follows the guest's `lang` (`en`/`cs`) from the reservation.
The `From` header carries a display name — `UbyHost <noreply@ubyhost.com>` — so
the message does not look like a bare-address bulk send. An operator-supplied
`UBYHOST_MAIL_FROM` that already contains a name is passed through untouched.

App code can call SES (`App/app/mail.py` `_send_ses`). **Production is live on
`ses` since 2026-09-21** — UbyHost 1.1.0 is deployed and the Lightsail `.env` was
flipped once domain auth and IAM were ready. Staging stays on `console` forever.
[NEXT_MAIL_RELEASE.md](archive/NEXT_MAIL_RELEASE.md) holds the release record and the
outstanding post-release checks.

## Deliverability (what matters)

| Control | Do it? | Notes |
|---------|--------|-------|
| From = `UbyHost <noreply@ubyhost.com>` on domain `ubyhost.com` | **Yes** | Never send as a raw amazonses.com address; the display name avoids the bare-address bulk look |
| Easy DKIM on the domain identity | **Yes** | Required |
| Custom MAIL FROM (`mail.ubyhost.com`) + SPF | **Yes** | SPF alignment for DMARC |
| DMARC TXT `_dmarc` with `p=none` first | **Yes** | Tighten later after monitoring |
| Dedicated / reserved sending IPs | **No for now** | Low bursty volume; cold dedicated IPs often hurt reputation |
| Engagement / open-click tracking | **Off** | Unnecessary for claim/reminder/receipt |
| Auto Validation add-on | **Off at launch** | Avoid surprise cost and false suppresses |

## AWS console checklist

Region: **Europe (Frankfurt) `eu-central-1`**.

1. **Create domain identity** `ubyhost.com` with MAIL FROM subdomain `mail`
   (`mail.ubyhost.com`). Prefer **Use default MAIL FROM domain** on MX failure
   until DNS is verified.
2. **DNS in Cloudflare** (zone `ubyhost.com`, every record **DNS only / grey
   cloud** — never orange-cloud proxy mail records). Add the three Easy DKIM
   CNAMEs SES shows, plus:

   | Type | Name | Content |
   |------|------|---------|
   | MX | `mail` | Priority **10** → `feedback-smtp.eu-central-1.amazonses.com` |
   | TXT | `mail` | `v=spf1 include:amazonses.com ~all` |
   | TXT | `_dmarc` | `v=DMARC1; p=none;` |

   Cloudflare **Import DNS records** wants BIND, not SES’s CSV. Add rows
   manually or import a BIND zone file.
3. Open **SES → Configuration → Identities → `ubyhost.com`**. Wait until
   **DKIM** and **MAIL FROM** show **Successful / Verified** (refresh; often
   minutes).
4. Get-started wizard: keep **Essentials**; leave Virtual Deliverability Manager
   and Optimized shared delivery **ON**; turn Engagement tracking and Auto
   Validation **OFF**; **skip** Dedicated IP pool and tenant management.
5. **Request production access** (leave sandbox) with mail type
   **Transactional**, website `https://ubyhost.com`. Until approved, SES only
   delivers to verified recipient addresses.
6. **IAM** user (e.g. `ubyhost-ses-send`) with `ses:SendEmail` and
   `ses:SendRawEmail` in this region. Create access keys for Lightsail; never
   commit them.

7. **Require TLS**: done (owner, 2026-11-11). The host confirmation mail
   carries guest details, so mail from the domain must use TLS. In AWS
   CloudShell, region eu-central-1, these two commands were run:

   ```
   aws sesv2 create-configuration-set --configuration-set-name ubyhost-tls-required --delivery-options TlsPolicy=REQUIRE --region eu-central-1
   aws sesv2 put-email-identity-configuration-set-attributes --email-identity ubyhost.com --configuration-set-name ubyhost-tls-required --region eu-central-1
   ```

   Check: `aws sesv2 get-configuration-set --configuration-set-name ubyhost-tls-required --region eu-central-1` shows `"TlsPolicy": "REQUIRE"`, and `aws sesv2 get-email-identity --email-identity ubyhost.com --region eu-central-1 --query ConfigurationSetName` prints `"ubyhost-tls-required"`. It applies to every mail from the domain; a recipient server without TLS then gets nothing, and bounces are not handled yet (see below).

Optional later: SNS → SQS bounce/complaint feedback. The reserved
`UBYHOST_SES_FEEDBACK_QUEUE_URL` setting was removed because nothing read it;
bounce/complaint handling is still unimplemented.

## Application deploy (completed 2026-09-21)

Recorded for reproducibility — steps 1–4 are all done in production.

1. Merge a build that includes `_send_ses` and `boto3` in
   `App/requirements.txt`. **Done** — shipped in UbyHost 1.1.0.
2. Deploy to Lightsail with mail still **disabled**:

   ```bash
   UBYHOST_MAIL_BACKEND=disabled
   ```

   **Done** — production ran the claim build with mail off while it was reviewed.

3. Then set on the VM (`/opt/ubyhost/deploy/lightsail/.env`):

   ```bash
   UBYHOST_DEPLOYMENT=production
   UBYHOST_MAIL_BACKEND=ses
   UBYHOST_MAIL_FROM=noreply@ubyhost.com
   UBYHOST_SES_REGION=eu-central-1
   UBYHOST_AWS_ACCESS_KEY_ID=AKIA...
   UBYHOST_AWS_SECRET_ACCESS_KEY=...
   ```

4. Redeploy (`git pull` + `./scripts/deploy.sh`). Incomplete SES config **refuses
   to start**. Settings should show backend `ses`. **Done 2026-09-21** — confirmed
   in the running container:

   ```bash
   # The env the container was created with, and when it last started:
   docker inspect ubyhost --format '{{.State.StartedAt}}'
   docker inspect ubyhost --format '{{range .Config.Env}}{{println .}}{{end}}' \
     | grep UBYHOST_MAIL_BACKEND

   # The env of the app process actually running (PID 1), not of a new exec:
   docker compose exec ubyhost sh -c \
     "tr '\0' '\n' < /proc/1/environ | grep UBYHOST_MAIL_BACKEND"

   docker compose logs --tail=100 ubyhost | grep -i "disabled on production"
   ```

   Editing `.env` alone changes nothing: `env_file` is read at container start,
   so the app must be redeployed/restarted. Verify against `State.StartedAt` —
   if the container started before the `.env` edit, the running app still holds
   the old value even though the file says otherwise. Prefer
   `docker inspect`/`/proc/1/environ` over `docker compose exec ... env`, which
   resolves the service environment from the *current* `.env` and can therefore
   report a value the running process never received. The guard logs
   `guest e-mail is disabled on production` whenever the *running* backend is
   `disabled`, so that grep printing nothing is corroborating evidence.

5. **From** = `UbyHost <noreply@ubyhost.com>`. **Reply-To** = the property
   legal-entity contact e-mail when configured.

## Smoke and rollback

- Sandbox: verify your personal inbox in SES, claim a test stay with that
  address, confirm claim / completion mail.
- **Outstanding in production:** one real end-to-end journey — permalink → PIN →
  stay → party count + e-mail → claim mail → magic link — to prove SES actually
  delivers. The startup guard validates configuration only; it cannot see
  sandbox status, sender/domain verification in `UBYHOST_SES_REGION`, or IAM
  `ses:SendEmail` permission. Watch outbox `last_error` and `mail_failed` alerts.
  Two things suppress the party-count + e-mail screen and send the visitor
  straight to the details wizard, which looks identical to "mail is off":
  running the journey while signed into the host portal for that property
  (the owner is never asked to e-mail themselves), and a browser that already
  holds a 60-day claim cookie for that stay. Smoke it in a private window, or as
  a guest who is not the host.
- Staging must never use `ses`.
- Rollback: set `UBYHOST_MAIL_BACKEND=disabled` and redeploy — guests return to
  PIN → dates → form without claim e-mail.

## Troubleshooting

The outbox is the source of truth; every attempt records its `state`, `attempts`,
`provider_id` and `last_error`:

```bash
cd /opt/ubyhost/deploy/lightsail
docker compose exec -T ubyhost python - <<'PY'
from app import db, config, mail
print("backend:", mail.backend_name(), "| from:", config.MAIL_FROM, "| region:", config.SES_REGION)
for r in db.query("SELECT id,kind,state,attempts,to_email,provider_id,sent_at,last_error "
                  "FROM email_outbox ORDER BY id DESC LIMIT 8"):
    print(dict(r))
PY
```

A `provider_id` beginning with `console:` means the send never reached SES — that
row was written by the console backend, so check `mail.backend_name()` above
rather than the `.env` file. Rows stay `queued` and retry with backoff
(`60 * 2**attempts`, capped at 6 h) until they reach 8 attempts, when they become
`failed` and raise a `mail_failed` alert; the guest can also use **Resend** on the
claim/assigned screen. **Permanent payload errors** (for example an outbox row whose
`{{guest_details}}` marker has no stay id — `errPermanentMailPayload` in
`go/internal/mail/outbox_markers.go`) fail on **attempt 1** with no further retries
(`go/internal/mail/outbox_drain.go`). The startup guard checks that the credential variables are
present, never that they work — a well-formed deploy can still be unable to send.

| `last_error` | Cause | Fix |
| --- | --- | --- |
| `InvalidClientTokenId` | AWS does not recognise the **key ID**: mistyped, truncated, deleted, or carrying a stray character | Correct `UBYHOST_AWS_ACCESS_KEY_ID`; it is exactly 20 characters, `AKIA…`, with no quotes or prefix |
| `SignatureDoesNotMatch` | Key ID accepted, **secret** is wrong or belongs to another key | Re-copy `UBYHOST_AWS_SECRET_ACCESS_KEY` |
| `UnrecognizedClientException` / `InvalidSignatureException` | Clock skew between the VM and AWS | Check `timedatectl` |
| `MessageRejected`, `Email address is not verified` | Account still in the SES sandbox, or the sender identity is not verified in `UBYHOST_SES_REGION` | Verify `UBYHOST_MAIL_FROM`'s domain/address, or move out of the sandbox |
| `AccessDenied` | IAM user lacks `ses:SendEmail` | Grant it (in `UBYHOST_SES_REGION`) |
| `NoCredentialsError`, `Unable to locate credentials` | Both credential variables empty | Set both, then redeploy |

`ASIA…` key IDs are temporary STS credentials that require a session token. This
app does not send one, so use a long-term `AKIA…` key.

See also [DEPLOYMENT.md](DEPLOYMENT.md) (guest e-mail section).

## Go mail runtime (2119+)

All transactional mail runs in **`ubyhost-go`** (Python mail was retired). Compose forwards four bare keys from `.env`: `UBYHOST_MAIL_FROM`, `UBYHOST_SES_REGION`, `UBYHOST_AWS_ACCESS_KEY_ID`, `UBYHOST_AWS_SECRET_ACCESS_KEY`.

| Path | Behaviour |
|---|---|
| Queue | Most kinds insert a row into `email_outbox` (payload JSON, 14-day purge). |
| Immediate | `go/internal/mail.SendNow` drains one outbox row through SES when the user is blocked on the send (login link, email-change confirm, admin invite, and similar). |
| Scheduler | The `mail` job (`go/cmd/ubyhost-web/register_job_mail.go`, every 5 minutes when `"mail"` is in `UBYHOST_GO_JOB_KINDS`) runs reminders, lifecycle tips, billing notices, and `mailjob` drains; a failed step fails the run and skips the heartbeat ping. |

HTML bodies share the warm-stationery shell in `go/internal/mailnotify/design.go` (`RenderShell`): property-first letterhead for guests, UbyHost letterhead for hosts; language from `user_account.lang` where applicable (`cs` / `en` / `vi`).

**Post-deploy checks:** `docker compose exec ubyhost-go sh -c 'tr "\0" "\n" < /proc/1/environ | grep -c "^UBYHOST_AWS_"'` should print `2`. With `UBYHOST_MAIL_BACKEND=ses`, watch `docker compose logs --tail=50 ubyhost-go` for SES errors (see the troubleshooting table above). Staging may use `UBYHOST_MAIL_BACKEND=console` instead of SES.
