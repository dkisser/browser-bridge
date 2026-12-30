// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Service Worker: manages the offscreen document and executes browser commands.
// The WebSocket connection lives in the offscreen document (it persists when SW sleeps).
// Commands arrive from offscreen via chrome.runtime.sendMessage, are executed here
// using Chrome APIs, and responses are returned via the sendResponse callback.

import {
  type CommandResultMap,
  type CommandType,
  humanDenialMessage,
} from '@browser-bridge/shared';
import { listenForReminderClicks } from './approval-navigation';
import { createReminderQueue, reminderChange } from './approval-reminders';
import { executeBatch } from './batch-executor';
import { applyPolicyGate } from './command-dispatch';
import { ContentScriptUnavailableError } from './content-bridge';

export { assertTakeoverUnchanged } from './command-dispatch';

import { PolicyDeniedError } from './command-errors';
import { executeCommand } from './command-executor';
import { applyPolicyOp, type PolicyOp } from './policy-operations';
import {
  clearSessionScoped,
  getPolicyState,
  persistPermissionModeOnce,
  updateBadge,
  updatePolicyState,
} from './policy-state';

// Service Worker: manages the offscreen document, routes extension messages,
// and keeps the side-panel-facing lifecycle (pairing token forwarding,
// reminder queue, downloads). Command execution lives in command-executor.ts,
// batch scheduling in batch-executor.ts, and the policy gate in
// command-dispatch.ts; this module wires them together.
const OFFSCREEN_DOCUMENT_URL = 'offscreen.html';

let _wsConnected = false;
let creatingOffscreen: Promise<void> | null = null;

async function ensureOffscreenDocument(): Promise<void> {
  const existingContexts = await chrome.runtime.getContexts({
    contextTypes: [chrome.runtime.ContextType.OFFSCREEN_DOCUMENT],
    documentUrls: [chrome.runtime.getURL(OFFSCREEN_DOCUMENT_URL)],
  });

  if (existingContexts.length > 0) return;

  if (creatingOffscreen) {
    await creatingOffscreen;
    return;
  }

  creatingOffscreen = chrome.offscreen
    .createDocument({
      url: OFFSCREEN_DOCUMENT_URL,
      reasons: [chrome.offscreen.Reason.WEB_RTC],
      justification: 'Maintain persistent WebSocket connection to Local Proxy',
    })
    .then(() => {
      creatingOffscreen = null;
    })
    .catch((err: Error) => {
      creatingOffscreen = null;
      throw err;
    });

  await creatingOffscreen;
}

interface CommandMessage {
  id: string;
  type: 'command';
  browserId: string;
  payload: {
    command: CommandType;
    tabId: number;
    params: Record<string, unknown>;
  };
  timestamp: number;
}

// The offscreen document cannot read chrome.storage, so the SW owns the
// pairing token and pushes it here. Idempotent: safe to call on every
// service-worker wake and on every pairing-token change.
async function connectOffscreen(): Promise<void> {
  await ensureOffscreenDocument();
  const state = await getPolicyState();
  await chrome.runtime
    .sendMessage({ type: 'connect_ws', token: state.pairingToken })
    .catch(() => {});
}

async function queryOffscreenStatus(): Promise<boolean> {
  try {
    await ensureOffscreenDocument();
    const response = await chrome.runtime.sendMessage({ type: 'ws_ping' });
    return response?.connected ?? false;
  } catch {
    return false;
  }
}

/**
 * Internal entry point used by the chrome.runtime.onMessage('command') path
 * (which wraps `PolicyDeniedError` in the WS-contract `{status:'error',
 * denial:{...}}` envelope) and by the orchestration-layer test in
 * `tests/background-gate.test.ts`. Not a public API for side-panel/settings/
 * content modules — those go through the WS message channel so the denial
 * envelope reaches the bridge-core consumer intact.
 *
 * @internal
 */
export async function handleCommand(
  msg: CommandMessage,
): Promise<CommandResultMap[CommandType]> {
  const { payload } = msg;
  const { command, tabId, params } = payload;

  const { origin, sensitiveApproved, matchedGrants, policyContext } =
    await applyPolicyGate(command, tabId, params);

  if (command === 'batch') {
    return await executeBatch(params);
  }

  return await executeCommand(command, tabId, params, {
    origin,
    sensitiveApproved,
    matchedGrants,
    policyContext,
  });
}

