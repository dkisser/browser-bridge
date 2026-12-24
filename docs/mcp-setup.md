# Browser Bridge MCP Setup

Browser Bridge exposes an MCP server over Streamable HTTP so agents can control browsers directly.

**This is one of two equivalent interfaces.** Agents that can run a shell and load the browser-bridge skill (Claude Code, Kimi Code, and similar) are better served by the `bridge` CLI, the primary documented path; this MCP server exists for clients without that ability (Claude Desktop, Cursor). MCP callers do get one extra: learned site cards are injected into `navigate`/`snapshot` results automatically, where CLI callers pull them with `bridge memory show <host>` (ADR-0027).

## Start the server

The MCP endpoint is served by the control plane, which runs as part of the services:

```bash
bridge service up
```

The MCP endpoint is available at `http://localhost:3003/mcp`.

## Claude Desktop

Add to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "browser-bridge": {
      "transport": "streamableHttp",
      "url": "http://localhost:3003/mcp"
    }
  }
}
```

## Cursor

Add to Cursor MCP settings:

```json
{
  "mcpServers": {
    "browser-bridge": {
      "transport": "streamableHttp",
      "url": "http://localhost:3003/mcp"
    }
  }
}
```

## Environment variables

| Variable | Default | Description |
|----------|---------|-------------|
| `BRIDGE_MCP_PORT` | `3003` | MCP HTTP port |
| `BRIDGE_MCP_HOSTNAME` | `127.0.0.1` | Bind address |
| `BRIDGE_MCP_TIMEOUT_MS` | `10000` | Default command timeout |

## Available tools

Workflow: call `list_browsers` first to pick a browser (`set_browser` when
several are online), then `tab_list` to get a valid `tab_id`. Every
tab-scoped tool below requires `tab_id: number` — use the ids reported by
`tab_list`, never guess.

| Tool | Description | Parameters |
|---|---|---|
| `list_browsers` | List connected browsers and their status. Call this first before any other tool | `timeout_ms?: number` |
| `set_browser` | Pin a browser for this MCP session. `browserId` must come from `list_browsers` | `browserId: string` |
| `tab_list` | List all open tabs — call this before any tab-scoped tool to obtain a valid `tab_id` | `timeout_ms?: number` |
| `tab_new` | Open a new tab (background by default) | `url?: string`, `active?: boolean`, `timeout_ms?: number` |
| `tab_close` | Close a tab by ID | `tab_id: number`, `timeout_ms?: number` |
| `tab_switch` | Switch to a tab by ID | `tab_id: number`, `timeout_ms?: number` |
| `navigate` | Navigate a specific tab to a URL | `url: string`, `tab_id: number`, `timeout_ms?: number` |
| `go_back` | Go back one page in browser history | `tab_id: number`, `timeout_ms?: number` |
| `go_forward` | Go forward one page in browser history | `tab_id: number`, `timeout_ms?: number` |
| `refresh` | Refresh the current page | `tab_id: number`, `timeout_ms?: number` |
| `click` | Click an element by CSS selector | `selector: string`, `tab_id: number`, `timeout_ms?: number` |
| `type` | Type text into an input | `selector: string`, `text: string`, `submit?: boolean`, `tab_id: number`, `timeout_ms?: number` |
| `select` | Select a dropdown option by value | `selector: string`, `value: string`, `tab_id: number`, `timeout_ms?: number` |
| `scroll` | Scroll the page or an element | `x: number`, `y: number`, `selector?: string` (default `page`), `tab_id: number`, `timeout_ms?: number` |
| `hover` | Hover over an element | `selector: string`, `tab_id: number`, `timeout_ms?: number` |
| `get_text` | Get the text content of an element | `selector: string`, `tab_id: number`, `timeout_ms?: number` |
| `get_html` | Get the raw inner HTML of an element | `selector: string`, `tab_id: number`, `timeout_ms?: number` |
| `snapshot` | Default auto returns verified recommendations with page context or an interactive tree. Force interactive for refs and full for text runs | `selector?: string`, `filter?: auto\|interactive\|full`, `max_chars?: number`, `tab_id: number`, `timeout_ms?: number` |
| `screenshot` | Capture a PNG screenshot of a tab (returns image content) | `tab_id: number`, `timeout_ms?: number` |
| `pageinfo` | Get title, URL, and active status of a specific tab | `tab_id: number`, `timeout_ms?: number` |
| `wait_element` | Wait for an element to appear | `selector: string`, `tab_id: number`, `timeout_ms?: number` |
| `wait_navigation` | Wait for page navigation to complete | `tab_id: number`, `timeout_ms?: number` |
| `memory_list` | List every host with a learned site card (read-only; does not touch the browser) | — |
| `memory_feedback` | Report an observed outcome | `operation_id`, `outcome` (`success\|invalid\|not_applicable\|unknown`), optional generic `purpose` |
| `memory_search` | Find site strategies | `host`, optional `tab_id` and `query` |
| `memory_show` | Show what was learned about one host: the site card resolved against the last page recorded, then any human-written site guide | `host: string`, `raw?: boolean` |
| `batch` | Run several commands in one round trip, in order, under one budget | `commands: array` (each `command: string`, `tab_id?: number`, `params?: object`), `timeout_ms?: number` |
| `batch_cleanup` | List or delete the batch result files on disk (read-only unless asked to delete; does not touch the browser) | `batch_id?: string`, `all?: boolean` |

Every browser-control tool above accepts an optional `timeout_ms` argument. The memory tools run in the control plane. Use `memory_search` with a host and an observed tab to request live read strategies. A recommendation without a Recall ID is advice only.

For a single `snapshot`, `get_text` or `get_html`, pass `recall_id` in place of the selector and filter. Preserve the tab ID. Every single read also reports `learning_eligibility` (`candidate`, `recall_only` or `none`) with a safe `learning_reason`; `candidate` can be saved as a new strategy, while `recall_only` only reports feedback on an existing recall. Admitted selectors are compound structural CSS: classes, and equality tests against the standard WAI-ARIA `role` values such as `tr[role="row"]`; the attribute-presence form (`[id]`, `[data-thread-id]`) and other attribute values are rejected.

Feedback uses the returned `operation_id` and an outcome of `success`, `invalid`, `not_applicable` or `unknown`. A new strategy requires a generic `purpose` of 1–64 characters (letters including Chinese, digits, spaces and ordinary sentence punctuation; no page text, names, accounts, URLs, IDs or markup). Failures carry a stable error code (`unknown_operation`, `read_not_learnable`, `purpose_required`, `invalid_purpose`) plus `reason` and `hint` in `StructuredContent`; a purpose error can be retried with the same `operation_id`. Keep private values out of feedback. A failed read alone cannot establish invalidity.

`batch` is the exception to the timeout rule: its `timeout_ms` is the budget for
the whole batch, not for one command, and it defaults to 30 seconds rather than
the session default. Each command inside it carries its own `params` — the
parameters that command takes, spelled as the wire spells them — and at most 20
commands fit in one batch.

`memory_list` answers with `{"hosts": [...], "unreadable": [...], "truncated"?:
{"dropped": N}}` — an object rather than a bare array, because it has to be able
to name the card files that exist and do not parse without making its own output
unparseable. `unreadable` is always present and empty when there is nothing to
report; `truncated` is absent unless the listing hit its 50-row cap.

`memory_show` is the pull path — call it when you land on a known host, and
always before writing or rehearsing a routine, where no landing has happened yet
and so nothing has been injected. The refs it prints were resolved offline
against a *recorded* page, not the page in the browser now; the entry count it
prints describes the card and notes that the rendering is token-capped, so the
lines shown may be fewer than the count. A `no card for <host>` answer is normal.

The CLI equivalents are `bridge memory list` and `bridge memory show <host>
--resolve` — the flag is not optional, because without it the CLI renders the
card with no resolver and drops the site map entirely.
