# Tighten the purpose and role admission rules

Amends [0063](./0063-purpose-and-role-admission-rules.md). ADR-0063 is not
wrong about what it decided: a closed ARIA role vocabulary is safe to admit,
and ordinary sentence punctuation is safe to admit. It was wrong about three
things it did not decide — the shape of the role vocabulary, the set of
admitted selector shapes, and how a purpose is split into words — and the
review of PR #49 showed that all three cost real reads.

## What the review found

| Found | Effect |
| --- | --- |
| `link` and `strong` were missing from the role list | Two standard roles could not be learned from |
| `tr[role = "row"]`, `tr[role= "row"]`, `tr[ROLE="row"]`, `tr[role="ROW"]` were refused | Every spelling a browser accepts but the text comparison did not was refused |
| `[id]`, `[name]`, `[value]`, `[href]` were admitted | The presence form matches exactly the objects ADR-0063 refused `#some-id` for |
| A purpose was split on ASCII punctuation and measured in bytes | `"打开Chrome浏览器第3个标签页"` was one 45-byte token and was refused as an identifier |
| An identifier was recognised only by ASCII letters and digits | `"１８ｆ２ａ９ｃ"`, `"18f2-a9c"` and `"Read www.example.com/mail"` were admitted |
| Every rejection reason carried the same hint | An agent whose selector matched nothing was told to write more structural CSS |
| `ref_selector` was unreachable | The extension reports `matched=false` for a ref, so the match check ran first |
| One bad parameter field emptied the whole strategy | A read with a string `max_chars` was reported as an unsupported command |
| `wait:element` timeouts did not count as attempts | Reporting a recalled strategy as invalid was refused as `no_recall_evidence` |
| The admission rules existed twice | Candidate creation and recommendation could disagree about the same strategy |

The review of this ADR's first draft found three more:

| Found | Effect |
| --- | --- |
| "Not mostly Chinese" was implemented as "at least three Chinese characters" | `订单12345号` was admitted and `订单 12345` was refused: the same value, two spellings, two answers, and the refused spelling was a reason to write the admitted one |
| The rules moved but the cards did not | A card learned under the older rules stopped being recommended with no log line, and a recall of it failed as `knowledge_superseded` — "deleted or superseded" — when nothing had been deleted |
| The CSS case-insensitivity flag was read as an attribute value | `[role="row" i]` was refused with the wording "non-standard role", which sends an agent to change a role value that was never wrong |
| A role value was matched case-insensitively | `[role="ROW"]` was admitted, and it matches nothing on a page that carries `role="row"`: a selector that can never recall anything |
| The host test looked at whole words | `读取example.com的邮件` was admitted while `读取 example.com 的邮件` was refused: the real host got through whenever the language did not put a space in front of it |
| The host test was a shape, not a list | Every file name whose extension looked like a top level domain was refused, and every real host whose extension did not was admitted |

## Decision

### One admission function

`admitStrategy(s ReadStrategy) string` in `internal/memory/knowledge.go` is
the only place that decides whether a strategy may become knowledge. It
returns `""` when it may and a reason code when it may not. `safeRead` (used
by recommendation, recall and offline rendering) and `classifyRead` (used by
candidate creation) both call it, so the two cannot drift apart. ADR-0063
claimed one rule set governed all four paths; that was only true once this
function existed.

### The role vocabulary

The admitted role values are **the concrete (non-abstract) roles of WAI-ARIA
1.2, plus `mark` and `suggestion`**.

- `link` and `strong` are in WAI-ARIA 1.2 and were missing. They are now
  admitted.
- `mark` and `suggestion` are WAI-ARIA 1.3 draft roles. They are **kept**:
  a role token is a closed vocabulary whatever the spec version, so a role
  value can never carry page text, and keeping them widens what can be
  learned without widening what can leak. Dropping them would only narrow
  what the extension already knows how to read.

The vocabulary is written out in the test, so a role that goes missing fails
the build instead of the reading.

### The admitted selector shapes

Admitted: an optional lowercase tag, class selectors, and **role equality**
(`[role="row"]`, `[role=row]`, `[role='row']`, and the same inside
`:has(...)`), where the role is one of the vocabulary above.