// Message handler: receives commands from offscreen doc, side panel, and content scripts
// isOwnExtensionContext reports whether a message came from one of this
// extension's own pages rather than from a content script or another
// extension.
//
// The check exists for the two messages below, which are the most privileged
// things this service worker accepts: `policy_op` can switch Takeover off and
// mint a `sensitive-field` or `submit` grant, and `ws_command` reaches
// handleCommand. Neither is reachable by a web page today — the manifest
// declares no `externally_connectable` and there is no onMessageExternal and
// no window.postMessage bridge — so this is defence in depth rather than a
// fix for a live hole. That is the point: the day any of those three is added
// for an unrelated reason, "a page can release the user's kill switch and
// grant itself a password-field capability" should already be closed.
//
// `sender.id` alone is not enough. A content script's sender carries this
// extension's own id, so it passes that test; what separates a content script
// from a panel is `sender.url`, which for a content script is the page's URL
// rather than a chrome-extension:// one.
function isOwnExtensionContext(sender: chrome.runtime.MessageSender): boolean {
  if (sender.id !== chrome.runtime.id) return false;
  const url = sender.url;
  if (typeof url !== 'string') return false;
  return url.startsWith(`chrome-extension://${chrome.runtime.id}/`);
}

chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
  if (
    (request.type === 'policy_op' || request.type === 'ws_command') &&
    !isOwnExtensionContext(sender)
  ) {
    // No detail in the reply: a page that can send this can read the reply,
    // and telling it which check failed is a free oracle. The user is not
    // the audience for a spoofed sender.
    sendResponse({
      status: 'error',
      error: 'forbidden_sender',
      message: 'Message rejected: not an extension context.',
    });
    return false;
  }

  // Command from offscreen document (originating from Local Proxy)
  if (request.type === 'ws_command') {
    const envelope = request.envelope as CommandMessage;
    handleCommand(envelope)
      .then((data) => sendResponse({ status: 'ok', data }))
      .catch((err: Error) => {
        if (err instanceof PolicyDeniedError) {
          sendResponse({
            status: 'error',
            error: err.denial.reason,
            message: humanDenialMessage(err.denial),
            denied: err.denial,
          });
          return;
        }
        // ContentScriptUnavailableError carries a structured reason so MCP
        // tools can attach a recovery hint (see withRecoveryHint in the
        // control plane, internal/http). Surface it alongside the message.
        if (err instanceof ContentScriptUnavailableError) {
          sendResponse({
            status: 'error',
            error: err.reason,
            message: err.message,
            reason: err.reason,
          });
          return;
        }
        sendResponse({ status: 'error', error: err.message });
      });
    return true; // async response
  }

  // Policy mutation requested by a UI context (side panel / pairing).
  //
  // The UI deliberately does not write chrome.storage.local itself. The
  // serialization queue in policy-state.ts is a module-level variable, so
  // each JS context has its own copy and its own last-writer-wins window
  // over the whole state object — a UI write could resurrect a singleUse
  // grant the service worker had just consumed, or drop the user's takeover
  // toggle. Routing the mutation through here makes the service worker the
  // only writer, so its queue is the only one that matters.
  //
  // A callback could not cross this boundary, so the UI names an operation
  // (see policy-operations.ts) instead of supplying the code to run.
  if (request.type === 'policy_op') {
    const op = request.op as PolicyOp;
    updatePolicyState((state) => applyPolicyOp(state, op))
      .then((state) => {
        // The badge is cosmetic and must never be able to fail the
        // operation's acknowledgement. updateBadge awaits a storage read and
        // three chrome.action calls, all of which can reject. If a badge
        // failure could reach the caller, an operation whose write had
        // already landed would be reported as failed — and the panel does
        // not render ahead of the write, so its switch would still be
        // showing the old value while the engine enforced the new one. For
        // Takeover that is "your kill switch did not move, try again" about a
        // change that did take effect, which is the one way this control can
        // make things worse than showing nothing at all. Refresh the badge,
        // but never let it answer for the write.
        void updateBadge().catch((err: unknown) => {
          console.error(
            'browser-bridge: badge refresh failed after policy op',
            err,
          );
        });
        sendResponse({ status: 'ok', data: state });
      })
      .catch((err: Error) => {
        sendResponse({ status: 'error', error: err.message });
      });
    return true; // async response
  }

  // Status update from offscreen document
  if (request.type === 'ws_status') {
    _wsConnected = request.connected;
    // Relay it to the extension's own pages. The side panel's connection row
    // is otherwise only ever refreshed by its 5s poll, so every socket
    // transition showed up seconds late — most visibly the one right after
    // pairing, where the drawer collapsed but the row sat on Disconnected
    // until the next tick. The offscreen document already knew the truth;
    // this was the missing last hop.
    //
    // A distinct type, not an echo of `ws_status`: the handler above must not
    // be able to re-enter on its own broadcast and spin.
    void chrome.runtime
      .sendMessage({ type: 'ws_status_changed', connected: _wsConnected })
      .catch(() => {
        // No page is listening (side panel closed, or the worker was
        // invalidated). The next poll reconciles.
      });
    return false;
  }

  // Popup: ping connection status — query offscreen for real status
  if (request.type === 'ping') {
    queryOffscreenStatus()
      .then((connected) => sendResponse({ type: 'pong', connected }))
      .catch(() => sendResponse({ type: 'pong', connected: false }));
    return true;
  }

  // Popup: trigger connection
  if (request.type === 'connect') {
    connectOffscreen()
      .then(() => sendResponse({ type: 'connected' }))
      .catch((err: Error) => {
        sendResponse({ type: 'error', message: err.message });
      });
    return true;
  }

  // Side panel: open the read-only settings page in a new tab. The page
  // itself is a separate extension options page (see manifest options_ui).
  if (request.type === 'open-options') {
    chrome.runtime
      .openOptionsPage()
      .then(() => sendResponse({ status: 'ok' }))
      .catch((err: Error) =>
        sendResponse({ status: 'error', error: err.message }),
      );
    return true;
  }

  return false;
});

