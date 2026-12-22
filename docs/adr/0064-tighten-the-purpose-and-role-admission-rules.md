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
whitespace inside the brackets, an upper-case attribute name, and an
upper-case role value.

Refused:

| Refused shape | Reason | Why |
| --- | --- | --- |
| `[id]`, `[name]`, `[value]`, `[href]`, `[data-x]`, `:has([data-x])` | `non_structural_selector` | A presence test on those attributes matches the same single account, thread or record that `#some-id` matches, and a recall takes the first match. ADR-0063 refused the id form for that reason; the presence form is the same objects. |
| `[data-id="…"]`, `[aria-label="…"]`, `[title="…"]`, `[value="…"]` | `attribute_value` | An arbitrary attribute value carries thread IDs, accounts and subjects. |
| `[role="custom-thing"]` | `attribute_value` | A value outside the closed vocabulary is not bounded by any spec. |
| `[role~="row"]`, `[role!="row"]`, `[role == "row"]` | `non_structural_selector` | A different operator asks a different question than "is this a role"; it is a shape, not a page value. |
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

A word is refused as `identifier_like` when any of the following holds:

- it contains six or more consecutive digits (`123456789`);
- it has no letters and one of its digit groups is five digits or longer
  (`12345-67890`; `2026-12-21` is a date and every group is short);
- it has letters and three or more digits and is not mostly Chinese
  (`18f2a9c`, `18f2-a9c`, `１８ｆ２ａ９ｃ`, `ORD12345`);
- it is a hex word of seven characters or more (`deadbeef`).

One stray digit in a word is a version or a count, not an id, so `OAuth2` and
`第3个` are admitted. A word that is mostly Chinese prose is exempt from the
mixed rule for the same reason; the six-digit rule still applies to it, so
`读取订单123456789` is still refused.

A word that names a host (`example.com`, `www.example.com/mail`) or a bare
IPv4 address is refused as `disallowed_characters`, the same reason a URL
gets: a purpose is a generic description and a host is a piece of the page.
The cost is that a file name (`README.md`) is refused too; a purpose that
mentions a specific file is not generic either.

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

## Consequences

- `tr[role = "row"]`, `tr[ROLE="row"]`, `tr[role="ROW"]`, `tr[role="link"]`
  and `tr[role="strong"]` are admitted; `[id]`, `[name]`, `[value]`,
  `[href]` and `[data-x]` are not.
- `"打开Chrome浏览器第3个标签页"`, `"在PDF中查看第2页"` and `"Read OAuth2 token"`
  are admitted; `"Read 12345-67890"`, `"Read 18f2-a9c"`, `"Read
  １８ｆ２ａ９ｃ"` and `"Read www.example.com/mail"` are not.
- `golang.org/x/text` is a new dependency, used only for NFC
  normalisation (`golang.org/x/text/unicode/norm`). It is a table-driven
  library, not a framework, and it is the only way to normalise correctly.
- The presence form is no longer available. If a site can only be addressed
  by an attribute's presence, the strategy has to name a class or a role
  instead. This is a deliberate narrowing, and it is the one change here
  that removes a capability rather than restoring one.
