# The authorization decisions shipped as decided

ADR-0070 to ADR-0074 were recorded as decided and not implemented. They have
now shipped as decided, in the same change that added ADR-0075. This record
exists so that the "Decided, not implemented." line in those five files — which
is history, and which append-only ADRs may not edit — is not read as the state
of the code.

Two places are deliberately narrower than a letter of the decisions.

**Closing a card whose denial carries no origin records no Dismissed stance.**
ADR-0072 says closing *any* card leaves a stance, keyed on (origin, command,
capability). A denial with no origin — `tab:close` on a `chrome://` tab, for
example — has no key to store it under, so nothing is recorded and the same
request can raise a card again. The boundary is written down in `CONTEXT.md`;
choosing a representation for an origin-less stance is a decision of its own
and was not taken here.

**`screenshot` declares no `readOnlyHint`.** ADR-0074 says tools that only read
declare it. A screenshot now selects the tab it photographs and leaves it
selected (ADR-0071), so it changes which tab the human is looking at, exactly
as `tab_switch` does — and `tab_switch` is unannotated too. The tool's
registration comment records the omission so it is not "fixed" later.

Everything else in the five decisions is implemented as written: an origin
grant is a Read grant and a Write grant with a five-answer card, tiered revoke
and hand-added grants; a screenshot is silent only on an Agent tab whose origin
has a Read grant, selected first and not restored, with a denied origin a hard
denial; a dismissal on any card is a revocable stance that does not key on the
Permission mode and raises no card on retry; a one-shot grant is consumed only
when the command succeeds; the host sees read-only and destructive hints, a
read-only grant-status query, and a batch member without `tab_id` refused at
the tool.

## Consequences

- Read the "Decided, not implemented." line in ADR-0070 to ADR-0074 as the
  state when each decision was taken. `CONTEXT.md` and this index carry what is
  true now.
- Line references inside those ADRs point at the code as it was when the
  decision was taken.
- The two narrowings above are the whole gap between the decisions and the
  code. Neither is a defect against its ADR; both are places where the
  decision's letter does not reach.
