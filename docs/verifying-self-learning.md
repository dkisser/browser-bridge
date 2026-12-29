# Verifying self-learning by hand

Memory is delivered by **pull**. An agent asks what the control plane has
learned about a host and gets back **read strategies**: scoped, reusable reads,
each with the purpose it serves and the structural conditions it needs. A pull
is a pure store read — it never touches the browser, so nothing it returns has
been checked against a page.

The fixture baseline (`bridge memory bench run`, ADR-0025) measured the card tiers
that no longer exist, so its numbers are void (ADR-0064); what it still answers
is whether the mechanism works. It cannot prove three things, because its site is
synthetic and its agent is a script:

1. that a pulled strategy actually reaches a real agent's context,
2. that a real page's structure produces a *useful* strategy,
3. that nothing from the page leaks to disk on a real DOM.

This is how to check those by hand, cheapest first. Every step states what passing
looks like, because a manual check without a pass criterion is a tour.

## Before you start

```bash
bridge service up
bridge browser:list          # a browser must be connected
bridge memory list           # note what is already known; it should be empty
```

`BB_HOME` defaults to `~/.browser-bridge`; everything below is under
`data/` in it.

## One thing that will waste your time

**Nothing is injected into a result.** A snapshot carries observation and nothing
else, and a landing carries one line of pointer — "this host has N learned read
strategies — pull them with …". It never carries the strategies themselves
(ADR-0064). Looking for learned knowledge inside a `navigate` or `snapshot`
result is looking in the wrong place: memory is pulled, on purpose, so a stored
claim never arrives inside an observation the agent was about to trust.

| Surface | Proves | Does *not* prove |
|---|---|---|
| `bridge memory show <host> [url]` | what the agent can learn about a host, and for which page view | that the agent used it |
| `bridge memory show <host> --raw` | the same pull, structured | that the agent used it |
| `memory_show` (MCP) | the same pull, plus the `recall_id` that executes a strategy | that the agent used it |
| `bridge memory history <host>` | what changed, and what evidence caused it | that the agent used it |
| the tool result inside your MCP client | that it is in the model's context | — |

## 1. Does it learn from a real page? (terminal only, ~5 minutes)

Pick a site you have not visited under this feature yet.

```bash
bridge --browser <id> tab:new https://example.org
bridge --browser <id> --tab <tab> snapshot
bridge --browser <id> --tab <tab> gettext "tr.zA"     # a scoped structural selector

# the read reports an operation id and whether it can be remembered
bridge --browser <id> --tab <tab> snapshot --json | grep operationId

# report the outcome — this is what creates the candidate
bridge --browser <id> memory feedback <operation-id> success --purpose "Read the first row"

bridge memory show example.org
```

**Pass:** the pull lists one strategy, with the purpose you gave, the command
that was run, the structural conditions (path and landmark mask), and the status
`candidate`. The conditions are labelled unverified — the pull checked nothing
against a page.

**Fail, and what it means:**

| Symptom | Means |
|---|---|
| the pull says "no strategies have been learned for this host yet" | No success was reported. A strategy is earned by an explicit report of a read's outcome, not by a background pass: re-run the read and report it. |
| the feedback says `read_not_learnable` | The read cannot be saved — its `reason` says why (`whole_page`, `attribute_value`, `ref_selector`, `read_failed`, `unsupported_scope`, `expected_guard`, …). Read a scoped structural CSS target instead. |
| the feedback says `purpose_required` / `invalid_purpose` | Retry the **same** operation id with a compliant generic purpose. |

## 2. Does the pull narrow to one page view? (terminal only)

A strategy belongs to a page view: a host and a path, with the query string and
the fragment dropped.

```bash
bridge memory show example.org                                   # every strategy for the host
bridge memory show example.org https://example.org/inbox        # only the strategies scoped to /inbox
bridge memory show example.org https://example.org/inbox?page=2  # the same view: query dropped
```

**Pass:** the second and third calls return the same strategies, and the header
names the view. A pull with no url returns everything and says it is "matched to
no page". A pull whose path no strategy is scoped to says so and names no
strategy — it does not widen the scope to manufacture an answer.

## 3. Does a strategy execute — and does it refuse when it must? (terminal + MCP client)

A strategy can be issued directly, without observing the page first.

```bash
# the CLI cannot mint a recall id, so it prints the stored structural selector
bridge memory show example.org --raw
bridge --browser <id> --tab <tab> gettext "tr.zA"      # the stored selector, issued directly
```

