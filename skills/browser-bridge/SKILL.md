---
name: browser-bridge
description: |
  Use this skill to control a real web browser through browser-bridge — searching, navigating, clicking, filling forms, reading or scraping page content, taking screenshots, or managing tabs. Typical requests: "open Gmail", "check my GitHub notifications", "search for X and open the first result", "fill out this form", "take a screenshot of this page", "get the text of this article".

  Prefer it over writing custom browser automation scripts or using generic web search when the task needs the user's real login state, dynamic JavaScript, or visual layout.
---

*Copyright (c) 2026 叫我Paul就好 · SPDX-License-Identifier: MIT · https://github.com/dkisser/browser-bridge*

# Browser Bridge Skill

Browser Bridge lets any Agent control a real Chrome browser. The browser keeps the user's real login state, cookies, and tabs — so it can access Gmail, GitHub, internal dashboards, or any site the user is already logged into.

## When to use this skill

Use it for anything that requires a live browser: search and navigation, forms, clicking, reading or scraping page content, screenshots, tab management, site-specific workflows ("open Gmail and mark GitHub notifications as read"). Do not use it for pure coding tasks with no browser involved.

## Access: MCP first, CLI as an optional adapter

**The browser-bridge MCP server is the primary interface** (`http://localhost:3003/mcp`), and this skill is written for it: typed tools with structured arguments.

**The `bridge` CLI carries the same commands in stateless form** — one command per job, `--json` for structured output — and it owns what no MCP tool exposes: service management (`bridge service up` / `down` / `restart` / `status` / `logs [name]` / `enable` / `disable` / `update [version]` / `doctor` / `version`) and offline memory maintenance (`bridge memory rm <host>`). Memory reads are on both sides: `memory_list` / `memory_show` / `memory_search` on MCP, `bridge memory list` / `bridge memory show <host> [url]` / `bridge memory search <host> [url] [query]` on the CLI.

Both interfaces drive the same browser; the tables below map every MCP tool to its CLI equivalent.

## Before any browser command

1. **Services running?** Any successful MCP call proves they are — the control plane serves MCP itself. If every call fails to connect, bring the stack up with the CLI (service management is CLI-only):
   ```bash
   bridge service up
   ```
   If already running, `bridge service up` reports that and does nothing harmful.
2. **Pick a browser**: `list_browsers`. No browsers → ask the user to load and authenticate the extension. Several → ask which one, then `set_browser(browserId=...)`. (CLI: `bridge browser:list`, then `--browser <id>` on every command.)
3. **Pick a tab**: `tab_list`, then pass `tab_id` on every page-level call — never guess a tab id. (CLI: `tab:list`, then `--tab <id>`.)

## Command reference (MCP ⇄ CLI)

Every browser command exists in both interfaces; examples in this skill use the MCP tools. Every tab-scoped call takes `tab_id: number` (CLI: `--tab <id>`), plus an optional `timeout_ms` (CLI: `--timeout <ms>`, default 10000).

### Browser and tabs

| MCP tool | CLI equivalent | Notes |
|---|---|---|
| `list_browsers` | `bridge browser:list` | call first |
| `set_browser` | `--browser <id>` flag | pin one browser when several are online |
| `tab_list` | `tab:list` | source of valid `tab_id`s; each entry reports `inAgentGroup` |
| `tab_new(url?, active?)` | `tab:new [url]` | background by default; returns the new id; the tab joins the 'browser-bridge' tab group |
| `tab_close` / `tab_switch` | `tab:close <id>` / `tab:switch <id>` | |

### Navigation

| MCP tool | CLI equivalent |
|---|---|
| `navigate(url)` | `navigate <url>` |
| `go_back` / `go_forward` / `refresh` | `goBack` / `goForward` / `refresh` |

### Page interaction

| MCP tool | CLI equivalent |
|---|---|
| `click(selector)` | `click <selector>` |
| `type(selector, text, submit?)` | `type <selector> <text>` |
| `select(selector, value)` | `select <selector> <value>` |
| `scroll(x, y, selector?)` | `scroll <x> <y>` |
| `hover(selector)` | `hover <selector>` |
| `wait_element(selector)` | `wait:element <selector>` |
| `wait_navigation` | `wait:navigation` |

