import { describe, expect, it } from 'bun:test';
import { readFileSync } from 'node:fs';
import { FakeSocket, listener, sockets } from './helpers/offscreen-env';
import { sourceFilesIn } from './helpers/source-files';

// The offscreen document holds the extension's one WebSocket to the control
// plane, and the service worker asks it to (re)connect on every wake.
//
// The wake must not replace a socket that is still good. It used to: the
// worker closed the live socket every time it woke, and the command that
// woke it had arrived on that socket — so its response went out through a
// socket that was already gone, was dropped, and the caller timed out with
// nothing in the log to say why. The first command after the worker slept
// always failed.
//
// These tests drive the real message handler: the module is imported once,
// with a stubbed chrome and a stubbed WebSocket, and the listener it
// registers is what the assertions talk to. The module keeps its socket
// between calls, so each test starts by rotating the token — which is the
// one case that legitimately replaces the socket.
//
// The import and the stubs live in helpers/offscreen-env.ts because offscreen
// registers its listener at import time: Bun evaluates a module once per
// test run, so a second file importing it would never see the registration.

/** The message the service worker sends on every wake. */
function connectWs(token: string | null): void {
  const answered: unknown[] = [];
  const handled = listener?.({ type: 'connect_ws', token }, {}, (response) => {
    answered.push(response);
  });
  expect(handled).toBe(true);
  expect(answered).toHaveLength(1);
}

/** The socket the module is holding right now. */
function live(): FakeSocket {
  const socket = sockets[sockets.length - 1];
  expect(socket).toBeDefined();
  return socket;
}

describe('the offscreen socket survives a service worker wake', () => {
  it('keeps the socket when the token has not changed', () => {
    connectWs('token-keep');
    const socket = live();
    const before = sockets.length;

    // The wake: the same token, the socket still open.
    connectWs('token-keep');

    expect(sockets.length).toBe(before);
    expect(socket.closed).toBe(false);
  });

  it('replaces the socket when the token rotates', () => {
    connectWs('token-old');
    const first = live();

    // Re-pairing: the token changes, so the old socket is no longer
    // authenticated and cannot be kept.
    connectWs('token-new');

    expect(sockets.length).toBeGreaterThan(1);
    expect(first.closed).toBe(true);
    expect(live().protocols).toEqual(['token-new']);
  });

  it('replaces a socket that is no longer open', () => {
    connectWs('token-dead');
    const first = live();
    first.readyState = FakeSocket.CLOSED;
    const before = sockets.length;

    connectWs('token-dead');

    expect(sockets.length).toBe(before + 1);
  });

  // Bun evaluates a module once per test run, so offscreen.ts registers its
  // listener exactly once — against the chrome stub of whichever file
  // imported it first. A second importer means this file's listener is
  // undefined and these tests fail, in an order that depends on how Bun runs
  // the files: it failed on CI (Bun 1.4.5) and passed locally (Bun 1.3.14).
  // The helper is the only importer; this keeps it that way, loudly, instead
  // of leaving the next person to rediscover it from a red build.
  it('is imported from one place only', () => {
    // The whole apps/ tree, not just the tests: a source file importing the
    // offscreen module would register its listener against that file's stub
    // just as surely as another test file would.
    const appsRoot = new URL('../../', import.meta.url);
    const importers: string[] = [];
    for (const file of sourceFilesIn(appsRoot)) {
      const source = readFileSync(file, 'utf8');
      const imports =
        /from\s+['"][^'"]*offscreen['"]|import\(\s*['"][^'"]*offscreen['"]/;
      if (imports.test(source)) {
        importers.push(file.pathname);
      }
    }
    expect(importers).toEqual([
      new URL('extension/tests/helpers/offscreen-env.ts', appsRoot).pathname,
    ]);
  });

  it('drops the socket when the worker reports no token', () => {
    connectWs('token-unpaired');
    const first = live();
    const before = sockets.length;

    connectWs(null);

    expect(first.closed).toBe(true);
    // No token means no connection to open.
    expect(sockets.length).toBe(before);
  });
});
