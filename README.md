<p align="center">
  <img src="./docs/assets/logo.png" alt="Browser Bridge Logo" width="160" />
</p>

<h1 align="center">Browser Bridge</h1>

<p align="center">
  <a href="#-features">Features</a> •
  <a href="#-quick-start">Quick Start</a> •
  <a href="#-install">Install</a> •
  <a href="#-token-efficient-by-design">Token Efficiency</a> •
  <a href="#-use-via-cli">CLI</a> •
  <a href="#-use-via-mcp">MCP</a> •
  <a href="#-architecture">Architecture</a> •
  <a href="./README_CN.md">中文</a>
</p>

<p>
  <strong>Browser as a Tool for Any Agent: </strong>Let any AI agent, LLM, or script control your local browser.
  Use the included CLI, the Claude Code skill, or any integration that speaks the bridge protocol.
  Your sessions, cookies, and credentials stay local.
</p>



<p align="center">
  <img src="./docs/assets/promo-demo.gif" alt="An agent driving Gmail through Browser Bridge, with the token cost of a full page compared against reading the containers it needs" width="720" />
  <br />
  <em>Browser as a tool for any agent — in 15 seconds</em>
</p>

<p align="center">
  <strong>One-line pitch:</strong> Browser Bridge turns your local Chrome into a reusable tool for any agent.
  One browser, any LLM, script, or terminal command — while keeping your data local.
</p>

---

## ✨ Features

