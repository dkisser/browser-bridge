// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// The one place that imports background.ts.
//
// Bun evaluates a module once per test run, so background.ts registers its
// chrome.runtime.onMessage listener exactly once — against the chrome stub
// of whichever test file imported it first. Two files imported it with two
// different stubs, and the second file's stub never saw the registration:
// its listener was undefined and its tests failed. Which file won depended
// on how Bun ordered the files, so it failed on CI and passed locally.
//
// One importer and one stub: the registration and the stub now always belong
// together, whatever order the files run in.
//
// The stub below only has to survive background.ts's import-time side
// effects — the listener registrations and the offscreen handshake. The
// tests install their own richer stub before their own cases run, and
// background.ts reads chrome.* at call time, so the handlers those tests
// drive see their own mock.

export type ServiceWorkerListener = (
  request: unknown,
  sender: unknown,
  sendResponse: (response?: unknown) => void,
) => boolean | undefined;

const onMessageListeners: ServiceWorkerListener[] = [];
type StorageChanges = Record<string, chrome.storage.StorageChange>;
const localChangeListeners: ((changes: StorageChanges) => void)[] = [];

const globals = globalThis as Record<string, unknown>;

globals.chrome = {
  runtime: {
    onMessage: {
      addListener: (fn: ServiceWorkerListener) => {
        onMessageListeners.push(fn);
      },
    },
    onInstalled: { addListener: () => {} },
    onStartup: { addListener: () => {} },
    getContexts: async () => [],
    id: 'test',
    getURL: (path: string) => `chrome-extension://test/${path}`,
    sendMessage: async () => ({ connected: false }),
    ContextType: { OFFSCREEN_DOCUMENT: 'OFFSCREEN_DOCUMENT' },
  },
  storage: {
    local: {
      get: async () => ({}),
      set: async () => {},
      onChanged: {
        addListener: (fn: (changes: StorageChanges) => void) => {
          localChangeListeners.push(fn);
        },
      },
    },
    onChanged: { addListener: () => {} },
  },
  permissions: { onAdded: { addListener: () => {} } },
  tabs: {
    onRemoved: { addListener: () => {} },
  },
  // agent-group.ts registers on this one at import time too.
  windows: { onRemoved: { addListener: () => {} } },
  downloads: { onCreated: { addListener: () => {} } },
  offscreen: {
    createDocument: async () => {},
    Reason: { WEB_RTC: 'WEB_RTC' },
  },
  sidePanel: { setPanelBehavior: async () => {} },
};

const background = await import('../../src/background');

/**
 * The listener background.ts registered, caught by the stub above.
 *
 * This is the function Chrome would call for a message to the service
 * worker, so driving it is driving the real handler rather than a mock of
 * one.
 */
export const serviceWorkerListener: ServiceWorkerListener =
  onMessageListeners[0];

export function emitLocalStorageChanges(changes: StorageChanges): void {
  for (const listener of localChangeListeners) listener(changes);
}

export const { handleCommand, assertTakeoverUnchanged } = background;
