// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  spyOn,
} from 'bun:test';
import {
  listenForReminderClicks,
  observeApprovalClicks,
  openApprovals,
} from '../src/approval-navigation';
import { REMINDER_ID } from '../src/approval-reminders';

type Listener = (changes: Record<string, chrome.storage.StorageChange>) => void;
const globals = globalThis as Record<string, unknown>;
let previous: unknown;

function browser() {
  const listeners = new Set<Listener>();
  const messageListeners = new Set<(message: unknown) => void>();
  const values = new Map<string, number>();
  const session = {
    get: async (key: string) => ({ [key]: values.get(key) }),
    set: async (data: Record<string, number>) => {
      for (const [key, newValue] of Object.entries(data)) {
        values.set(key, newValue);
        for (const listener of listeners) listener({ [key]: { newValue } });
      }
    },
    remove: async (key: string) => values.delete(key),
    onChanged: {
      addListener: (listener: Listener) => listeners.add(listener),
      removeListener: (listener: Listener) => listeners.delete(listener),
    },
  };
  const windows = {
    getCurrent: async () => ({ id: 4 }),
    getLastFocused: mock(
      (_options: unknown, cb: (target?: { id?: number }) => void) =>
        cb({ id: 4 }),
    ),
    update: mock(async () => {}),
  };
  const open = mock(async () => {});
  const sidePanel: { open?: typeof open } = { open };
  const runtime = {
    lastError: undefined as chrome.runtime.LastError | undefined,
    sendMessage: mock(async (message: unknown) => {
      for (const listener of messageListeners) listener(message);
    }),
    onMessage: {
      addListener: (listener: (message: unknown) => void) =>
        messageListeners.add(listener),
      removeListener: (listener: (message: unknown) => void) =>
        messageListeners.delete(listener),
    },
  };
  globals.chrome = { windows, runtime, sidePanel, storage: { session } };
  return {
    open,
    windows,
    sidePanel,
    runtime,
    values,
    listeners,
    messageListeners,
  };
}

const flush = () => new Promise<void>((resolve) => queueMicrotask(resolve));

describe('notification click routing', () => {
  beforeEach(() => {
    previous = globals.chrome;
  });
  afterEach(() => {
    globals.chrome = previous;
  });

  it('starts listening when permission is granted in a running worker', async () => {
    const { open } = browser();
    const granted: Array<() => void> = [];
    const clicks: Array<(id: string) => void> = [];
    const worker = globals.chrome as Record<string, unknown>;
    worker.permissions = {
      onAdded: { addListener: (fn: () => void) => granted.push(fn) },
    };
    listenForReminderClicks();
    worker.notifications = {
      onClicked: {
        hasListener: (fn: (id: string) => void) => clicks.includes(fn),
        addListener: (fn: (id: string) => void) => clicks.push(fn),
      },
    };
    granted[0]();
    granted[0]();
    expect(clicks).toHaveLength(1);
    clicks[0]('unrelated');
    expect(open).not.toHaveBeenCalled();
    clicks[0](REMINDER_ID);
    await flush();
    expect(open).toHaveBeenCalledTimes(1);
  });

  it('opens the last normal window and selects Approvals only there', async () => {
    const { open, windows, listeners, messageListeners } = browser();
    const target = mock(() => {});
    const other = mock(() => {});
    const stop = observeApprovalClicks(target);
    windows.getCurrent = async () => ({ id: 5 });
    const stopOther = observeApprovalClicks(other);
    await flush();
    openApprovals();
    await flush();
    expect(windows.getLastFocused.mock.calls[0][0]).toEqual({
      windowTypes: ['normal'],
    });
    expect(open).toHaveBeenCalledWith({ windowId: 4 });
    expect(windows.update).toHaveBeenCalledWith(4, { focused: true });
    expect(target).toHaveBeenCalledTimes(1);
    expect(other).not.toHaveBeenCalled();
    stop();
    stopOther();
    expect(listeners.size).toBe(0);
    expect(messageListeners.size).toBe(0);
  });

  it('falls back to the mounted panel in the target window when opening fails', async () => {
    const { open, windows, values } = browser();
    const warn = spyOn(console, 'warn').mockImplementation(() => {});
    open.mockRejectedValue(new Error('Chrome did not open the panel'));
    const target = mock(() => {});
    const other = mock(() => {});
    const stop = observeApprovalClicks(target);
    windows.getCurrent = async () => ({ id: 5 });
    const stopOther = observeApprovalClicks(other);
    try {
      await flush();
      openApprovals();
      await flush();
      expect(windows.update).toHaveBeenCalledWith(4, { focused: true });
      expect(target).toHaveBeenCalledTimes(1);
      expect(other).not.toHaveBeenCalled();
      expect(values.size).toBe(0);
    } finally {
      stop();
      stopOther();
      warn.mockRestore();
    }
  });

  it('leaves a later manual open alone when no panel receives the fallback', async () => {
    const { open, runtime, values } = browser();
    const warn = spyOn(console, 'warn').mockImplementation(() => {});
    open.mockRejectedValue(new Error('Chrome did not open the panel'));
    runtime.sendMessage.mockRejectedValue(new Error('No receiver'));
    const after = mock(() => {});
    try {
      openApprovals();
      await flush();
      expect(runtime.sendMessage).toHaveBeenCalledTimes(1);
      const stop = observeApprovalClicks(after);
      await flush();
      stop();
      expect(after).not.toHaveBeenCalled();
      expect(values.size).toBe(0);
    } finally {
      warn.mockRestore();
    }
  });

  it('leaves the windows alone when Chrome cannot find the target', () => {
    const { open, runtime, windows } = browser();
    windows.getLastFocused.mockImplementationOnce((_options, cb) => cb({}));
    openApprovals();
    runtime.lastError = { message: 'Window lookup failed' };
    openApprovals();
    expect(open).not.toHaveBeenCalled();
    expect(windows.update).not.toHaveBeenCalled();
  });

  it('delivers a click before mount exactly once and discards stale navigation', async () => {
    const { values } = browser();
    const select = mock(() => {});
    openApprovals();
    await flush();
    const stop = observeApprovalClicks(select);
    await flush();
    stop();
    expect(select).toHaveBeenCalledTimes(1);
    expect(values.size).toBe(0);
    openApprovals();
    await flush();
    for (const key of values.keys()) values.set(key, Date.now() - 60_000);
    const stopAgain = observeApprovalClicks(select);
    await flush();
    stopAgain();
    expect(select).toHaveBeenCalledTimes(1);
    expect(values.size).toBe(0);
  });

  it('focuses Chrome without queuing a future jump on Chrome 114–115', async () => {
    const { windows, sidePanel, values } = browser();
    delete sidePanel.open;
    openApprovals();
    await flush();
    expect(windows.update).toHaveBeenCalledWith(4, { focused: true });
    expect(values.size).toBe(0);
  });
});
