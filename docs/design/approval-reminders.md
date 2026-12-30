# Desktop approval reminders

[ADR-0046](../adr/0046-approval-reminders-lead-to-the-side-panel.md) · [Project terminology](../../CONTEXT.md#human-surface)

Someone working in an editor can learn that an agent needs permission even if Browser Bridge is unpinned and its side panel is closed. The desktop notification leads to the existing Approvals tab. The human reviews the request there, and the agent still needs to retry an approved command.

## First use and controls

Desktop notifications start off. Show a dismissible introduction once in the side panel after successful pairing. For an already paired installation, show it on the first panel opening after the feature ships. Make it visible from the default tab, including Origins. Reconnecting or pairing again leaves the introduction dismissed.

> **Get notified about approvals**
>
> Get a desktop notification when an agent needs your permission.
> Pin Browser Bridge in Chrome’s Extensions menu to see the badge in your toolbar.
>
> **Enable notifications** · **Not now**

Omit the pinning hint when the icon is already pinned. Dismissing the introduction leaves notifications off. Keep a **Desktop notifications** switch at the top of Approvals, above both the cards and the empty state. Leave Settings read-only. Use the existing switch and card styles in [dark](./liquid-bridge-glass.design.md) and [light](./liquid-glass-light.design.md) themes.

Ask for the [optional notification permission](https://developer.chrome.com/docs/extensions/reference/api/permissions#step_3_request_optional_permissions) only on an explicit enable action. If the user declines, keep the switch off and available for a later attempt. Turning reminders off clears the desktop notification. Approval cards, authorization decisions and the toolbar badge remain independent of this preference.

## Which requests appear

| Event | Desktop behavior |
| --- | --- |
| New request for site access (read, read+write at session or always, or deny) | Include in the pending total and notify immediately. |
| New request for a one-time action (Allow once) | Include in the same total and notify immediately. |
| Retry of a request already pending | Keep one card and send no further alert for it. |
| Retry covered by a [Dismissed stance](../adr/0072-a-dismissal-is-a-revocable-stance.md) | Raises no card, so the badge does not count it; exclude it from the desktop count. |
| Paused download, Dismiss-only card, Takeover rejection or connection change | Exclude from the total and send no reminder. |
| Enabling reminders, restarting Chrome or reconnecting | Leave existing requests in the panel without replaying notifications. |

The first eligible request creates one notification even when Approvals is already visible. Further distinct requests update that notification with the current total. Use the panel’s request identity to recognize retries. The queue can replace an older card with a new one at capacity, so a new request can arrive without increasing the total.

> **Browser Bridge**
>
> 4 approvals pending

Use the singular for one request. Label the combined total as pending approvals. The distinction between origin access and one-time actions stays in the side panel, along with sites, URLs, filenames, commands, field values and page text. The notification offers no approval or denial buttons.

## While requests are pending

Use the system’s default notification lifetime. Browser Bridge sends no periodic reminders. Chrome and the operating system control banner visibility, sounds and expiry.

When a request leaves the queue, update an existing notification with the remaining count and clear it at zero. Closing or expiring a notification has no effect on cards, permissions, the badge or the agent. Only a new eligible request can recreate a closed notification.

For example, three requests arrive while the human is in an editor. One notification shows three pending approvals. The human swipes it away. Ten retries of the same three requests produce no notification. A fourth distinct request creates a notification showing four. After two decisions it shows two, and after the final two it clears, even if a paused download still contributes to the badge.

## Following a reminder

On a click, bring the most recently used normal Chrome window forward. Open its side panel, select **Approvals** and scroll to the top, even if that panel was already showing another tab. Show the current list. Leave other windows and the active web page alone. Receiving a notification by itself never changes the selected tab or takes focus.

Keep the Chrome 114 minimum. [Opening a side panel programmatically](https://developer.chrome.com/docs/extensions/reference/api/sidePanel#method-open) requires Chrome 116 or later and a user gesture. If opening fails, an already-mounted Browser Bridge panel in the target window can still select Approvals and scroll to the top. On Chrome 114–115, or when the target panel stays closed, the human can use the Browser Bridge icon in the toolbar or Extensions menu. That manual open follows the usual default view. Notification failure never changes the outcome of an agent command.
