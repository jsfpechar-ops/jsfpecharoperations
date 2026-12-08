# Plans (L2)

Deep designs, one per feature. Open a plan only when you're working on that feature. Finished or on-hold plans live in the [archive](../archive/README.md).

| Plan | State |
|---|---|
| [pms-whitelabel-channex-20261208.md](pms-whitelabel-channex-20261208.md) | Active technical & UX plan 2026-12-08: Plan B white-label `UbyHost Ultra` on Channex WhiteLabel API v1 (`$0` free staging, `$130+$1/unit` prod, EU GDPR DPA, headless Channel iFrame) + Leon Inbox AI + 5 Guide upgrades; ready for Brief 2131 |
| [autopilot-agentic.md](autopilot-agentic.md) | Detailed plan 2026-11-17: zero-touch filing, exception list, trust ladder, action layer, API, channel managers, MCP; [legal positions](autopilot-legal-positions.md); hide Payments and Booking sites first; no briefs yet |
| [design-v2.md](design-v2.md) | Host app design reset: 23 Haiku briefs 0124–0146 (tokens, lint, controls, host_page, shell, page migrations, legacy removals, cleanup); all todo |
| [production-host-ux-corrections.md](production-host-ux-corrections.md) | Current owner requirements, source audit, 0087–0094 correction/property-navigation briefs, [Cursor prompt](production-host-ux-cursor-prompt.md), staging first |
| [host-navigation-maintainability.md](host-navigation-maintainability.md) | Approved host navigation/editor ownership; [Cursor prompt](host-navigation-cursor-prompt.md), 0071–0074 replaced by current correction lane; remaining tasks release after reviewed corrections; staging-first and explicit production gate |
| [host-control-polish.md](host-control-polish.md) | Approved host design implemented by Luna; combined validation/staging pending; address source verification open |
| [host-design-application-review.md](host-design-application-review.md) | Final selected application designs and real Chromium screenshot gallery |
| [host-feedback-review.md](host-feedback-review.md) | Supplied copy/search/notification examples reviewed; truthful accessible host feedback chosen |
| [host-feedback-cursor-prompt.md](host-feedback-cursor-prompt.md) | Planning reference; actual shared feedback execution is task 0032 |
| [host-filters-cursor-prompt.md](host-filters-cursor-prompt.md) | Planning reference; actual filter execution is task 0033 |
| [host-design-staging-handoff.md](host-design-staging-handoff.md) | Owner authorized staging review; application implementation must precede Render deploy |
| [host-filter-audit.md](host-filter-audit.md) | Targeted host-filter audit complete; uniform controls with domain-specific fields |
| [invoice-address-check.md](invoice-address-check.md) | Code distinction checked; current-source legal verification blocked by network |
| [guest-guide.md](guest-guide.md) | Approved 2026-10-24. Guest guide, imports and guest bot; Phase 1 briefs 0341-0294 |
| [stay-fee-remittance/PLAN_STAY_FEE_REMITTANCE.md](stay-fee-remittance/PLAN_STAY_FEE_REMITTANCE.md) | Built. Host-only, optional per property (rate 0 by default) |
| [PLAN_GUEST_INVOICE_FEATURE.md](PLAN_GUEST_INVOICE_FEATURE.md) | Built. Standalone host-only invoice builder (the filename is historical) |
| [stay-only-invoices.md](stay-only-invoices.md) | Approved 2026-10-08. Invoices only for a stay; briefs 0019, 0020 |
| [posthog-analytics.md](posthog-analytics.md) | Approved 2026-10-10. PostHog Cloud EU replaces Umami and the in-app funnel. Briefs 0033–0036 |
| [invoice-design/](invoice-design/invoice_pdf_reference.py) | Reference for `App/app/invoice_pdf.py`, plus sample PDFs |
| [stay-fee-remittance-design/DESIGN.md](stay-fee-remittance-design/DESIGN.md) | Design for the remittance PDF |

New plans: `docs/plans/<short-name>.md`, written by the orchestrator ([workflow](../context/workflow.md#flow)). They end with an ordered brief list (`docs/tasks/NNNN-*`). Composer runs PostHog briefs 0033–0036 from [posthog-analytics.md](posthog-analytics.md).
