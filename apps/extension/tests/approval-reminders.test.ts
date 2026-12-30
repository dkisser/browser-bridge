// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { afterEach, describe, expect, it, spyOn } from 'bun:test';
import type { Denial } from '@browser-bridge/shared';
import {
  createReminderQueue,
  REMINDER_ID,
  reminderChange,
} from '../src/approval-reminders';

const site: Denial = {
  command: 'click',
  origin: 'https://private.example',
  detail: 'Confidential detail',
  reason: 'origin_not_approved',
};
const once: Denial = { ...site, reason: 'approval_required', command: 'type' };
const ignored: Denial = { ...site, reason: 'origin_ignored' };

describe('which approvals earn desktop reminders', () => {
  it('counts site and one-time requests, omitting silent and Dismiss-only cards', () => {
    const denials: Denial[] = [
      site,
      once,
      { ...site, reason: 'action_out_of_scope' },
      ignored,
      { ...site, reason: 'request_dismissed' },
      { ...site, reason: 'human_assist_active' },
      { ...site, reason: 'origin_blocked' },
      { ...site, reason: 'origin_denied' },
      { ...site, reason: 'unknown_command' },
    ];
    expect(reminderChange([], denials)).toEqual({
      count: 3,
      hasNewRequest: true,
    });
  });

  it('does not replay old cards, retries, reordering or a dismissed origin', () => {
    expect(
      reminderChange([site, once], [once, { ...site, detail: 'retry' }]),
    ).toBeNull();
    expect(reminderChange([], [ignored])).toBeNull();
    expect(reminderChange([ignored], [{ ...site, mode: 'strict' }])).toEqual({
      count: 1,
      hasNewRequest: true,
    });
  });

  it('detects a new request even when it displaces another at the queue limit', () => {
    const full = Array.from({ length: 20 }, (_, i) => ({
      ...site,
      origin: `https://site${i}.example`,
    }));
    expect(reminderChange(full, [once, ...full.slice(0, -1)])).toEqual({
      count: 20,
      hasNewRequest: true,
    });
  });
});

const globals = globalThis as Record<string, unknown>;
let previous: unknown;
function desktop() {
  previous = globals.chrome;
  const calls: string[] = [];
  const notifications = new Map<
    string,
    chrome.notifications.NotificationOptions<true>
  >();
  const runtime: { lastError?: { message: string } } = {};
  const permissions = { contains: async () => true };
  const api = {
    create(
      id: string,
      options: chrome.notifications.NotificationOptions<true>,
      done: (id: string) => void,
    ) {
      calls.push('create');
      queueMicrotask(() => {
        notifications.set(id, options);
        done(id);
      });
    },
    update(
      id: string,
      options: chrome.notifications.NotificationOptions,
      done: (updated: boolean) => void,
    ) {
      calls.push('update');
      const existing = notifications.get(id);
      if (existing) Object.assign(existing, options);
      done(Boolean(existing));
    },
    clear(id: string, done: (cleared: boolean) => void) {
      calls.push('clear');
      done(notifications.delete(id));
    },
  };
  globals.chrome = { notifications: api, runtime, permissions };
  return {
    notifications,
    permissions,
    calls,
    runtime,
    queue: createReminderQueue(),
  };
}

describe('one desktop notification, independent of the badge', () => {
  afterEach(() => {
    globals.chrome = previous;
  });

  it('needs permission and never replays an existing queue on opt-in', async () => {
    const { queue, permissions, calls } = desktop();
    permissions.contains = async () => false;
    await queue({ count: 1, hasNewRequest: true });
    permissions.contains = async () => true;
    expect(reminderChange([site], [site])).toBeNull();
    expect(calls).toEqual([]);
  });

  it('merges arrivals, decreases the displayed total and clears at zero', async () => {
    const { queue, notifications, calls } = desktop();
    await Promise.all(
      [1, 2, 3].map((count) => queue({ count, hasNewRequest: true })),
    );
    expect(calls.filter((call) => call === 'create')).toHaveLength(1);
    expect(notifications.size).toBe(1);
    expect(notifications.get(REMINDER_ID)).toEqual({
      title: 'Browser Bridge',
      type: 'basic',
      iconUrl: 'icon-128.png',
      message: '3 approvals pending',
    });
    await queue({ count: 1, hasNewRequest: false });
    expect(notifications.get(REMINDER_ID)?.message).toBe('1 approval pending');
    await queue({ count: 0, hasNewRequest: false });
    expect(notifications.size).toBe(0);
  });

  it('only a distinct new request can revive a swiped or expired banner', async () => {
    const { queue, notifications } = desktop();
    await queue({ count: 3, hasNewRequest: true });
    notifications.clear();
    await queue({ count: 4, hasNewRequest: true });
    expect(notifications.get(REMINDER_ID)?.message).toBe('4 approvals pending');
    notifications.clear();
    await queue({ count: 3, hasNewRequest: false });
    expect(notifications.size).toBe(0);
  });

  it('recovers after a notification error and orders a racing clear after create', async () => {
    const { runtime, queue, notifications, calls } = desktop();
    const warning = spyOn(console, 'warn').mockImplementation(() => {});
    try {
      runtime.lastError = { message: 'Notifications unavailable' };
      await queue({ count: 1, hasNewRequest: true });
      expect(warning).toHaveBeenCalledTimes(1);
      delete runtime.lastError;
      await Promise.all([
        queue({ count: 2, hasNewRequest: true }),
        queue({ count: 0, hasNewRequest: false }),
      ]);
      expect(calls.slice(-2)).toEqual(['create', 'clear']);
      expect(notifications.size).toBe(0);
    } finally {
      warning.mockRestore();
    }
  });
});