// Keep agentTabs in sync with reality: tabs the user closed are no longer
// agent tabs.
chrome.tabs.onRemoved.addListener((tabId) => {
  updatePolicyState((state) => ({
    agentTabs: state.agentTabs.filter((id) => id !== tabId),
  })).catch(console.error);
});

// Downloads started by agent-created tabs are paused until the human
// resumes or cancels them in the side panel (unless human assist is active,
// in which case the user is in charge already).
chrome.downloads.onCreated.addListener((item) => {
  // Installed @types/chrome predates DownloadItem.tabId (Chrome 116+).
  const download = item as chrome.downloads.DownloadItem & {
    tabId?: number;
  };
  if (download.tabId === undefined || download.tabId < 0) return;
  void (async () => {
    try {
      await chrome.downloads.pause(download.id);
    } catch {
      // Pause can race with a download that already completed; ignore.
    }
    const recorded = await updatePolicyState((state) => {
      if (
        state.takeover ||
        !state.agentTabs.includes(download.tabId as number)
      ) {
        return null;
      }
      return {
        pendingDownloads: [
          ...state.pendingDownloads,
          {
            id: download.id,
            filename: download.filename,
            url: download.url,
          },
        ],
      };
    }).then((state) =>
      state.pendingDownloads.some((entry) => entry.id === download.id),
    );
    if (recorded) await updateBadge();
  })().catch(console.error);
});

listenForReminderClicks();

// Observe committed policy changes only. Loading a profile, enabling the
// permission or reconnecting must never replay the backlog.
const queueReminder = createReminderQueue();
chrome.storage.local.onChanged.addListener(({ policyState }) => {
  if (!policyState) return;
  const change = reminderChange(
    policyState.oldValue?.recentDenials ?? [],
    policyState.newValue?.recentDenials ?? [],
  );
  if (change) void queueReminder(change);
});

// Re-pairing rotates the pairing token. The offscreen cannot watch storage
// itself (only chrome.runtime is available there), so the SW forwards token
// changes to it — this also covers clears (token → null), which tear the
// socket down until a new pairing completes.
chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== 'local' || !changes.policyState) return;
  const oldToken = (
    changes.policyState.oldValue as { pairingToken?: string | null } | undefined
  )?.pairingToken;
  const newToken = (
    changes.policyState.newValue as { pairingToken?: string | null } | undefined
  )?.pairingToken;
  if (newToken === oldToken) return;
  connectOffscreen().catch(console.error);
});

async function initialize(): Promise<void> {
  await clearSessionScoped();
  // ADR-0038: resolve the fresh-install/upgrade default once and pin it,
  // before the first command can be evaluated against it.
  await persistPermissionModeOnce();
  await updateBadge();
  await connectOffscreen();
}

// The human surface is the side panel (ADR-0010). Make the extension icon
// a one-click trigger to open the panel on the active tab. Re-applied on
// every SW wake so a disable/re-enable in chrome://extensions recovers the
// behaviour without waiting for the next browser restart.
async function ensurePanelBehavior(): Promise<void> {
  try {
    await chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true });
  } catch (error: unknown) {
    console.error(error);
  }
}

// Initialize offscreen document on extension install/startup
chrome.runtime.onInstalled.addListener(() => {
  initialize().catch(console.error);
  ensurePanelBehavior().catch(console.error);
});

chrome.runtime.onStartup.addListener(() => {
  initialize().catch(console.error);
  ensurePanelBehavior().catch(console.error);
});

// Also try on SW wake — if the offscreen was killed or the proxy restarted
// while we slept, this reconnects it with the stored token. The panel
// behaviour must also be re-applied on every wake (findings #4, #5).
connectOffscreen().catch(console.error);
ensurePanelBehavior().catch(console.error);
