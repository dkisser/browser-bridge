# Side panel defaults and approval counts

The side panel opens on Approvals when there are denial cards, Downloads when there are only paused downloads, and Origins when both lists are empty. This amends the default view in [ADR-0010](./0010-side-panel-replaces-popup.md) and records the behavior shipped in [`7793f75`](https://github.com/dkisser/browser-bridge/commit/7793f75). Landing on Downloads lets the human act on a paused download without first seeing an empty Approvals list.

The desktop reminder in [ADR-0046](./0046-approval-reminders-lead-to-the-side-panel.md) uses the single category **pending approvals** and one combined total. The panel shows which requests ask for origin access or a one-time action. The badge also includes paused downloads, Dismiss-only cards and cards from retried requests covered by a Dismissed stance.
