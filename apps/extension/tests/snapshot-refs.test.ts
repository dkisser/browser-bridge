// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import type { CommandResultMap } from '@browser-bridge/shared';

type Reply<K extends 'snapshot' | 'click'> =
  | { status: 'ok'; data: CommandResultMap[K] }
  | { status: 'error'; error: string };

test('a scoped snapshot targets the same button and never retargets stale refs', async () => {
  const clicks: string[] = [];
  function element(tagName: string, textContent = '') {
    const attrs = new Map<string, string>();
    return {
      tagName,
      textContent,
      nodeType: 1,
      id: '',
      attributes: [],
      childNodes: [],
      checkVisibility: () => true,
      getRootNode: (): object => document,
      getAttribute: (name: string) => attrs.get(name) ?? null,
      setAttribute: (name: string, value: string) => attrs.set(name, value),
      click: () => clicks.push(textContent),
    };
  }
  const a = element('BUTTON', 'A');
  const b = element('BUTTON', 'B');
  const body = { ...element('BODY'), childNodes: [a, b] };
  let listen: <K extends 'snapshot' | 'click'>(
    request: unknown,
    sender: unknown,
    respond: (reply: Reply<K>) => void,
  ) => void;
  const globals = {
    chrome: {
      runtime: {
        onMessage: {
          addListener(fn: typeof listen) {
            listen = fn;
          },
        },
      },
    },
    document: {
      body,
      title: 'buttons',
      querySelector: (selector: string) =>
        body.childNodes.find(
          (el) =>
            selector === `[data-bb-ref="${el.getAttribute('data-bb-ref')}"]`,
        ),
    },
    location: { href: 'https://example.test/' },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  function send<K extends 'snapshot' | 'click'>(command: K, selector?: string) {
    return new Promise<Reply<K>>((resolve) =>
      listen<K>(
        { type: 'command', payload: { command, params: { selector } } },
        {},
        resolve,
      ),
    );
  }
  async function snapshot(selector?: string) {
    const reply = await send('snapshot', selector);
    if (reply.status === 'error') throw new Error(reply.error);
    return reply.data.snapshot.match(/@e\d+/g) ?? [];
  }
  try {
    Object.assign(globalThis, globals);
    await import('../src/content');
    const [first, second] = await snapshot();
    expect(second).toBeDefined();
    const [scoped] = await snapshot(second);
    expect((await send('click', scoped)).status).toBe('ok');
    expect(clicks).toEqual(['B']);
    expect(scoped).toBe(second);
    expect((await send('click', first)).status).toBe('error');

    b.getRootNode = () => ({});
    body.childNodes = [element('BUTTON', 'replacement')];
    expect((await send('click', scoped)).status).toBe('error');
    const [replacement] = await snapshot();
    expect(replacement).toBeDefined();
    expect(replacement).not.toBe(first);
    expect((await send('click', scoped)).status).toBe('error');
    expect(clicks).toEqual(['B']);
  } finally {
    for (const key of Object.keys(globals)) {
      if (saved[key]) Object.defineProperty(globalThis, key, saved[key]);
      else Reflect.deleteProperty(globalThis, key);
    }
  }
});