Writing differences a browser accepts are accepted: whitespace around `=`,
whitespace inside the brackets, an upper-case **attribute name** (HTML
lower-cases attribute names, so `[ROLE="row"]` is the same attribute), and
the CSS case-insensitivity flag (`tr[role="row" i]`).

A role **value** is different from an attribute name. A CSS attribute
selector's value is case-sensitive unless the `i` flag says otherwise, and
HTML's list of attributes matched case-insensitively (accept, align, dir,
lang, type, value, …) does not include `role`. So `tr[role="ROW"]` matches
only an element whose attribute is literally `ROW`, and `tr[role="Row"]`
matches nothing at all — admitting them would admit selectors that can never
recall anything. Only a lower-case role value is admitted, and with the `i`
flag any case is.

Refused:

| Refused shape | Reason | Why |
| --- | --- | --- |
| `[id]`, `[name]`, `[value]`, `[href]`, `[data-x]`, `:has([data-x])` | `non_structural_selector` | A presence test on those attributes matches the same single account, thread or record that `#some-id` matches, and a recall takes the first match. ADR-0063 refused the id form for that reason; the presence form is the same objects. |
| `[data-id="…"]`, `[aria-label="…"]`, `[title="…"]`, `[value="…"]` | `attribute_value` | An arbitrary attribute value carries thread IDs, accounts and subjects. |
| `[role="custom-thing"]` | `attribute_value` | A value outside the closed vocabulary is not bounded by any spec. |
| `[role="ROW"]`, `[role="Row"]` | `non_structural_selector` | A role value is case-sensitive, so an upper-case value matches nothing on a page that carries the lower-case one. This is a spelling, not a page value. |
| `[role~="row"]`, `[role!="row"]`, `[role == "row"]`, `[role="row" s]` | `non_structural_selector` | A different operator, or a flag that is not the case-insensitivity flag, asks a different question than "is this a role"; it is a shape, not a page value. |
| `#some-id` | `id_selector` | Unchanged from ADR-0063. |
| `@e12` | `ref_selector` | Unchanged from ADR-0063; refs are document-bound (ADR-0050). |
| `tr` (a tag on its own) | `bare_tag` | Too broad to name a reusable scoped container. |
| `hello` (a word that names no element) | `non_structural_selector` | A bare word is a text selector, and a text selector is page text. |
| combinators, `:nth-child()`, `,` | `non_structural_selector` | Unchanged from ADR-0063. |

A leading word is read as a tag when it names an HTML element or when it
contains a hyphen (a custom element name always does, so `my-widget` is a
tag). Any other leading word is a text selector.

### The purpose rules

A purpose is trimmed and normalised to NFC before it is judged, so the two
spellings of one purpose are judged the same way and stored in one shape.
It is 1–64 Unicode code points containing at least one letter, and otherwise
only letters (`\p{L}`), numbers (`\p{N}`, which includes the non-ASCII
decimal, letter-number and other-number forms), spaces and ordinary
English/CJK sentence punctuation.

Words are split on **whitespace only**. Cutting a word at its connectors
would turn `18f2-a9c` into two harmless halves, so the connectors stay
inside the word.

**The number rule is one line: four digits or fewer are a count, a version
or a year, and five digits or more in one word are an identifier.** The count
is over the whole word, whatever surrounds the digits.

- Admitted: `第3个`, `第12个`, `第123个`, `第1234个`, `OAuth2`,
  `打开Chrome浏览器第3个标签页`, `Read 100 items`, `Read 500 rows`,
  `Read 1234`, `Read 2026 report`, `读取 2026 年的报表`, `订单2026年`,
  `订单 2026 年`.
- Refused: `订单12345号`, `订单 12345`, `Read 12345`, `Read 10000 items`,
  `ORD12345`, `12345-67890`, `1234-5678`, `123-4567-8901`.

The count is over the whole word, so a separator cannot hide an id:
`1234-5678` carries eight digits and `123-4567-8901` carries eleven. There is
no separate rule for digit groups: under a five-digit threshold a group rule
would only have a side effect, refusing four-digit words that should be
admitted (`2026`, `1234`).

