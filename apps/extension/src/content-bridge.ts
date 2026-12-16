// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Content-script bridge: encapsulates the inject → wait-for-listener → send
// loop so the rest of the SW can call it through a single, testable seam.
//
// The previous implementation blocked on a hard 100ms sleep after
// `executeScript` and let every failure surface as the generic
// "Could not establish connection. Receiving end does not exist." — which
// masked tab-closed, restricted-page, and CSP-denied failures behind one
// opaque message. This wrapper classifies each failure mode so callers (and
// end users via the MCP tool error path) get an actionable reason code.

import type { ContentScriptUnavailableReason } from '@browser-bridge/shared';

export interface ChromeLike {
  tabs: {
    sendMessage: (tabId: number, message: unknown) => Promise<unknown>;
    get: (tabId: number) => Promise<chrome.tabs.Tab>;
  };
  scripting: {
    executeScript: (injection: {
      target: { tabId: number };
      files: string[];
    }) => Promise<unknown>;
  };
}

const CONTENT_SCRIPT_FILES = ['content.js'];

const PING_INTERVAL_MS = 50;
const LISTENER_WAIT_TIMEOUT_MS = 2000;

// URLs where chrome.scripting.executeScript is not allowed. Content
// scripts can never reach these pages — surface a clean error instead of
// letting the generic "Receiving end does not exist" mask the real cause.
//
// Note: this is independent of `originOf`'s policy-layer gating, which
// only blocks http(s)-vs-everything for *command* evaluation. The bridge
// needs the *injection* surface; a page can be policy-allowed (e.g. via a
// per-origin grant) yet still reject executeScript if it lives at one of
// these schemes. Keep the two lists separate.
const RESTRICTED_URL_PREFIXES = [
  'chrome://',
  'chrome-extension://',
  'chrome-devtools://',
  'chrome-error://',
  'chrome-search://',
  'chrome-untrusted://',
  'edge://',
  'brave://',
  'devtools://',
  'view-source:',
  'data:',
];

const RECEIVING_END_PATTERN = /Receiving end does not exist/i;

// A reply from the content script that is not a clean success: either
// status:'error' or an ambiguous/empty response. Distinct from a Chrome
// transport rejection because the message may have reached the page and the
// command may already have run, so it must never be retried optimistically.
class ContentScriptResponseError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ContentScriptResponseError';
  }
}

export class ContentScriptUnavailableError extends Error {
  readonly reason: ContentScriptUnavailableReason;
  readonly tabId: number;
  readonly url: string | undefined;

  constructor(
    message: string,
    reason: ContentScriptUnavailableReason,
    tabId: number,
    url?: string,
  ) {
    super(message);
    this.name = 'ContentScriptUnavailableError';
    this.reason = reason;
    this.tabId = tabId;
    this.url = url;
  }
}

function isRestrictedUrl(url: string | undefined): boolean {
  if (!url) return true;
  return RESTRICTED_URL_PREFIXES.some((prefix) => url.startsWith(prefix));
}

function isReceivingEndError(err: unknown): boolean {
  return err instanceof Error && RECEIVING_END_PATTERN.test(err.message);
}

async function pingContentScript(
  chrome: ChromeLike,
  tabId: number,
): Promise<boolean> {
  try {
    const response = (await chrome.tabs.sendMessage(tabId, {
      type: 'ping',
    })) as { type?: string } | undefined;
    return response?.type === 'pong';
  } catch {
    return false;
  }
}

async function waitForListener(
  chrome: ChromeLike,
  tabId: number,
  timeoutMs: number,
): Promise<boolean> {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (await pingContentScript(chrome, tabId)) return true;
    await new Promise((resolve) => setTimeout(resolve, PING_INTERVAL_MS));
  }
  return false;
}

/**
 * Make sure a content-script listener is registered on the given tab.
 *
 * Distinguishes between tab-gone, restricted-page, injection-failed, and
 * listener-never-registered. Each path produces a distinct reason code on
 * {@link ContentScriptUnavailableError} so the upstream tool layer can
 * surface an actionable message instead of the generic Chrome error.
 */
