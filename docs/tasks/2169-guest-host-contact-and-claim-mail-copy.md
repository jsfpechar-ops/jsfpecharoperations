# 2169: Guest host-contact wording and deduplicate date in claim email

Status: in-progress
Depends on: none | Base commit: 11d4183b0 | Branch: task/2169-guest-host-contact-copy
Executor: Haiku 5.5 | Fits one session: 30 tool calls, 60k tokens

## 1. Objective

Update guest-facing host contact copy on the guest stay page and in guest emails to a warmer "If you need any help, please do not hesitate to contact your host" phrasing that always identifies the person as the host (even when their name is shown). Remove the duplicated stay date from the Confirm your stay email intro line since the letterhead already displays the dates.

## 2. Context

Hard rules from `AGENTS.md`:
- Go first: edit Go sources only (`go/internal/web/guest/` and `go/internal/mailnotify/`).
- Copy: one explanation lives in one place; keep emails minimal and free of duplicate dates.
- Never print real guest data or operator PII.

Exact excerpts (anchors):

`go/internal/web/guest/i18n.json`:
- Line 150 (`cs`): `"host_details_help": "Máte dotaz? Kontaktujte hostitele.",`
- Line 535 (`de`): `"host_details_help": "Fragen? Wenden Sie sich an Ihren Gastgeber.",`
- Line 918 (`en`): `"host_details_help": "Questions? Contact your host.",`
- Line 1303 (`es`): `"host_details_help": "¿Tiene preguntas? Contacte con su anfitrión.",`
- Line 1686 (`fr`): `"host_details_help": "Des questions ? Contactez votre hôte.",`
- Line 2069 (`uk`): `"host_details_help": "Маєте запитання? Зверніться до господаря.",`

`go/internal/mailnotify/design.go` lines 70-105:
```go
func guestNeedHelpLabel(lang, hostName string) string {
	code := GuestLanguage(lang)
	name := strings.TrimSpace(hostName)
	switch code {
	case "cs":
		if name != "" {
			return "Potřebujete pomoc? Kontaktujte " + name
		}
		return "Potřebujete pomoc? Kontaktujte hostitele"
	case "de":
		if name != "" {
			return "Hilfe benötigt? Kontaktieren Sie " + name
		}
		return "Hilfe benötigt? Kontaktieren Sie Ihren Gastgeber"
	case "es":
		if name != "" {
			return "¿Necesita ayuda? Contacte con " + name
		}
		return "¿Necesita ayuda? Contacte con su anfitrión"
	case "fr":
		if name != "" {
			return "Besoin d'aide ? Contactez " + name
		}
		return "Besoin d'aide ? Contactez votre hôte"
	case "uk":
		if name != "" {
			return "Потрібна допомога? Зв'яжіться з " + name
		}
		return "Потрібна допомога? Зв'яжіться з господарем"
	default:
		if name != "" {
			return "Need help? Contact " + name
		}
		return "Need help? Contact your host"
	}
}
```

`go/internal/mailnotify/claim_i18n.go`:
- `en`: `"mail_claim_intro": "%(dates)s · Add guest details and sign (~2 min per guest)."` / `"mail_claim_intro_done": "%(dates)s · Everyone is already registered. Open your stay page anytime."`
- `cs`: `"mail_claim_intro": "%(dates)s · Vyplňte údaje hostů a podepište (asi 2 min na osobu)."` / `"mail_claim_intro_done": "%(dates)s · Všichni už jsou zaregistrovaní. Odkaz otevře stránku pobytu."`
- `de`: `"mail_claim_intro": "%(dates)s · Gästedaten eintragen und unterschreiben (ca. 2 Min. pro Person)."` / `"mail_claim_intro_done": "%(dates)s · Alle sind bereits registriert. Öffnen Sie jederzeit Ihre Aufenthaltsseite."`
- `es`: `"mail_claim_intro": "%(dates)s · Añada los datos de cada huésped y firme (unos 2 min por persona)."` / `"mail_claim_intro_done": "%(dates)s · Todos ya están registrados. Abra su estancia cuando quiera."`
- `fr`: `"mail_claim_intro": "%(dates)s · Saisissez les informations de chaque voyageur et signez (~2 min par personne)."` / `"mail_claim_intro_done": "%(dates)s · Tout le monde est déjà enregistré. Ouvrez votre page de séjour à tout moment."`
- `uk`: `"mail_claim_intro": "%(dates)s · Заповніть дані кожного гостя та підпишіть (~2 хв на особу)."` / `"mail_claim_intro_done": "%(dates)s · Усіх уже зареєстровано. Відкрийте сторінку проживання в будь-який момент."`

## 3. Files

| Path | Action | What |
|---|---|---|
| `go/internal/web/guest/i18n.json` | edit | Update `host_details_help` in all 6 languages |
| `go/internal/web/guest/testdata/form_pages_golden.json` | edit | Update golden snapshots matching `host_details_help` |
| `go/internal/mailnotify/design.go` | edit | Update `guestNeedHelpLabel` in all 6 languages to always say "your host" |
| `go/internal/mailnotify/claim_i18n.go` | edit | Remove `%(dates)s · ` prefix from `mail_claim_intro` and `mail_claim_intro_done` in all 6 languages |
| `go/internal/mailnotify/claim_test.go` | edit | Add assertions for single date occurrence and host-labelled contact heading |
| `docs/tasks/2169-guest-host-contact-and-claim-mail-copy.md` | edit | Update Status to `in-progress`, then `review` |
| `docs/tasks/2169-report.md` | create | Execution report |

No other file may change.

## 4. Steps

