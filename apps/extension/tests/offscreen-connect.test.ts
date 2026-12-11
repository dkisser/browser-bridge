import { describe, expect, it } from 'bun:test';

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

type Listener = (
  request: unknown,
  sender: unknown,
  sendResponse: (response: unknown) => void,
) => boolean | undefined;

class FakeSocket {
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

const sockets: FakeSocket[] = [];
let listener: Listener | undefined;

const globals = globalThis as Record<string, unknown>;

class FakeWebSocket extends FakeSocket {
  constructor(url: string, protocols?: string | string[]) {
    super(url, protocols);
    sockets.push(this);
  }
}

globals.WebSocket = FakeWebSocket;
globals.chrome = {
  runtime: {
    onMessage: {
      addListener: (l: Listener) => {
        listener = l;
      },
    },
    sendMessage: () => Promise.resolve(),
  },
};

await import('../src/offscreen');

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
