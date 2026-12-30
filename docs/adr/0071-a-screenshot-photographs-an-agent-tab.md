# A screenshot photographs an agent tab, and selects it first

`chrome.tabs.captureVisibleTab` photographs the window's currently selected tab,
not the tab a command names, and the executor passes only the target's `windowId`
(`apps/extension/src/command-executor.ts:395-398`). An approved screenshot of a
background agent tab therefore returns a picture of whatever the human has in
front — and the one-time grant path, which does not check which tab is selected,
hands that picture to the agent. `screenshot` now runs silent only when the target
is a tab the agent opened itself **and** that tab's origin carries a read grant
(ADR-0070); the extension selects the agent's tab before capturing and leaves it
selected. A human's tab asks every time, and an explicitly denied origin
hard-denies the command instead of offering a one-time grant. **Decided, not
implemented.** This amends ADR-0007.

## Considered Options

- **Requiring the agent's tab to already be the selected one, and never stealing
  focus**: rejected. An agent tab opens unselected (`tab:new` defaults
  `active:false`), so a background run would ask on every screenshot — the exact
  friction this round exists to remove, moved one step sideways.
- **A capture path that can photograph a background tab** — its own window, or
  `chrome.debugger`: rejected on cost and on ADR-0009, which keeps the control
  plane off CDP; the debugger route also puts a banner in the human's browser.

## Consequences

- A screenshot changes which tab the human is looking at, and does not restore it.
  That is the visible price of guaranteeing what the picture contains.
- The silent path no longer requires the tab to be the window's active tab; the
  extension makes it active. `isVisibleApprovedTab` goes away as a policy input.
- `screenshot` joins the denied-origin rail, which today holds read, write and
  `wait:element` but not screenshot — so an origin the human explicitly denied can
  still be photographed through a one-time grant, contradicting the rule that a
  denial holds in every mode.
- What the agent may photograph silently is now a property of the tab, not of the
  window: an Agent tab on a read-granted origin, and nothing else.