On MCP the pull hands back a `recall_id`:

```json
{ "recallId": "r_2f9c", "command": "gettext", "selector": "tr.zA" }
```

and the read is issued with it in place of a selector:

```
get_text(recall_id="r_2f9c", tab_id=101)
```

**Pass:** the read returns the same content it would have returned with the
selector typed in. On the **recall-id** path the extension rechecked the host,
the path and the landmark mask before reading anything, and it refused the read
when they did not match — it never widened a scoped read to the whole page. A
refusal names its reason (`Recalled strategy does not apply to this page`,
`recall_scope_mismatch`); it is a refusal, not a fallback.

The **CLI selector** path cannot pass that half: the CLI reads the store in its
own process and cannot mint a recall id, so the selector it prints carries no
scope, and a read issued with it is an ordinary read — scoped to the selector,
never widened, but not checked against the view the strategy was learned on.
Check the recheck on MCP.

**Fail if** the read returned the whole page, or content from a different view.
That is the failure the recheck exists to prevent.

## 4. Does a wrong strategy degrade safely? (terminal + MCP client)

A strategy can be wrong: a site redesigns, or the row that used to be first is
no longer first. Break one on purpose.

```bash
cp ~/.browser-bridge/data/cards/<host>.json /tmp/card.bak
# edit the stored selector to something that cannot match, then:
bridge memory show <host>
```

**Pass:** the strategy is still listed and still labelled unverified, and the read
that uses it is refused rather than silently widened. The agent falls back to
observing the page. A stale strategy may cost calls; it may not cost correctness.
This is the single most important property of the feature, and the one a redesign
of a real site will eventually exercise whether or not you arrange it.

**Fail if** the agent acts on content from a different view, or follows a stale
strategy into a dead end without falling back to reading the page.

Restore with `cp /tmp/card.bak`.

## 5. Does anything from the page reach the disk? (terminal only)

This is the check the fixture cannot do, and the one that matters most, because
ADR-0018's whole claim is that the record is structural.

Take a sentence that appears verbatim on the page and is unlike anything else:

```bash
SENTENCE='把页面上那句独一无二的话原样粘在这里'

# read something that contains it, so the trace has a reason to
bridge --browser <id> --tab <tab> gettext "tr.zA"

# the store must contain none of it
grep -rF "$SENTENCE" ~/.browser-bridge/data/ \
  && echo "LEAKED — note which file matched" \
  || echo "OK: nothing on disk"
```

**Pass:** `OK`, or a match whose only location is a control's accessible name
inside the `page` digest of a `stream.jsonl` record — that is the one place a
page's words are expected on disk (last bullet below). Any other match is a
leak.

If it leaks, which file matched is the location of the bug:
`stream.jsonl` means the capture path wrote it, `cards/<host>.json` means the
strategy was copied out of the trace. What should be there instead:

- a URL is scheme + host + path — no query, no fragment (ADR-0025)
- a selector is its *shape*: `[data-message-subject=…]`, never the literal
- the browser's error message is not stored at all; only the error code is
- `type`'s text appears as a length, never as text
- a control's accessible name **is** kept — the label of a link or button the
  snapshot could address, truncated to 40 characters — because a name is what
  says which control a record is about. Prose, the page title and anything
  typed are not.

## 6. Does it help a real agent? (needs an MCP client)

You cannot run this one by hand, and it is worth being clear about why: *you* are
the agent in the terminal, and you cannot un-see a pull once you have read it. So
the comparison has to be between two runs an LLM does without being told which is
which.

1. On a cold site **X**, give your agent the task in your MCP client. Count the
   tool calls it makes.
2. On a different cold site **Y**, do the same. This is your second cold sample —
   one is anecdote.
3. Return to **X** and repeat the task. This run has a strategy to pull.

**Pass:** the warm run costs fewer calls, and never more. Do **not** expect the
fixture's number: that one measured the card tiers that are gone.

## 7. The whole thing at once

```bash
bridge memory bench run                 # fixture: the number, and the redesign curve
bridge memory bench report --mode fixture
```

Deterministic, needs no browser and no network, and safe to run in CI. If a change
moves the numbers, that is the mechanism and not the weather.

## Reading the result

`bridge memory history <host>` is the audit surface: every automatic update, what
evidence caused it, and why. Read it after step 4 — a run that produced `stale`
revisions on a site you never changed means the staleness signal is
misfiring, and that is worth knowing before a real site changes underneath a
strategy you trusted.