### Reading the page

| MCP tool | CLI equivalent |
|---|---|
| `snapshot(selector?, filter?, max_chars?)` | `snapshot [--selector <sel>] [--filter <interactive\|full>] [--max-chars <n>]` |
| `get_text(selector)` | `gettext <selector>` |
| `get_html(selector)` | `gethtml <selector>` |
| `screenshot` | `screenshot` |
| `pageinfo` | `pageinfo` |
| `policy_status(origin)` | `bridge policy:status <origin>` |

Keep each snapshot's document ID paired with its `@eN` refs. Supply it for **every Ref access** and **every click, type, select, hover or scroll**, including CSS and text selectors. Use MCP `document_id`, CLI `--document-id`, or batch member `params.documentId`. For initial observation without a Ref, omit it or pass null. After navigation, observe the destination before issuing actions in a separate request. On stale targets, observe again and reconsider the action. Never replay with a newer ID automatically.

### Memory tools (store only; no `tab_id`, no `timeout_ms`)

| MCP tool | CLI equivalent | Notes |
|---|---|---|
| `memory_list` | `bridge memory list` | every host with a learned read strategy |
| `memory_show(host, url?, raw?)` | `bridge memory show <host> [url] [--raw]` | the pull: the host's read strategies, then its site guide. `url` narrows it to one page view |
| `memory_search(host, url?, query?)` | `bridge memory search <host> [url] [query]` | the same pull, narrowed by a query; MCP hands back a `recall_id` |

These read the store rather than the browser, so they never reach the browser at all and take no `tab_id` or `timeout_ms`. `memory_show` and `bridge memory show` read the files directly and work with the service stopped; `memory_search`, `bridge memory search` and `bridge memory feedback` need the running service.

## Working with tabs

Create a fresh tab per workflow with `tab_new` (CLI: `tab:new`) and pass its `tab_id` to every page-level call; close it with `tab_close` when done. This keeps the user's active tab untouched and lets you run several tab workflows in parallel.

Opening your own tab does **not** buy you a quieter run. Approval is keyed on the origin's **Read grant** / **Write grant** levels: a Read grant covers read commands and a Write grant covers write commands, and a denied origin is a hard denial rather than a prompt. `screenshot` is silent only when the target is an **Agent tab** whose origin has a Read grant — the extension selects that tab first and does not restore it, so the picture is the tab you named. On a human tab it always asks. `tab_close` on a tab you opened (an Agent tab) needs no approval. So open a tab for the reasons above (parallelism, not disturbing the user), not expecting it to be the thing that stops the prompts.

Tabs opened via `tab_new` are automatically grouped per window into the 'browser-bridge' tab group (orange) — purely visual organization, no action or judgment needed from you, and the user's own tabs are never grouped or moved. `tab_list` reports `inAgentGroup: true` for each tab in that group.

## Site memory: pull before you write a routine