- 🤖 **Agent-ready interface** — one bridge protocol, consumed via CLI, Claude Code skill, or custom integration.
- 🔒 **Local session, local control** — reuse your logged-in browser; no cloud browser or cookie sync needed.
- 🔗 **MCP server** — Streamable HTTP MCP server exposes browser tools to Claude Desktop, Cursor, and other MCP clients.
- 🎯 **Token-efficient reads** — observe-first snapshots, targeted container reads, and hard output caps keep page noise out of your agent's context window.
- 🧠 **Learns how each site works** — the control plane keeps a per-host *site card* built from what your agent actually did, and hands it back the next time the agent lands there: which container holds the content, which calls have already failed on that site, and which sequences have worked. No extra tool call, no new tool — it rides along on the result you were going to get anyway. See [Self-learning](#-self-learning).

---

## 🚀 Quick Start

### 1. Install the bridge and extension

```bash
curl -fsSL https://github.com/dkisser/browser-bridge/releases/latest/download/install.sh | bash
```

Load `~/Browser-Bridge/extension/` as an unpacked extension in Chrome. The bridge services start automatically. Requires Chrome 114 or later (the version that shipped the `sidePanel` API).

To get approval reminders while you work in another app, turn on **Approvals → Desktop notifications** in the side panel and grant Chrome’s optional notification permission. The notification shows the pending approval count without site or action details. Click it to review requests in Chrome 116+, or open Browser Bridge manually in Chrome 114–115. Pin the extension to keep its badge visible.

### 2. Send your first command

```bash
# List the connected Chrome instance
bridge browser:list

# Open a new tab and use its id for subsequent commands
bridge --browser <browser-id> tab:new https://github.com
bridge --browser <browser-id> --tab <tab-id> wait:navigation
```

That’s it. The command travels from CLI → bridge-core → Chrome extension → browser.

### 3. Use it from any agent

The `bridge` CLI is just one consumer of the bridge protocol. Browser Bridge ships with a ready-to-use Claude Code skill in [`./skills`](./skills/browser-bridge/SKILL.md), and anything that can open a WebSocket — for example, an MCP server you build, a custom SDK, or another agent framework — can send commands the same way.

For step-by-step usage, see [Use via CLI](#-use-via-cli) and [Use via MCP](#-use-via-mcp) below.

---

## 📦 Install

### Option A: One-line installer (recommended)

```bash
curl -fsSL https://github.com/dkisser/browser-bridge/releases/latest/download/install.sh | bash
```

The installer downloads the runtime, exposes `~/Browser-Bridge/extension/` as a symlink for Chrome, and starts the bridge services. You only need to load the unpacked extension in Chrome.

On macOS, the installer also enables login auto-start: a per-user LaunchAgent runs the services under a supervisor, so they start when you log in and are restarted automatically if they crash. To disable this, pass `--no-autostart` or run `bridge service disable` later (`bridge service enable` turns it back on).

To reinstall the same version, pass `--force`. To install a specific version, set `BB_VERSION=vX.Y.Z`.

### Option B: One-line installer with Claude Code skill

If you already have [Claude Code](https://claude.ai/code), clone the repo and run the installer from the project root with `--with-skills` to install Browser Bridge plus the ready-to-use skill in `./skills`:

```bash
git clone https://github.com/dkisser/browser-bridge.git
cd browser-bridge
./install/install.sh --with-skills
```

Use `--skills-dir <path>` if you want to install skills somewhere other than `~/.claude/skills/`. Use `--no-skills` to explicitly skip skill installation.

By default, the curl installer does **not** install skills; use `--with-skills` when you want them.

### Option C: Build from source (contributors only)

See the [Development](#-development) section below. You only need this if you are contributing to Browser Bridge.

---

## 🎯 Token-Efficient by Design

Agents pay for every character that enters the context window — and noise costs double, spending tokens itself while crowding out signal the session will need later. Browser Bridge treats token efficiency as a design constraint: every read is filtered before it reaches the model.

The tools enforce three mechanisms instead of leaving them to the model's judgment:

Use the **documentId** from the original snapshot for DOM actions and all Ref reads (CLI `--document-id`, MCP `document_id`, batch `params.documentId`). After navigation take a fresh snapshot. Upgrade the extension and client together.

1. **Observe first.** A single `snapshot` defaults to `auto`. A live match for verified knowledge returns `mode: context` with read recommendations. Otherwise it returns an interactive tree. Use `--filter interactive` for guaranteed refs or `--filter full` for text runs. Consumers expecting a `snapshot` string should request a tree explicitly.
2. **Read the container, not the page.** Follow an `@eN` ref, or a candidate container from an error message, and `get_text` only the node that holds the signal. Rendered text also skips hidden subtrees, scripts, and styles.
3. **Hard caps as guardrails.** Results over 100K characters are rejected before they can enter the context window; the rejection reports the exact size, so even a failed dump teaches the model to read narrower.

Measured on 2026-09-15 against a logged-in Chrome (JS string length):

| Page | Full-page HTML | Signal needed | Ratio | Snapshot cost |
|---|---|---|---|---|
| Eastmoney article | 169,318 | 2,318 (article body) | 1:73 | 8,154 |
| GitHub notifications | 303,176 | 364 (notification list) | 1:833 | 3,312 |
| Gmail inbox | 324,078 | 546 (email list) | 1:594 | 2,982 |

The full-page HTML of all three exceeds the 100K cap and would be rejected outright — the signal is 0.1–1.4% of the raw page. Filtering is lossy by design, but the page stays live in your browser, so anything screened out can be re-read at finer granularity at any time.

For the full analysis — why full-page dumps fail, how virtual lists distort the DOM, and the two recurring failure modes — see [docs/saving-tokens.md](docs/saving-tokens.md).

---

## 🖥️ Use via CLI

The `bridge` CLI controls a connected Chrome instance through the bridge-core control plane.

### Global options

```bash
bridge --browser <browser-id> [options] <command>
```

| Option | Description | Default |
|---|---|---|
| `--browser <id>` | Target browser instance (required for most commands) | — |
| `--tab <id>` | Target tab id (all page-level commands require this) | `0` |
| `--server <url>` | Control plane URL | `ws://localhost:3001` |
| `--timeout <ms>` | Command timeout | `10000` |
| `--json` | Output structured JSON instead of human-readable text | — |

### Common commands

```bash
# Service management
bridge service up
bridge service down
bridge service status
bridge browser:list

# Tab management
bridge --browser <browser-id> tab:new https://github.com
bridge --browser <browser-id> tab:list
bridge --browser <browser-id> tab:switch <tab-id>
bridge --browser <browser-id> tab:close <tab-id>

# Navigation and interaction
bridge --browser <browser-id> --tab <tab-id> navigate https://github.com
bridge --browser <browser-id> --tab <tab-id> snapshot
bridge --browser <browser-id> --tab <tab-id> --document-id <snapshot-id> click "button.login"
bridge --browser <browser-id> --tab <tab-id> --document-id <snapshot-id> type "input#search" "browser bridge"
bridge --browser <browser-id> --tab <tab-id> gettext "h1"
bridge --browser <browser-id> --tab <tab-id> snapshot
bridge --browser <browser-id> --tab <tab-id> screenshot

# Learned site cards
bridge memory list
bridge memory show <host>
```

### Batch commands — one round trip, many commands

Send N independent commands in a single envelope. They run in order, share one
budget (30s by default), and come back as one result per command:

```bash
bridge --browser <browser-id> --timeout 30000 batch '[
  {"command":"navigate","tabId":12345,"params":{"url":"https://github.com"}},
  {"command":"snapshot","tabId":12345,"params":{"filter":"interactive"}},
  {"command":"gettext","tabId":12345,"params":{"selector":"h1"}}]'
```

At most 20 commands per batch; `tab:new`, `tab:close` and a nested batch are
refused. A result too large to return is written to a file instead of failing —
list and remove those with `bridge batches ls` / `bridge batches rm`.

What it buys is **fewer agent round trips**, not a faster bridge: see
[Batch commands](docs/batch-commands.md) for the usage guide and the performance
measurement.

### Example workflow

```bash
# 1. Start services and find a connected browser
bridge service up
bridge browser:list

# 2. Open a tab and capture its id
bridge --browser <browser-id> tab:new https://news.ycombinator.com
# => {"tabId": 12345, ...}

# 3. Drive that tab explicitly
bridge --browser <browser-id> --tab 12345 gettext "a.title"
bridge --browser <browser-id> --tab 12345 snapshot
bridge --browser <browser-id> --tab 12345 --document-id <snapshot-id> click "a.title"
bridge --browser <browser-id> --tab 12345 wait:navigation
```

See `bridge --help` for the full command list.

---

## 🧠 Self-learning

Agents rediscover the same site over and over. The motivating failure here was
real: an agent working Gmail burned dozens of round-trips guessing selectors
that did not exist, and would have done it again on the next visit. This feature
makes the second visit cheaper than the first.

Everything happens in the control plane. When the agent lands on a host it has
seen before, it gets a short labelled card — injected into the `navigate` result
on the MCP path, pulled with `bridge memory show <host>` on the CLI path
(ADR-0027):

```
[learned site patterns] mail.example.com
Observed to fail here (do not repeat):
  - element_not_found on gettext with "[data-message-subject=\"…\"]" (4x)
```

and the first `snapshot` after it carries the site map — which container on
*this* page holds the content, with refs resolved against the page in hand:

```
Site map (checked against this page):
  - text container · list [Inbox] → @e12 (6x)
  - text container · toolbar [Mailbox actions] → @e7 (6x)
```

A few things worth knowing before you rely on it:

- **It is advice, not a command.** A card never replaces the agent's own reading
  of the page. A site that redesigns itself makes the card go stale, the agent
  is told so, and it falls back to looking — a stale card costs calls, never
  correctness.
- **Nothing about your browsing is written down in the clear.** The record is
  structural: commands, outcomes, and the page's shape (roles, truncated
  labels, one attribute and a ref per node). No page text, no page title, no
  typed input, and not a query string — a URL is kept down to scheme, host and
  path, and a selector is kept down to its shape, so
  `[data-message-subject="Standup notes"]` is recorded as
  `[data-message-subject=…]`. That is a real trade and it is the right way round:
  "a data-message-subject selector does not resolve here" is the lesson, and it
  holds for the next message too, where the literal would not. The one number
  added per read is how many characters came back, which is what lets the card
  rank containers by whether they are worth reading.
- **A card is only created from evidence.** A host with no observed failure and
  no confirmed read gets no card, so wandering through twenty sites leaves
  twenty no cards.
- **Cards update themselves, and every revision is kept.** `bridge memory
  history <host>` shows what changed and what evidence caused it.
- **Opt out by deleting the card**, or the whole `data/` directory. The store is
  plain files under `~/.browser-bridge/data/` and nothing is ever uploaded — with
  one explicit opt-in exception: setting `BRIDGE_MEMORY_API_KEY` enables card
  compression, which sends the rendered card (site structure, never the trace)
  off-machine to your configured OpenAI-compatible endpoint (ADR-0022). The
  endpoint must be `https://`; a local proxy is the one case that needs
  `BRIDGE_MEMORY_ALLOW_INSECURE=1` to say so out loud. A reply that tries to
  hand back a ref, impersonate a card section, or open one of its own is
  discarded rather than stored — the endpoint is untrusted even when you chose
  it.

```bash
bridge memory list                    # every host with a card
bridge memory show mail.example.com   # exactly what the agent is told
bridge memory show mail.example.com --resolve  # ...and the site map, resolved
bridge memory history mail.example.com # what changed, and why
bridge memory learn                   # run the learner now instead of waiting for idle
bridge memory rm mail.example.com     # forget a site
```

`bridge memory learn` writes the same store the daemon owns, so it only runs while
the service is stopped (start it again afterwards). While the service is running it
learns on its own after idle; the command says so rather than opening a second
writer beside it (ADR-0048).

`--resolve` exists because plain `show` cannot print the site map: the map's refs
are only meaningful against the page they were resolved from, and a bare `show`
has no page. `--resolve` reads the last one out of the trace, so it works with
the service stopped — and it labels what it did. The refs it prints are real, and
they are **not** valid for whatever is in your browser right now (ADR-0026).

Curated knowledge sits beside the machine's cards: the `browser-bridge-memory`
skill lets an agent record what a card cannot learn — *why* steps are ordered,
which banner to dismiss first — as per-host **site guides**
(`~/.browser-bridge/data/guides/<host>.md`), and crystallize a flow that has
become fixed into a replayable **routine**
(`~/.browser-bridge/data/routines/<host>/`). Guides and routines are written at
the human's request, never auto-generated (ADR-0028).

### Is it actually worth anything?

`bridge memory bench` measures that, in two halves that answer different
questions. It is a development harness, not part of the shipped binary: build
with `-tags bench` (or `go -C apps/bridge-core run -tags bench ./cmd/bridge
memory bench …`) to use it (ADR-0048).

```bash
# Deterministic: a synthetic page with the same difficulty as the real one,
# driven through the real learner. Same numbers every run.
bridge memory bench run

# Live: you run a task in your agent, report one line back. Call and failure
# counts are read out of the trace — not counted by hand.
bridge memory bench record --host news.google.com \
  --task "find todays top story" --ok --card used
bridge memory bench report
```

The fixture run reports about two calls saved per task on a page with four
plausible containers, plus one rejected call the failure list prevents. That is
not a large number, and it is the honest one: the pseudo-tree already tells an
agent how to find a *named control*, so what a card adds is knowing *which of a
page's several readable containers is the one worth reading*. The smallest
saving in the table is the control-finding task, deliberately — it is there to
keep the claim from growing past what was measured. The decisions are in [ADR-0018](docs/adr/0018-structural-trace.md) through
[ADR-0022](docs/adr/0022-optional-model-call-for-compression.md), and what
building and measuring them changed is in
[ADR-0023](docs/adr/0023-a-card-carries-no-handles.md),
[ADR-0024](docs/adr/0024-site-card-as-implemented.md) and
[ADR-0025](docs/adr/0025-what-the-baseline-taught.md); how recall reaches the CLI
path and how curated knowledge sits beside the card is in
[ADR-0027](docs/adr/0027-the-cli-recalls-by-pull.md) through
[ADR-0029](docs/adr/0029-crystallization-starts-as-cli-scripts.md) — decision records here are
append-only, so corrections land in a new file rather than in the one they correct.
[docs/adr/README.md](docs/adr/README.md) has the full index.

---

## 🤖 Use via MCP

Browser Bridge exposes a [Streamable HTTP MCP server](docs/mcp-setup.md) inside `bridge-core` (3003 by default) for MCP-only clients such as Claude Desktop or Cursor — agents that can run a shell and load the skill are better served by the CLI above. Once `bridge service up` is running, add `http://localhost:3003/mcp` to any MCP client that supports Streamable HTTP.

### Start the MCP server

```bash
bridge service up
```

The MCP endpoint is available at `http://localhost:3003/mcp`.

### Configure your MCP client

Any MCP client that supports Streamable HTTP can connect to Browser Bridge. Add the following server entry to your client's `mcpServers` configuration:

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

Where to put this block depends on your client:

| Client | Configuration location |
|---|---|
| **Claude Desktop** | `claude_desktop_config.json` |
| **Claude Code** | project-level `.claude/mcp.json` or user-level `~/.claude/mcp.json` |
| **Cursor** | Cursor MCP settings, typically `.cursor/mcp.json` |
| **Codex (OpenAI)** | `~/.codex/config.json` under `mcpServers` |
| **Cline / Windsurf / others** | the client's own MCP server settings in the same JSON shape |


---

## 🏗️ Architecture

```
┌─────────────┐                                   ┌─────────────────┐
│  CLI / MCP   │ ───▶  bridge-core  (single ────▶  │  Chrome         │
│             │         process: WebSocket          │  Extension      │
└─────────────┘         control plane on           └─────────────────┘
                        3001, MCP on 3003,
                        extension bridge on 3002)
```

| Layer | Component | Role |
|-------|-----------|------|
| Inbound adapters | CLI / MCP | Agent-facing entry points — see `CONTEXT.md`. Both connect to bridge-core. |
| Control plane | bridge-core | Routes commands to the extension. Listens on 3001 (WebSocket), 3002 (extension), 3003 (MCP) — three loopback ports in one process. |
| Browser | Chrome Extension | Receives messages and executes browser actions. |

See [`docs/architecture-diagram.html`](./docs/architecture-diagram.html) for the full diagram.

---

## 🛠️ Development

> The steps below are for contributors/developers only. End users do not need to install `bun` or `git`.

Use `./scripts/bun.sh` from the repository root to run the Bun version pinned in [`.bun-version`](.bun-version). CI reads the same file.

```bash
# 1. Install dependencies
./scripts/bun.sh install

# 2. Start the control plane (bridge serve: CLI/WebSocket/MCP + extension bridge)
./scripts/bun.sh run dev:core

# 3. In another terminal, build the extension
./scripts/bun.sh run dev:extension

# 4. Load apps/extension/dist/ as an unpacked extension in Chrome

# 5. Run the CLI
./scripts/bun.sh run cli
```

---

## 📂 Project Structure

```
Browser-Bridge/
├── apps/
│   ├── bridge-core/    # Single Go binary: cmd/bridge (CLI + hidden serve control plane), internal/{app,cli,core,http,ws}
│   └── extension/      # Chrome Extension (Manifest V3, Vite)
├── packages/
│   └── shared/         # Shared constants and utilities
├── install/            # One-line installer scripts
└── docs/               # Architecture diagrams and guides
```

---

## 🧰 Tech Stack

- **Control plane & CLI runtime**: Go 1.27 (`apps/bridge-core` — one `bridge` binary, see ADR-0012 and ADR-0013)
- **Extension runtime & package manager**: [Bun](https://bun.sh)
- **Extension build**: Vite + Manifest V3
- **Transport**: WebSocket
- **Type checking**: TypeScript (strict)
- **Linting & formatting**: Biome + gofmt + golangci-lint
- **Testing**: Bun test runner + `go test` + Bats for install scripts

---

## 🛡️ Security

Browser Bridge drives your everyday, logged-in browser, so safety is enforced where actions execute — in the extension — not at the network edge.

- **Paired channel**: `bridge pair` prints a short-lived pairing code; entering it in the Browser Bridge side panel issues a token that authenticates the extension ↔ bridge-core WebSocket on 3002 (only the token's SHA-256 hash is stored on disk). Unpaired connections are refused, and web pages cannot call the bridge-core HTTP API — CORS is restricted to `chrome-extension://` origins.
- **Loopback only**: bridge-core binds all three loopback ports (3001 control plane / 3002 extension / 3003 MCP) to `127.0.0.1`. For non-local deployments the WebSocket control plane supports API-key auth (`BRIDGE_API_KEYS`).
- **Single-user, single-machine**: the threat model is one human, one browser, one machine. The control plane does not isolate commands/responses between users sharing one server (responses are fanned out to every connected CLI, and command routing keys on the browser ID only), and the default auth provider is a no-op placeholder intended only for loopback. Both are accepted boundaries under the local single-user positioning — see `docs/adr/0016-deferred-security-boundaries.md` for the concrete code locations, rationale, and revisit criteria. Do not expose the control plane to multiple users or non-loopback networks; revisit ADR-0016 before any such deployment.
- **Working-scope policy** (see `docs/adr/0006`-`0009`): agents act silently only inside their working scope — tabs they opened plus origins a human approved. Crossing it denies the command immediately with a machine-readable reason (`origin_not_approved`, `approval_required`, …) and shows an approval card in the side panel; approve there, then retry.
- **Hard denials**: browser system pages (`chrome://`, `chrome-extension://`, `file:`, `javascript:`, …) and the built-in blocklist (including the Chrome Web Store) are rejected with no approval path, so an agent cannot reconfigure the browser.
- **Takeover**: the switch in the side panel rejects every agent command until you release it.
- **Sensitive actions**: typing into password or credit-card fields and form submission (`type` with `submit`) always require a one-time approval; downloads initiated in agent tabs are paused for your review.
- **A dedicated browser for automation** (see [docs/dedicated-automation-browser.md](docs/dedicated-automation-browser.md)): if you don't want an agent anywhere near your everyday browser, point Browser Bridge at a separate Chrome instance with its own data directory — the blast radius is exactly the logins you chose to put there.

---

## 🤝 Contributing

Contributions are welcome. Please open an issue first to discuss significant changes.

---

## 📄 License

[MIT](./LICENSE)

Copyright (c) 2026 叫我Paul就好. Every source file that ships carries this
notice, so the MIT grant survives a file being copied on its own — see
[NOTICE](./NOTICE). `bun run check` fails if any of them loses it.