1. Set `Status: in-progress` in `docs/tasks/2169-guest-host-contact-and-claim-mail-copy.md`.
2. Edit `go/internal/web/guest/i18n.json` replacing all 6 `"host_details_help"` entries:
   - `cs`: `"Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele."`
   - `de`: `"Wenn Sie Hilfe benötigen, wenden Sie sich gerne an Ihren Gastgeber."`
   - `en`: `"If you need any help, please do not hesitate to contact your host."`
   - `es`: `"Si necesita ayuda, no dude en contactar con su anfitrión."`
   - `fr`: `"Si vous avez besoin d'aide, n'hésitez pas à contacter votre hôte."`
   - `uk`: `"Якщо вам знадобиться допомога, не соромтеся звернутися до господаря."`
3. Update matching strings in `go/internal/web/guest/testdata/form_pages_golden.json` (`"Questions? Contact your host."` -> `"If you need any help, please do not hesitate to contact your host."`, and `"Máte dotaz? Kontaktujte hostitele."` -> `"Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele."`).
   Run `cd go && go test ./internal/web/guest/... 2>&1 | tail -30` — expect PASS.
4. Edit `guestNeedHelpLabel` in `go/internal/mailnotify/design.go`:
   ```go
   func guestNeedHelpLabel(lang, hostName string) string {
   	code := GuestLanguage(lang)
   	name := strings.TrimSpace(hostName)
   	switch code {
   	case "cs":
   		if name != "" {
   			return "Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele – " + name
   		}
   		return "Pokud budete potřebovat pomoc, neváhejte kontaktovat hostitele"
   	case "de":
   		if name != "" {
   			return "Wenn Sie Hilfe benötigen, wenden Sie sich gerne an Ihren Gastgeber, " + name
   		}
   		return "Wenn Sie Hilfe benötigen, wenden Sie sich gerne an Ihren Gastgeber"
   	case "es":
   		if name != "" {
   			return "Si necesita ayuda, no dude en contactar con su anfitrión, " + name
   		}
   		return "Si necesita ayuda, no dude en contactar con su anfitrión"
   	case "fr":
   		if name != "" {
   			return "Si vous avez besoin d'aide, n'hésitez pas à contacter votre hôte, " + name
   		}
   		return "Si vous avez besoin d'aide, n'hésitez pas à contacter votre hôte"
   	case "uk":
   		if name != "" {
   			return "Якщо вам знадобиться допомога, не соромтеся звернутися до господаря – " + name
   		}
   		return "Якщо вам знадобиться допомога, не соромтеся звернутися до господаря"
   	default:
   		if name != "" {
   			return "If you need any help, please do not hesitate to contact your host, " + name
   		}
   		return "If you need any help, please do not hesitate to contact your host"
   	}
   }
   ```
5. Edit `go/internal/mailnotify/claim_i18n.go`: strip the `"%(dates)s · "` prefix from both `"mail_claim_intro"` and `"mail_claim_intro_done"` across all 6 languages (`en`, `cs`, `de`, `es`, `fr`, `uk`).
6. Edit `go/internal/mailnotify/claim_test.go`: add a test `TestClaimMailMinimalDatesAndHostContact` verifying:
   - `strings.Count(got.HTML, "20.06.2026 – 22.06.2026") == 1` (dates appear once in letterhead, not duplicated in intro)
   - `strings.Count(got.Text, "20.06.2026 – 22.06.2026") == 1`
   - `got.HTML` contains `"If you need any help, please do not hesitate to contact your host, Host"` when host name is `"Host"`, and `"If you need any help, please do not hesitate to contact your host"` when host name is empty (with email set).
   Run `cd go && go test ./internal/mailnotify/... 2>&1 | tail -30` — expect PASS.
7. Run `python3 scripts/context_lint.py 2>&1 | tail -30` — expect exit 0.
8. Set `Status: review` in `docs/tasks/2169-guest-host-contact-and-claim-mail-copy.md`, write `docs/tasks/2169-report.md`, and open a draft PR on `task/2169-guest-host-contact-copy`.

## 5. Do not touch

- Any file outside §3.
- `main` branch.
- Any UbyPort filing or guest-data storage logic.

## 6. Commands

```bash
cd go && go test ./internal/web/guest/... ./internal/mailnotify/... 2>&1 | tail -30
python3 scripts/context_lint.py 2>&1 | tail -30
```

Expected: both packages `ok`, `context_lint.py` passes with 0 errors.

## 7. Acceptance

- [ ] `go/internal/web/guest/i18n.json` uses the updated `host_details_help` text in all 6 languages.
- [ ] `go/internal/mailnotify/design.go` `guestNeedHelpLabel` uses the updated phrasing and always includes the host role even when `hostName` is set.
- [ ] `go/internal/mailnotify/claim_i18n.go` omits `%(dates)s · ` from `mail_claim_intro` and `mail_claim_intro_done` so the stay date appears only once in the Confirm your stay email.
- [ ] `go test ./internal/web/guest/... ./internal/mailnotify/...` passes.
- [ ] `python3 scripts/context_lint.py` passes.

## 8. Stop and ask

Stop, and write the report, if:
- an excerpt is not found;
- a test fails twice;
- you reach 25 tool calls or about 50k tokens;
- a file outside §3 needs a change.

## 9. Report

Write `docs/tasks/2169-report.md` (600 tokens at most) and set `Status: review`.

## Risk list (for the reviewer)

- `go/internal/mailnotify/design.go`
- `go/internal/mailnotify/claim_i18n.go`
- `go/internal/web/guest/i18n.json`

## Owner steps

1. Review the draft PR and mark ready for review once happy with the copy.
2. Merge via `scripts/merge-pr-on-green.sh` when CI is green (auto-deploys to prod).
