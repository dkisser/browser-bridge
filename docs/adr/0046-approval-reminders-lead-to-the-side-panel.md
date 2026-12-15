# Approval reminders lead to the side panel

Chrome puts an unpinned extension behind the extensions menu. Its badge can go unseen while the agent is working, even when the human is still in Chrome. We will offer one opt-in desktop reminder for pending Approvals and keep all authorization decisions in the side panel. This extends [ADR-0010](./0010-side-panel-replaces-popup.md) and preserves the immediate denial and explicit retry in [ADR-0008](./0008-fail-closed-non-blocking-denial.md).

First-use guidance will offer desktop reminders and explain how to pin the extension. Request the optional `notifications` permission when the human chooses to enable reminders. The badge remains available independently. Once enabled, reminders apply even if the panel is open or Chrome has focus. An open panel in another window tells us little about what the human is looking at.

## What earns a reminder

The first new request for origin access or a one-time action triggers a reminder immediately. Further distinct requests update the same notification with the current pending Approval count. Clear it when the last relevant request goes away. The badge also counts paused downloads and cards that only offer Dismiss, so its value cannot supply this count.

An agent retry against the same pending card adds no reminder. Closing an origin card in the panel records the [Dismissed stance](./0040-dismissal-is-a-stance-the-agent-can-read.md) from ADR-0040. While that stance applies, a retry can bring the card and badge back silently. Closing a desktop reminder leaves the cards, badge and permissions untouched and conveys no stance to the agent.

## What reaches the desktop

Lock screens and shared displays can expose notification content. Show only the request type and count. Keep origins, URLs, filenames, command details and user input in the panel. A click brings Chrome forward and selects Approvals in the side panel, including when the panel already shows another tab. The notification has no grant or deny buttons. The human can inspect the current requests before making a decision, even if the list changed after the notification appeared.