The judgment does not depend on the script of the word. An earlier version of
this rule exempted words that were "mostly Chinese", implemented as "at
least three Chinese characters", and the result was that `订单12345号` was
admitted while `订单 12345` was refused: the same value, two spellings, two
answers, and the refused spelling was a reason to write the admitted one.
The script of a word says nothing about whether it carries a value.

**Identifier shapes are judged on the whole word, and that is where the
adjacency rule stops.** `订单 12345` and `订单12345号` are judged the same way,
because both carry five digits. A date, a version or a clock time is
exempted as a whole word, so `订单 2026-12-21` is admitted (the word is a
date) while `订单2026-12-21号` is refused (the word is not a date, and it
carries eight digits). That difference is what a whole-word shape means, not
a hole in the rule.

The rule has two costs, both of them the owner's to weigh:

- **a short id with four digits or fewer is admitted in both spellings**
  (`订单1234` and `订单 1234`). The owner approved a five-digit threshold.
- **a bare number of five digits or more is refused** (`Read 10000 items`),
  because a purpose is a generic description and a number is not one.

**Three shapes carry numbers without carrying an identifier** and are
admitted whatever their digits. They are judged on the **whole word**, and
they are judged **before** the digit count, because a date carries eight
digits and would be refused otherwise:

| Shape | Examples | Recognised as |
| --- | --- | --- |
| Date | `2026-12-21`, `2026-12`, `12-25-2026`, `2026/12/21` | `^\d{4}[-/]\d{1,2}([-/]\d{1,2})?$` or `^\d{1,2}[-/]\d{1,2}[-/]\d{4}$` |
| Version | `3.2.1`, `1.2.3`, `v1.2.3`, `1.0.0.1` | `^[vV]?\d{1,3}(\.\d{1,3}){1,3}$` |
| Clock time | `15:30`, `9:05` | `^\d{1,2}:\d{2}(:\d{2})?$` |

A shape has to be the whole word. `订单2026-12-21号` is an order number
written as a date, and a rule that cannot tell the two apart is a rule that
lets an id through.

**A long hex word is always an identifier**: seven characters or more that
are all hex digits, once the separators are removed (`deadbeef`, `18f2-a9c`,
`１８ｆ２ａ９ｃ`). A digest carries no digits at all, so the digit count
cannot see it, and a hex id written with a separator is the same id written
without one.

A word that is a hex word of seven characters or more is refused as well
(`deadbeef`, `abcdef1`): it is a digest or a hash, never a purpose.

A word that names a host (`example.com`, `www.example.com/mail`) or a bare
IPv4 address is refused as `disallowed_characters`, the same reason a URL
gets: a purpose is a generic description and a host is a piece of the page.
An address has to look like one: four dotted numbers, each in range and
without a leading zero, and at least one of them with two digits or more, so
`192.168.1.1` and `10.0.0.1` are addresses while `1.0.0.1` is a version.

**The host test looks inside the word, not at the whole word.** A Chinese
purpose writes the host against the words around it (`读取example.com的邮件`),
and a rule that only recognised a whole word let the real host through in
exactly that case. The two spellings — `读取example.com的邮件` and
`读取 example.com 的邮件` — are now judged the same way, and both are
refused.

**A dotted run is a host name when its last label is a real top level
domain.** The list is the IANA root zone: every country code domain (the
two-letter codes) plus the legacy and the common new generic ones. The last
label decides, so `a.b.c` and `foo.bar.baz` are judged the same way — neither
ends in a top level domain, so neither is a host name.

**The cost of the host rule is the file extensions that are top level
domains.** `.md` is Moldova, `.py` is Paraguay, `.sh` is Saint Helena, and
every country code is two letters, so every two-letter extension is at
risk: `README.md`, `main.py`, `index.sh`, `app.ai`, `site.co`, `x.in` are
all refused. `app.js`, `index.html`, `config.json`, `styles.css`, `index.ts`
and `main.go` are admitted, because none of those is a top level domain.
`hostnameExemptions` is the table where the owner can exempt the rest, and
it is empty until they fill it.

### One reason per reason

Every reason the classifier can produce has its own message and its own next
step. "The CSS is not structural" and "the selector matched nothing" are
different problems and need different next steps; one hint for both sent
agents to rewrite CSS that was never going to match.

