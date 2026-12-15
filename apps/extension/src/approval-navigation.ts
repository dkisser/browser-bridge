// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { REMINDER_ID } from './approval-reminders';

// The optional API can first become available while this worker is running.
// Register synchronously on subsequent wakes so clicks wake the worker too.
export function listenForReminderClicks(): void {
  const handleClick = (id: string) => {
    if (id === REMINDER_ID) openApprovals();
  };
  const register = () => {
    const event = chrome.notifications?.onClicked;
    if (event && !event.hasListener(handleClick))
      event.addListener(handleClick);
  };
  register();
  chrome.permissions.onAdded.addListener(register);
}

// A freshly opened panel may not have mounted yet when open() resolves.
// Deliver the click through session storage so both fresh and already-open
// panels see it. An abandoned click must not hijack a later manual open.
const clickKey = (windowId: number) => `approvalClick:${windowId}`;
const CLICK_LIFETIME_MS = 10_000;
const APPROVAL_CLICK_FALLBACK = 'approval_click_fallback';

export function openApprovals(): void {
  chrome.windows.getLastFocused({ windowTypes: ['normal'] }, (target) => {
    if (chrome.runtime.lastError || target?.id === undefined) return;
    const windowId = target.id;
    // Start open in the gesture callback, before awaiting a focus change.
    if (chrome.sidePanel.open) {
      void chrome.sidePanel
        .open({ windowId })
        .then(
          () =>
            chrome.storage.session.set({ [clickKey(windowId)]: Date.now() }),
          (error: unknown) => {
            console.warn(
              'Browser Bridge could not open the approval panel',
              error,
            );
            // An already-mounted panel can still respond. A transient
            // message leaves no redirect for a later manual open.
            return chrome.runtime
              .sendMessage({ type: APPROVAL_CLICK_FALLBACK, windowId })
              .catch(() => {}); // The target panel may be closed.
          },
        )
        .catch(console.warn);
    }
    void chrome.windows.update(windowId, { focused: true }).catch(console.warn);
  });
}

export function observeApprovalClicks(onClick: () => void): () => void {
  let disposed = false;
  let key: string | undefined;
  let lastClick = 0;
  const handle = (at: unknown) => {
    if (disposed || !key || typeof at !== 'number' || at <= lastClick) return;
    lastClick = at;
    void chrome.storage.session.remove(key).catch(console.warn);
    if (Date.now() - at < CLICK_LIFETIME_MS) onClick();
  };
  const listener = (changes: Record<string, chrome.storage.StorageChange>) => {
    if (key) handle(changes[key]?.newValue);
  };
  const handleFallback = (request: unknown) => {
    if (disposed || !key || !request || typeof request !== 'object') return;
    const message = request as { type?: unknown; windowId?: unknown };
    if (
      message.type === APPROVAL_CLICK_FALLBACK &&
      typeof message.windowId === 'number' &&
      clickKey(message.windowId) === key
    ) {
      onClick();
    }
  };
  void chrome.windows
    .getCurrent()
    .then(async ({ id }) => {
      if (disposed || id === undefined) return;
      key = clickKey(id);
      chrome.storage.session.onChanged.addListener(listener);
      chrome.runtime.onMessage.addListener(handleFallback);
      handle((await chrome.storage.session.get(key))[key]);
    })
    .catch(console.warn);
  return () => {
    disposed = true;
    chrome.storage.session.onChanged.removeListener(listener);
    chrome.runtime.onMessage.removeListener(handleFallback);
  };
}
