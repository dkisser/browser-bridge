// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import type { CommandResultMap, DomCommandType } from '@browser-bridge/shared';

type Reply<K extends DomCommandType> =
  | { status: 'ok'; data: CommandResultMap[K] }
  | { status: 'error'; error: string };

test('DOM commands bind the original document, element and observed semantics', async () => {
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
  let listen: <K extends DomCommandType>(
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
        body.childNodes.find((el) =>
          selector === '#b'
            ? el === b
            : selector === `[data-bb-ref="${el.getAttribute('data-bb-ref')}"]`,
        ),
    },
    location: { href: 'https://example.test/' },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  let documentId: string | undefined;
  function send<K extends DomCommandType>(
    command: K,
    selector?: string,
    overrides: Record<string, unknown> = {},
  ) {
    return new Promise<Reply<K>>((resolve) =>
      listen<K>(
        {
          type: 'command',
          payload: { command, params: { selector, documentId, ...overrides } },
        },
        {},
        resolve,
      ),
    );
  }
  async function snapshot(selector?: string) {
    const reply = await send('snapshot', selector);
    if (reply.status === 'error') throw new Error(reply.error);
    documentId ??= reply.data.documentId;
    expect(reply.data.documentId).toBe(documentId);
    if ('mode' in reply.data) throw new Error('Expected a tree');
    return reply.data.snapshot.match(/@e\d+/g) ?? [];
  }
  try {
    Object.assign(globalThis, globals);
    await import('../src/content');
    const check = body.checkVisibility;
    body.checkVisibility = () => {
      throw new Error('probe walked the DOM');
    };
    const probe = await send('snapshot', undefined, {
      _observe: true,
      _context: true,
    });
    body.checkVisibility = check;
    expect(probe.status).toBe('ok');
    if (probe.status === 'ok') {
      expect(probe.data).toMatchObject({
        mode: 'context',
        title: 'buttons',
        url: location.href,
      });
      expect(probe.data).not.toHaveProperty('snapshot');
    }
    expect(
      (await send('snapshot', undefined, { documentId: null })).status,
    ).toBe('ok');
    const [first, second] = await snapshot();
    expect(second).toBeDefined();
    expect(documentId).toBeTruthy();
    for (const command of [
      'click',
      'type',
      'select',
      'scroll',
      'hover',
      'gettext',
      'gethtml',
      'snapshot',
      'wait:element',
    ] as const) {
      const denied = await send(command, second, { documentId: null });
      if (denied.status !== 'error')
        throw new Error(`unbound ${command} succeeded`);
      expect(denied.error).toContain('documentId');
    }
    for (const id of [undefined, null, 'current', 'other-document']) {
      for (const selector of [second, '#b', 'B']) {
        expect((await send('click', selector, { documentId: id })).status).toBe(
          'error',
        );
      }
      expect((await send('snapshot', second, { documentId: id })).status).toBe(
        'error',
      );
    }
    expect(
      (await send('click', '#b', { expected: { name: 'Delete' } })).status,
    ).toBe('error');
    a.textContent = 'Unrelated change';
    const [scoped] = await snapshot(second);
    expect((await send('click', scoped)).status).toBe('ok');
    expect(clicks).toEqual(['B']);
    expect(scoped).toBe(second);
    expect((await send('click', first)).status).toBe('error');

    b.textContent = 'Delete';
    expect((await send('click', scoped)).status).toBe('error');
    const [changed] = await snapshot('#b');
    expect(changed).not.toBe(scoped);
    b.setAttribute('role', 'link');
    const [newRole] = await snapshot('#b');
    expect(newRole).not.toBe(changed);
    expect((await send('click', changed)).status).toBe('error');
    b.setAttribute('type', 'submit');
    expect((await send('click', newRole)).status).toBe('error');
    const [last] = await snapshot('#b');
    expect(last).toBeDefined();
    b.getRootNode = () => ({});
    body.childNodes = [element('BUTTON', 'replacement')];
    expect((await send('click', last)).status).toBe('error');
    const [replacement] = await snapshot();
    expect(replacement).toBeDefined();
    expect(replacement).not.toBe(first);
    expect((await send('click', scoped)).status).toBe('error');
    const link = {
      ...element('A', 'Details'),
      hasAttribute: (name: string) => name === 'href',
      href: 'https://example.test/1',
    };
    body.childNodes = [link];
    const [linkRef] = await snapshot();
    expect(linkRef).toBeDefined();
    link.href = 'https://example.test/2';
    expect((await send('click', linkRef)).status).toBe('error');
    expect(clicks).toEqual(['B']);
  } finally {
    for (const key of Object.keys(globals)) {
      if (saved[key]) Object.defineProperty(globalThis, key, saved[key]);
      else Reflect.deleteProperty(globalThis, key);
    }
  }
});