`ref_selector` is decided **before** the match flag is read. The extension
reports `matched=false` for a ref selector, because a ref is not CSS and
cannot be compared with `querySelector` (content.ts), so a match check first
reported every `@eN` read as "did not match" and the ref reason was
unreachable in production.

The full reason set: `structural_css`, `recall`, `unknown_recall`,
`read_failed`, `unsupported_scope`, `expected_guard`, `unsupported_command`,
`unsupported_filter`, `unsupported_max_chars`, `unsupported_selector`,
`whole_page`, `selector_required`, `selector_not_matched`,
`selector_too_long`, `ref_selector`, `id_selector`, `bare_tag`,
`non_structural_selector`, `attribute_value`.

### Parameters are read field by field

`readStrategy` reads `selector`, `filter` and `max_chars` one field at a
time. A field of the wrong type is reported as its own reason
(`unsupported_selector`, `unsupported_filter`, `unsupported_max_chars`) and
the remaining fields are still read. Reading the whole parameter object at
once turned one bad field into an empty strategy, and an empty strategy was
reported as an unsupported command, which is not why the read failed.

### A wait timeout is an attempt

A read that failed with a not-found error is an attempt, including the
`wait:element` timeout (`Element not found within 5000ms: …`). The wording is
classified with `errCode`, the same function the ledger uses, so the two
cannot disagree about what a not-found error looks like.

### A stored strategy that no longer passes

The rules move; the cards do not. A strategy learned under an older version
can stop being admissible — the presence form is the case that matters,
because that is what this ADR removed — and a card that is dropped without a
word makes a recommendation disappear with nothing to explain it.

So:

- a stored strategy that no longer passes is **not recommended and not
  recalled**, and the skip is written to the service log once per strategy
  per process (`memory: knowledge <id> on <host> no longer meets the
  admission rules (<reason>)`);
- a recall of such a strategy answers with the code **`admission_changed`**
  and the reason `admission_changed`, not with `knowledge_superseded`. The
  card was not deleted and nothing superseded it: the rules moved, and the
  strategy has to be learned again.

No migration runs. The strategies that no longer pass stay on the card,
visible in `bridge memory show`, and are re-learned by the agent when it
reads the same target again. Retiring them instead would delete a record of
what the service used to believe, and the card is the only place that record
lives.

## Consequences

- `tr[role = "row"]`, `tr[ROLE="row"]`, `tr[role="row" i]`,
  `tr[role="link"]` and `tr[role="strong"]` are admitted; `[id]`, `[name]`,
  `[value]`, `[href]`, `[data-x]` and `tr[role="ROW"]` are not.
- `"打开Chrome浏览器第3个标签页"`, `"在PDF中查看第2页"`, `"Read OAuth2 token"`,
  `"Read 100 items"`, `"Read 1234"` and `"Read 2026 report"` are admitted;
  `"Read 12345-67890"`, `"Read 1234-5678"`, `"Read 18f2-a9c"`, `"Read
  订单12345号"`, `"Read 10000 items"`, `"Read １８ｆ２ａ９ｃ"` and
  `"Read www.example.com/mail"` are not.
- `"读取example.com的邮件"` and `"读取 example.com 的邮件"` are both refused,
  and so are `"读取192.168.1.1的配置"` and its spaced spelling.
- `golang.org/x/text` is a new dependency, used only for NFC
  normalisation (`golang.org/x/text/unicode/norm`). It is a table-driven
  library, not a framework, and it is the only way to normalise correctly.
- The presence form is no longer available. If a site can only be addressed
  by an attribute's presence, the strategy has to name a class or a role
  instead. This is a deliberate narrowing, and it is the one change here
  that removes a capability rather than restoring one.
- A card learned under the older rules keeps its strategies, but they are
  not recommended and not recalled any more, and a recall of one says
  `admission_changed`. The agent re-learns the target and the card carries
  the new strategy alongside the old one.
- Four digits or fewer in a word are a count, a version or a year, in every
  script, so `第123个` and `订单1234` are admitted and `订单12345号` is
  refused. A short id with four digits or fewer is therefore admitted in
  both spellings; a bare number of five digits or more is refused.