export async function ensureContentScript(
  chrome: ChromeLike,
  tabId: number,
): Promise<void> {
  let tab: chrome.tabs.Tab;
  try {
    tab = await chrome.tabs.get(tabId);
  } catch (err) {
    throw new ContentScriptUnavailableError(
      `tab ${tabId} is no longer available${
        err instanceof Error ? `: ${err.message}` : ''
      }`,
      'tab_not_found',
      tabId,
    );
  }

  if (isRestrictedUrl(tab.url)) {
    throw new ContentScriptUnavailableError(
      `cannot interact with restricted page${
        tab.url ? ` (${tab.url})` : ' — tab has no URL yet'
      }`,
      'restricted_page',
      tabId,
      tab.url,
    );
  }

  // Listener already responsive — nothing to do.
  if (await pingContentScript(chrome, tabId)) return;

  try {
    await chrome.scripting.executeScript({
      target: { tabId },
      files: CONTENT_SCRIPT_FILES,
    });
  } catch (err) {
    throw new ContentScriptUnavailableError(
      `failed to inject content script into ${tab.url}: ${
        err instanceof Error ? err.message : String(err)
      }`,
      'injection_failed',
      tabId,
      tab.url,
    );
  }

  if (!(await waitForListener(chrome, tabId, LISTENER_WAIT_TIMEOUT_MS))) {
    throw new ContentScriptUnavailableError(
      `content script did not register a listener in ${tab.url} within ${LISTENER_WAIT_TIMEOUT_MS}ms`,
      'no_listener',
      tabId,
      tab.url,
    );
  }
}

/**
 * Send a message to the content script on the given tab, ensuring it's
 * loaded and listening first when the optimistic send finds no receiver.
 *
 * The optimistic path exists because `ensureContentScript` costs a
 * `tabs.get` plus a ping round trip before every DOM command, while in the
 * common case the listener is already there. Instead of checking first, send
 * once; a Chrome transport rejection means the message was never delivered
 * (no listener, closed tab, restricted page), so it is safe to ensure and
 * retry once. A content script response (`status: 'error'`) proves the
 * message arrived and the command may have acted — it is never retried.
 *
 * Wraps a mid-command "Receiving end does not exist" as
 * {@link ContentScriptUnavailableError} with reason `no_listener` so the
 * caller doesn't have to pattern-match the Chrome error string.
 *
 * `beforeSend` runs immediately before each send attempt. That is the only
 * seam where a check is worth having: everything before the first attempt is
 * the part the caller cannot take back, and a re-ensure on the retry path is
 * another await that can reopen the window, so the check runs again there.
 *
 * `options.skipEnsure` is kept for callers that already ensured this tab (a
 * batch); the optimistic attempt and its ensure-and-retry fallback are the
 * same either way, so the hint no longer changes the path.
 */
export async function dispatchToContentScript(
  chrome: ChromeLike,
  tabId: number,
  message: Record<string, unknown>,
  beforeSend?: () => void | Promise<void>,
  _options?: { skipEnsure?: boolean },
): Promise<unknown> {
  await beforeSend?.();
  try {
    return await sendCommand(chrome, tabId, message);
  } catch (err) {
    // A reply from the page means the command may already have run.
    if (err instanceof ContentScriptResponseError) throw err;
    if (!isReceivingEndError(err)) {
      // Other transport rejections are ambiguous: "the message port closed
      // before a response was received" arrives after the listener may have
      // executed the command and the document went away. Never resend those;
      // still run ensure to turn a closed tab or restricted page into its
      // precise reason code, and otherwise propagate the original error.
      await ensureContentScript(chrome, tabId);
      throw err;
    }
  }

  // "Receiving end does not exist" proves nothing was delivered. Ensure the
  // content script is there (this also classifies closed tabs and restricted
  // pages), re-run the policy re-check because the await reopened its
  // window, and retry once.
  await ensureContentScript(chrome, tabId);
  await beforeSend?.();
  try {
    return await sendCommand(chrome, tabId, message);
  } catch (err) {
    if (err instanceof ContentScriptResponseError) throw err;
    if (!isReceivingEndError(err)) throw err;
    // Still no receiver after a successful ensure: Chrome reports this both
    // for a listener that disappeared and for a tab that is gone. The cheap
    // re-check is worth the precise reason code.
    let tabStillExists = true;
    try {
      await chrome.tabs.get(tabId);
    } catch {
      tabStillExists = false;
    }
    throw new ContentScriptUnavailableError(
      tabStillExists
        ? `content script on tab ${tabId} stopped responding mid-command`
        : `tab ${tabId} was closed during command`,
      tabStillExists ? 'no_listener' : 'tab_not_found',
      tabId,
    );
  }
}

/**
 * One round trip to the content script, with the response envelope unwrapped.
 *
 * Split out so the retry path in {@link dispatchToContentScript} sends the
 * same message the first attempt did.
 */
async function sendCommand(
  chrome: ChromeLike,
  tabId: number,
  message: Record<string, unknown>,
): Promise<unknown> {
  const response = (await chrome.tabs.sendMessage(tabId, message)) as
    | { status?: string; data?: unknown; error?: string }
    | undefined;
  if (response?.status === 'error') {
    throw new ContentScriptResponseError(
      response.error ?? 'Content script command failed',
    );
  }
  if (response?.status === 'ok') {
    return response.data;
  }
  // An undefined/unknown reply is ambiguous: the command may have run, so it
  // is reported as a delivery-uncertain failure rather than retried.
  throw new ContentScriptResponseError('Content script did not respond');
}
