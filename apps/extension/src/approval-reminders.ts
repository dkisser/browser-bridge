// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import {
  type Denial,
  denialKey,
  isOriginRequestReason,
} from '@browser-bridge/shared';

export const REMINDER_PERMISSION = { permissions: ['notifications'] };
export const REMINDER_ID = 'pending-approvals';

// ADR-0046. A legacy ADR-0040 dismissed-origin card (origin_ignored) may
// still be in a stored queue, but asking about it on the desktop would defeat
// the dismissal. Under ADR-0072 a retry under a stance raises no card at all.
function requests(denials: Denial[]): Set<string> {
  return new Set(
    denials
      .filter(
        ({ reason }) =>
          (isOriginRequestReason(reason) && reason !== 'origin_ignored') ||
          reason === 'approval_required' ||
          reason === 'action_out_of_scope',
      )
      .map(denialKey),
  );
}

export interface ReminderChange {
  count: number;
  hasNewRequest: boolean;
}

// Compare card identities, not positions or badge counts. Even at the
// queue's size limit a new request can replace an old one.
export function reminderChange(
  previous: Denial[],
  current: Denial[],
): ReminderChange | null {
  const before = requests(previous);
  const after = requests(current);
  const hasNewRequest = [...after].some((key) => !before.has(key));
  if (!hasNewRequest && before.size === after.size) return null;
  return { count: after.size, hasNewRequest };
}

// The notifications API only supports callbacks on Chrome 114 and 115.
function notificationCall<T>(
  call: (done: (result: T) => void) => void,
): Promise<T> {
  return new Promise((resolve, reject) => {
    call((result) => {
      const error = chrome.runtime.lastError;
      if (error) reject(new Error(error.message));
      else resolve(result);
    });
  });
}

export async function clearReminder(): Promise<void> {
  await notificationCall<boolean>((done) =>
    chrome.notifications.clear(REMINDER_ID, done),
  );
}

async function showReminder({ count, hasNewRequest }: ReminderChange) {
  if (!(await chrome.permissions.contains(REMINDER_PERMISSION))) return;
  if (count === 0) return clearReminder();

  const message =
    count === 1 ? '1 approval pending' : `${count} approvals pending`;
  const updated = await notificationCall<boolean>((done) =>
    chrome.notifications.update(REMINDER_ID, { message }, done),
  );
  // update returns false after a swipe or expiry. A decreasing count must
  // never revive a closed notification.
  if (!updated && hasNewRequest) {
    await notificationCall<string>((done) =>
      chrome.notifications.create(
        REMINDER_ID,
        {
          type: 'basic',
          iconUrl: 'icon-128.png',
          title: 'Browser Bridge',
          message,
        },
        done,
      ),
    );
  }
}

// Keep the notification API off the command path. Serializing these writes
// prevents a slow create from landing after the last card has been cleared.
export function createReminderQueue() {
  let pending = Promise.resolve();
  return (change: ReminderChange) => {
    pending = pending
      .then(() => showReminder(change))
      .catch((error: unknown) =>
        console.warn(
          'Browser Bridge could not update the approval reminder',
          error,
        ),
      );
    return pending;
  };
}