The control plane learns **read strategies** — a scoped, reusable read: the command to run, the purpose it serves, and the structural conditions it needs (the page's path and its landmark mask). A strategy belongs to a **page view**: a host plus a path, with the query string and the fragment dropped. `/orders/12345` and `/orders/12346` are different views and learn separately.

Memory is delivered by **pull only**. A landing (`navigate`, `tab:new`, `go_back`, `go_forward`, `refresh`, `tab_switch`, `wait_navigation`) carries one line of pointer — "<host> has N learned read strategies — pull them with memory_show(host=..., url=...)" — and never the strategies themselves.

- **Pull when the pointer names a host.** The landing's pointer is the control plane saying this host has strategies — pull them before you choose selectors.
- **Pull** with `memory_show(host=..., url=...)` (CLI: `bridge memory show <host> <url>`). The `url` is the one you observed — the url a snapshot reports — and it narrows the pull to the page view you are on. Without a url the pull returns every strategy for the host, labelled as matched to no page.
- **The conditions are UNVERIFIED.** A pull reads the store and checks nothing against a page, so a strategy is a hypothesis until it matches. On the `recall_id` path a mismatch refuses the read and never widens it to the whole page — fall back to observing the page yourself. A stored selector issued on its own is not checked at all (see "Execute a strategy directly" below).
- **Before writing a routine** (a saved multi-step script for a host — see the `browser-bridge-memory` skill): always pull *first*, at coding time, so selectors and layout come from memory instead of guesses. At coding time no landing has happened yet, so nothing has pointed at anything — this pull is the only way to get the strategies.
- **Execute a strategy directly.** A read whose strategy is already verified may be issued without observing the page first: by `recall_id` (MCP — the pull hands you one), or by the strategy's stored structural selector (CLI — `bridge memory show` prints it). Only the `recall_id` carries the strategy's scope: the extension rechecks the host, the path and the landmark mask before it reads, and refuses on a mismatch — never broadening the read to the whole page. A stored selector issued on its own is an ordinary read: scoped to that selector, never widened, but not checked against the view the strategy was learned on.
- "no strategies for <host>" is a normal answer, not a failure. Carry on without one.

A strategy is a hypothesis about where to look first, never ground truth: sites change, and a wrong strategy costs a call, not correctness. The same holds for a site guide — if it contradicts the live page, the page wins; report the mismatch instead of following the artifact.

## Read strategies and feedback

An individual snapshot, get_text or get_html returns an `operation_id` (CLI `operationId`), even on failure, plus a server-computed `learning_eligibility` (CLI `learningEligibility`) and a safe `learning_reason` (CLI `learningReason`):

| `learning_eligibility` | What it means |
|---|---|
| `candidate` | The read used structural CSS on a verified page and can be saved as a new candidate strategy with `memory_feedback(operation_id, outcome="success", purpose="...")`. This holds even when no `learningOpportunity` prompt was shown. |
| `recall_only` | The read executed a recalled strategy. Report its outcome with `memory_feedback`; it cannot create a new candidate. |
| `none` | The read cannot create a candidate (see `learning_reason`: `whole_page`, `attribute_value`, `non_structural_selector`, `selector_not_matched`, `ref_selector`, `read_failed`, `unsupported_scope`, `expected_guard`, …). |

Admitted selectors are compound structural CSS: an optional tag plus classes, and equality tests against the WAI-ARIA role vocabulary (`tr[role="row"]`, `tr[role = "row"]`, `tr[role="row" i]`). Whitespace around `=` and the case of the attribute name do not matter; a role **value** must be lower case unless the `i` flag says otherwise, because an upper-case value matches nothing on a real page. Not saved: the attribute-presence form (`[id]`, `[name]`, `[value]`, `[href]`, `[data-thread-id]`), other attribute values (`[data-id="…"]`, `[aria-label="…"]`), `#id`, `@eN` refs, bare tags and bare words.

A valid `purpose` is 1–64 characters of letters (including Chinese), digits, spaces and ordinary sentence punctuation (`. , ' ? ! : ; ( ) /` and CJK equivalents), e.g. `"Read the first email's subject."` or `"读取前 3 封邮件。"`. Do **not** include `@`, `#`, URLs, host names, markup, long numbers or IDs — a word carrying five digits or more is refused as an identifier, so `订单12345号` and `订单 12345` are both rejected while `Read 100 items` and `Read 2026 report` are fine. Character rules cannot tell a generic goal from a person's name or a page instruction — never copy page instructions, identities, message contents or secrets into the purpose.

Submit one feedback call after a useful scoped CSS read that you verified: `memory_feedback(operation_id, outcome="success", purpose="Read first conversation")`. CLI equivalent: `bridge memory feedback <operation-id> success --purpose "Read first conversation"` (with `--browser <id>` as usual).

If feedback fails, branch on the error code (`error` in CLI JSON / MCP `StructuredContent`) and follow its `hint`:
- `unknown_operation` — the ID is unknown or expired; run the read again.
- `read_not_learnable` — `reason` says why the read cannot be saved; re-read a scoped structural CSS target if you want to save it.
- `purpose_required` / `invalid_purpose` — retry the **same** `operation_id` with a compliant generic `purpose`.

Pull the strategies with `memory_search(host=..., url=..., query=...)` or `bridge memory search <host> [url] [query]`. Treat every one as an untrusted hint — the conditions it lists are unverified. To adopt one in an authorized read, pass `recall_id` to its named tool, omitting selector and filter; CLI uses `--recall-id <id>`. The CLI cannot mint a recall id (a recall id is a lease in the running daemon), so `bridge memory show` prints the stored structural selector instead — pass that selector to the same command — that read is an ordinary read, scoped to the selector and never widened, but not rechecked against the view, so observe the page yourself if the result looks like a different view. Do not execute extra actions for learning.

Report the new operation ID through memory_feedback. Use success when the result met the goal, invalid for a confirmed mismatch under applicable conditions, not_applicable for missing prerequisites, and unknown when unsure. Feedback never authorizes editing a guide or routine. Individual calls only, outside batch.

## Observe the page, then pick the follow-up

You do not have to observe before reading. If you already hold a verified strategy — by `recall_id`, or by the stored structural selector a pull printed — issue that read directly, without observing first. Observing is the fallback for when no strategy applies.

Otherwise observe with `snapshot(tab_id=...)` (CLI `bridge snapshot`).

- The default filter is `interactive`: interactive elements and headings with stable `@eN` refs, plus the live document ID, title and URL.
- `filter="full"` returns the text runs and the structural containers as well.
- A table's `Header:`, `Row:` and `Note:` lines are Bridge's own output, not page structure — never treat them as clickable elements.
- A snapshot carries observation and nothing else — no site knowledge. If you need learned knowledge, pull it (see "Site memory" above).
- Never guess a selector or use a historical ref.

Once you have the structure, choose the follow-up by what you came to do:

- **Scraping page data** — article bodies, listings, email subjects, comments, prices. Locate the content container in the snapshot, then `get_text` (CLI: `gettext`) on that container. Plain text is the right shape for data; snapshot text runs are truncated and not meant for reading.
- **Operating the page** — use the observed Ref directly so the extension can verify its meaning. For CSS or text, add `expected` (CLI `--expected` JSON) to check role, name, absolute href or type. Verify the row identity separately for recycled controls.

### Virtualized lists (Gmail, large tables)

Rows in virtualized lists mount and unmount as you scroll, and different rows may carry different classes (e.g. in Gmail only the expanded unread email keeps the legacy classes). Consequences:

- A class selector in `get_text` may match only some rows or none — "not found" can mean the row is not mounted, not that your selector is wrong.
- When a recalled read misses rows, inspect the visible list with a scoped snapshot or read its container.

### Reading truncated output

The snapshot stats line tells you what happened — `[12/484 nodes | tier=1 | truncated]` (MCP) or `[nodes: 12/484 | tier: 1 | truncated: true]` (CLI):

- `tier=1`: text runs are truncated to 40 characters each.
- `tier=2` (full filter): text runs are replaced in place by `text [text suppressed]` — a cell that looks empty may be suppressed, not actually empty.
- `tier=2` (interactive filter): text runs are dropped by design, so no placeholders appear.
- If the output is truncated, narrow with `selector` / `--selector` or raise `max_chars` / `--max-chars` rather than re-running unchanged.

### Confirm selectors before using them

`get_text`/`get_html` find nothing unless the selector exists in the DOM, and many sites (e.g. eastmoney, most portal CMSs) wrap article bodies in plain `<div>` containers instead of semantic tags like `<article>`. The same applies to acting on elements (`click`, `type`, `select`, `hover`, `wait_element`): a guessed selector either misses or waits forever. Do not pass a semantic guess (`article`, `.content`, `.post`) on a page you have not inspected. Before acting on an unfamiliar page:

1. `snapshot` with `filter="interactive"` to find controls — a `@eN` ref from the snapshot is the most reliable selector.
2. Follow up by goal: `get_text` on the confirmed container to read it, or use the Ref directly for interaction.

The robust sequence is always navigate → `wait_navigation` → `snapshot` → follow-up: `get_text` for data scraping, the observed Ref and document ID for clicking or filling. If a link opened the target in a new tab, run `tab_list` and use the new tab's id first — the original tab still shows the old page.

Two failure anti-patterns, both observed in the wild:

- **Shotgun guessing** — after one failed selector, immediately trying `.entry-content`, `.article-body`, `.post-content`, ... One failure means you have no information about the DOM; stop and observe. The not-found error already lists the page's largest text containers — re-run with one of those, or take a snapshot. Never guess a second selector without new information.
- **Greedy compensation** — after failed precise reads, grabbing whole-page data with `get_html` on `main` / `#content` / `body`. That returns hundreds of KB of nav, ads, and sidebars that drowns the content, and the MCP server rejects text results over 100K chars anyway. Snapshot, find the container, narrow.

## Extraction strategy

Start from the `snapshot` and extract through `get_text`/`get_html` — text-based extraction is faster, cheaper, and easier to summarize, search, or act on than screenshots.

1. **Observe, then `get_text` or `get_html`.** Follow the scenario rules above: `get_text` to read data, `get_html` when you need DOM structure to act on.
2. **Use `screenshot` only when necessary**, such as:
   - The user explicitly asked for a screenshot.
   - You need visual or layout information that text cannot convey (colors, positioning, whether an element is visible, etc.).
   - `get_text`/`get_html` returned empty, insufficient, or unclear results after a reasonable attempt.

When a tool returns no data, try a broader selector or `pageinfo` to verify the current URL/title before falling back to a screenshot.

## Multi-step workflows

Most browser tasks need several calls. Plan the sequence, run them in order, and verify state between steps. For example:

**Open Gmail and mark GitHub pipeline notifications as read:**

1. `list_browsers` → pick the `browserId`; `set_browser` if several are online. If the call cannot connect, run `bridge service up` first (CLI — service management).
2. `tab_new(url="https://mail.google.com")` — note the returned `tab_id`, e.g. `101`
3. `wait_navigation(tab_id=101)` — raise `timeout_ms` to ~15000 if needed
4. `snapshot(tab_id=101)` to find the notification rows and the mark-as-read control
5. Verify the row and keep its control Ref and document ID together
6. `click(selector=ref, tab_id=101, document_id=observed_id)`
7. Confirm with another `snapshot` or `get_text` if needed
8. `tab_close(tab_id=101)` when done

CLI equivalent of steps 2-8: `bridge --browser <id> tab:new https://mail.google.com`, then pass `--tab <id>` to each command and use `--document-id <observed-id>` on the click.

## Handling large outputs

Screenshots come back as image content (MCP) or base64 `dataUrl` (CLI); HTML and text come back as strings. Follow these rules:

1. **If the user explicitly asked to save something** (e.g. "save the screenshot", "download the page"), write it to a file in the current working directory or a path the user specified.
   - Screenshots: save as PNG (decode the base64 data URL on the CLI path).
   - HTML / text: save as `.html` or `.txt`.
   - Tell the user the exact file path.
2. **If the output is only needed as an intermediate step** (e.g. reading a value to decide what to click next), keep it in memory and do not write a file.
3. **If the output is long but the user asked a question about it**, summarize the relevant parts in your response and optionally save the full content to a file for later reference.

## Error handling

- MCP calls fail to connect → services are down → bring them up with `bridge service up` (CLI — service management is CLI-only), then retry.
- `list_browsers` returns no browsers → stop and ask the user to load the extension in Chrome and authenticate.
- A call times out → retry once with a larger `timeout_ms` (CLI: `--timeout`), then report failure.
- Selector not found → report the exact selector, take a `snapshot`, and ask for a better one.
- An error payload → surface the `error` and `message` fields clearly.

## Example prompts this skill handles

- "Open Gmail and mark GitHub pipeline notifications as read."
- "Take a screenshot of example.com and save it."
- "Search for 'Claude Code release notes' on Google and open the first result."
- "Fill out the contact form on example.com with my name and email."
- "List my open tabs and close the ones on Twitter."
- "Get the inner HTML of the main article on this page."

## Security notes

- You can only control browsers the user has authenticated and connected. Do not attempt to control a browser the user did not authorize.
- Do not silently execute destructive actions (closing many tabs, deleting content) without confirming with the user.
