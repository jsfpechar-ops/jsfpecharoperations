# UbyHost MCP Server (Model Context Protocol)

UbyHost exposes a native Go MCP server (`protocolVersion: 2025-03-26`, JSON-RPC 2.0) so MCP-compatible clients such as **Claude Desktop**, **Cursor**, **ChatGPT**, and custom agents can inspect and operate a host workspace using the same 4-tier permission and privacy boundaries as Havel Copilot.

## Transports

### 1. Remote Streamable HTTP (`POST /mcp` on `ubyhost-web`)

Enable in `.env` on the server:

```env
UBYHOST_MCP_ENABLED=1
# Comma-separated owner_user_id:secret pairs (secret >= 16 chars)
UBYHOST_MCP_TOKENS=1:replace-with-a-long-random-secret
```

Client configuration (Cursor / Claude):

```json
{
  "mcpServers": {
    "ubyhost": {
      "url": "https://app.ubyhost.com/mcp",
      "headers": {
        "Authorization": "Bearer replace-with-a-long-random-secret"
      }
    }
  }
}
```

### 2. Local Stdio CLI (`go/cmd/ubyhost-mcp`)

Build once from `go/`:

```bash
go build -o ubyhost-mcp ./cmd/ubyhost-mcp
```

Client configuration:

```json
{
  "mcpServers": {
    "ubyhost": {
      "command": "/path/to/ubyhost-mcp",
      "args": ["--owner-id=1"],
      "env": {
        "UBYHOST_DATABASE_URL": "postgres://...",
        "UBYHOST_PUBLIC_BASE_URL": "https://app.ubyhost.com"
      }
    }
  }
}
```

## Capabilities

- **Tier 0 Read Tools (auto-run, PII-minimized):** `list_properties`, `search_stays`, `get_stay_detail`, `list_invoices`, `get_invoice_readiness`, `list_cleaning`, `get_stay_fees_summary`, `list_alerts`, `get_calendar_status`, `get_door_codes`, `list_guest_questions` (Leon), `list_property_guide_cards` (Leon), `search_guide`.
- **Tier 1 & Tier 2 Action Proposals (`propose_action_plan` -> `confirm_action_plan` / `cancel_action_plan`):** `create_stay`, `update_stay`, `create_cleaning`, `dismiss_cleaning`, `prepare_invoice_draft`, `prepare_stay_fee_draft`, `sync_calendars`, `update_property_notes`, `resolve_alert`, `show_guest_link`, `cancel_stay`, `regenerate_pin`, `queue_door_code`, `revoke_door_code`. `confirm_action_plan` requires explicit `confirm: true` and single-use atomic claim. Invoices and stay fees always open as drafts. **`cancel_stay`** (here and in Havel Copilot) cancels the reservation and calls `LockGuestAccess` so an old guest link cannot reopen the stay.
- **Tier 3 Hard-Blocked in Go:** Direct UbyPort police filing/amending, direct invoice finalization, account deletion, password/2FA changes, and raw guest passport/ID number retrieval.
- **Resources:** `ubyhost://workspace/overview`, `ubyhost://workspace/properties`, `ubyhost://workspace/alerts`, `ubyhost://workspace/stay-fees`, `ubyhost://workspace/guest-questions`.
- **Prompts:** `daily_host_briefing`, `draft_stay_invoice`, `audit_leon_guest_qa`.
