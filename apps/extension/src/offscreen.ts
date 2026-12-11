// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Offscreen document: maintains persistent WebSocket connection to Local Proxy.
// The Service Worker can't hold persistent connections (it sleeps after ~30s idle),
// so we move the WebSocket here. Commands from the proxy are relayed to the SW
// via chrome.runtime.sendMessage, and responses are sent back through this doc.
// Only chrome.runtime is available in this context — chrome.storage is not, so
// the SW pushes the pairing token here via the connect_ws message.

import { LOCAL_HOST, LOCAL_WS_PORT } from '@browser-bridge/shared';

// The same LOCAL_HOST the settings tab displays and ui/bridge-api.ts fetches.
// This is the one that most needs it: it is the extension's persistent
// connection to the proxy, so a host that resolves to ::1 on a machine whose
// /etc/hosts lists it first means the agent never pairs at all. A display
// string being wrong is a cosmetic problem; this one is the product not
// working.
// Exported so a test can pin it. This is the extension's only outbound
// address, it has no test otherwise, and the one-line test is the cheapest
// possible guard against the loopback literal coming back.
export const LOCAL_WS_URL = `ws://${LOCAL_HOST}:${LOCAL_WS_PORT}`;

let ws: WebSocket | null = null;
let currentToken: string | null = null;
let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

// socketAlive reports whether a socket can still carry a message.
//
// CONNECTING counts as alive: the control plane cannot have sent a command
// on a socket that is not established yet, so there is nothing to lose by
// keeping it, and replacing it would only add another handshake.
function socketAlive(socket: WebSocket | null): boolean {
  if (!socket) return false;
  return (
    socket.readyState === WebSocket.OPEN ||
    socket.readyState === WebSocket.CONNECTING
  );
}

function connect(): void {
  if (ws && ws.readyState === WebSocket.OPEN) return;
  if (!currentToken) {
    notifyStatus(false);
    return;
  }
  openSocket(currentToken);
}

function openSocket(token: string): void {
  // The token travels in the Sec-WebSocket-Protocol header, not the URL:
  // URLs end up in logs and caches, a bearer token must not.
  const socket = new WebSocket(LOCAL_WS_URL, [token]);
  ws = socket;

  socket.addEventListener('open', () => {
    console.log('[offscreen] Connected to Local Proxy');
    if (reconnectTimer) {
      clearTimeout(reconnectTimer);
      reconnectTimer = null;
    }
    notifyStatus(true);
  });

  socket.addEventListener('message', (event) => {
    try {
      const envelope = JSON.parse(event.data as string);
      if (envelope.type === 'command') {
        // Forward command to Service Worker for execution
        chrome.runtime.sendMessage(
          { type: 'ws_command', envelope },
          (response) => {
            if (chrome.runtime.lastError) {
              sendResponse(envelope.id, envelope.browserId, {
                status: 'error',
                error: 'sw_error',
                message: chrome.runtime.lastError.message,
              });
              return;
            }
            if (response) {
              sendResponse(envelope.id, envelope.browserId, response);
            }
          },
        );
      }
    } catch (err) {
      console.error('[offscreen] Error processing message:', err);
    }
  });

  socket.addEventListener('close', () => {
    console.log('[offscreen] Disconnected from Local Proxy');
    if (ws !== socket) return; // replaced by a newer socket (e.g. re-pair)
    ws = null;
    notifyStatus(false);
    scheduleReconnect();
  });

  socket.addEventListener('error', () => {
    console.error('[offscreen] WebSocket error');
    if (ws !== socket) return;
    ws = null;
    notifyStatus(false);
    scheduleReconnect();
  });
}

function scheduleReconnect(): void {
  if (reconnectTimer) return;
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null;
    connect();
  }, 3000);
}

function sendResponse(id: string, browserId: string, payload: unknown): void {
  if (!ws || ws.readyState !== WebSocket.OPEN) return;
  ws.send(
    JSON.stringify({
      id,
      type: 'response',
      browserId,
      payload,
      timestamp: Date.now(),
    }),
  );
}

function notifyStatus(connected: boolean): void {
  try {
    chrome.runtime
      .sendMessage({ type: 'ws_status', connected })
      .catch(() => {});
  } catch {
    // SW might be asleep, that's fine
  }
}

// Handle messages from the Service Worker. Re-pairing rotates the token:
// the SW watches storage (unavailable in this context) and pushes the new
// token via connect_ws; connect() caches it for reconnects.
chrome.runtime.onMessage.addListener((request, _sender, sendResponse) => {
  if (request.type === 'connect_ws') {
    const token =
      typeof request.token === 'string' && request.token !== ''
        ? request.token
        : null;
    // A socket is only torn down when the token actually rotated, which is
    // the re-pairing case: the old socket was authenticated with the old
    // token and cannot be reused.
    //
    // It used to be torn down on every call, and the service worker calls
    // this on every wake — so waking the worker closed the socket the
    // command had just arrived on. That command's response goes out through
    // sendResponse, which drops the answer when there is no open socket, so
    // the first command after the worker slept always timed out, with
    // nothing in the log to say why. The wake is supposed to *restore* the
    // connection, not replace it.
    const rotated = token !== currentToken;
    currentToken = token;
    if (rotated || !socketAlive(ws)) {
      if (ws) {
        const stale = ws;
        ws = null;
        stale.close();
      }
      connect();
    }
    sendResponse({ ok: currentToken !== null });
    return true;
  }

  if (request.type === 'ws_ping') {
    sendResponse({
      type: 'ws_pong',
      connected: ws?.readyState === WebSocket.OPEN,
    });
    return true;
  }

  if (request.type === 'ws_send') {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(request.envelope));
      sendResponse({ ok: true });
    } else {
      sendResponse({ ok: false, error: 'not_connected' });
    }
    return true;
  }

  return false;
});
