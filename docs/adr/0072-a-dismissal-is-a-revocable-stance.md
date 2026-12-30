# A dismissal is a revocable stance, on every card

Closing a card means two different things today. On an origin request it records a
stance keyed `(origin, command, mode)` that no panel can show or undo; on a
one-time action card it records nothing at all, so the agent retries blind and the
card comes back unchanged. A dismissal becomes one thing on every card: a
**Dismissed stance** for `(origin, command, capability)` — no mode — lasting the
browser session. A retry under a stance is denied *without raising a card*, and
the agent is told that the human saw the request and did not approve it, so it
must not repeat the operation; the panel lists the stances and can revoke them.
**Decided, not implemented.** This amends ADR-0040.

## Considered Options

- **Keeping the mode in the key**, as ADR-0040 decided: rejected. "Not right now"
  is not a statement about a threshold, and a human who switches mode would be
  asked again about something they already closed.
- **Keeping the card on a retry**, which ADR-0040 argued for on the grounds that
  suppressing it would make a dismissal a quieter deny: rejected here on the
  human's side. A dismissal that keeps re-raising a card is not "stop asking me",
  and the agent already receives text telling it to stop — the card served only to
  hold the human's attention on a request they had closed.
- **Treating a dismissal as a denial**: rejected. The origin stays grantable, and
  "I am busy" must not harden into "never".
- **Keying on the command alone, without the capability**: rejected. Closing the
  submit card on a `type` is not a statement about the password field on the same
  command.

## Consequences

- A new deny reason, and `recordDenial` must not raise a card for it — the same
  treatment `human_assist_active` already gets, for the same reason: there is no
  decision waiting on the human.
- The badge no longer counts a retry under a stance, because there is no card.
- ADR-0040's deferred "known gap" is closed: the Origins panel lists stances and
  can clear them, so the escape hatch is no longer wider than the decision it
  reverses.
- The stance now covers `submit`, sensitive-field, `screenshot` and `tab:close`
  cards, which record nothing today.
- ADR-0040's one-card invariant and its `sameRequest` dedupe lose their subject
  for dismissed requests: with no card raised, there is nothing to dedupe against.
