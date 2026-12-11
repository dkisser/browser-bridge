// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// The one place that imports offscreen.ts.
//
// Bun evaluates a module once per test run, so offscreen.ts registers its
// chrome.runtime.onMessage listener exactly once — with the chrome stub of
// whichever test file imported it first. Two files imported it with two
// different stubs, and the second file's stub never saw the registration:
// its listener was undefined and its tests failed. Which file won depended
// on the order Bun ran the files in, so it failed on CI and passed locally.
//
// One importer and one stub: the registration and the stub now always belong
// together, whatever order the files run in.
//
// The stub is installed here rather than in a test because the module
// registers its listener at import time — the import has to come after the
// stub, and only this module controls both.

export type Listener = (
  request: unknown,
  sender: unknown,
  sendResponse: (response: unknown) => void,
) => boolean | undefined;

/**
 * A WebSocket that records what it was sent and never opens.
 *
 * The module reads the global WebSocket when it opens a socket, not when it
 * is loaded, so this takes effect for a module that was imported earlier.
 */
export class FakeSocket {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;

  readyState: number = FakeSocket.OPEN;
  closed = false;
  sent: string[] = [];

  constructor(
    readonly url: string,
    readonly protocols?: string | string[],
  ) {}

  addEventListener(): void {}
  removeEventListener(): void {}
  close(): void {
    this.closed = true;
    this.readyState = FakeSocket.CLOSED;
  }
  send(data: string): void {
    this.sent.push(data);
  }
}

/** Every socket the module opened, oldest first. */
export const sockets: FakeSocket[] = [];

class FakeWebSocket extends FakeSocket {
  constructor(url: string, protocols?: string | string[]) {
    super(url, protocols);
    sockets.push(this);
  }
}

const globals = globalThis as Record<string, unknown>;

globals.WebSocket = FakeWebSocket;

const listeners: Listener[] = [];

globals.chrome = {
  runtime: {
    onMessage: {
      addListener: (l: Listener) => {
        listeners.push(l);
      },
    },
    sendMessage: () => Promise.resolve(),
  },
};

const offscreen = await import('../../src/offscreen');

/** The listener offscreen.ts registered, caught by the stub above. */
export const listener: Listener = listeners[0];

/** The address the offscreen document dials. */
export const { LOCAL_WS_URL } = offscreen;
