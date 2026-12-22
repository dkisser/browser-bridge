// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import type { DomCommandType } from '@browser-bridge/shared';

type Reply =
  | { status: 'ok'; data: unknown }
  | { status: 'error'; error: string };

// FakeElement is enough of an element for the content script to read one: it
// carries the text and the markup the two read commands return, and nothing
// else.
class FakeElement {
  tagName = 'TR';
  innerText = '';
  innerHTML = '';
  textContent = '';
  nodeType = 1;
  attributes: unknown[] = [];
  id = '';
  childNodes: unknown[] = [];
  getAttribute(): null {
    return null;
  }
  setAttribute(): void {}
  getRootNode(): object {
    return globalThis.document;
  }
  checkVisibility(): boolean {
    return true;
  }
}

test('a recalled strategy runs only on the page view it was learned under', async () => {
  const first = new FakeElement();
  first.innerText = 'first conversation';
  const second = new FakeElement();
  second.innerText = 'second conversation';
  const table = new FakeElement();
  table.tagName = 'TABLE';
  table.childNodes = [first, second];
  const body = new FakeElement();
  body.tagName = 'BODY';
  body.childNodes = [table];

  // pageLandmarks() asks five questions about the page and turns the answers
  // into a presence mask. Only the table is here, so the mask is 10000 — and
  // that mask is exactly what a strategy carries as one of its conditions.
  const mask = '10000';

  const querySelector = (selector: string): FakeElement | null => {
    if (selector === 'table,[role="grid"]') return table;
    if (selector === 'tr.zA') return first;
    if (selector === 'tr.missing') return null;
    return null;
  };

  let listen:
    | ((
        request: unknown,
        sender: unknown,
        respond: (reply: Reply) => void,
      ) => void)
    | undefined;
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
    document: { body, title: 'inbox', querySelector },
    location: {
      href: 'https://example.test/inbox',
      hostname: 'example.test',
      pathname: '/inbox',
    },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    HTMLElement: FakeElement,
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  function send<K extends DomCommandType>(
    command: K,
    selector: string,
    overrides: Record<string, unknown> = {},
  ) {
    return new Promise<Reply>((resolve) => {
      if (!listen) {
        throw new Error('the content script registered no listener');
      }
      listen(
        {
          type: 'command',
          payload: { command, params: { selector, ...overrides } },
        },
        {},
        resolve,
      );
    });
  }
  // The conditions a pull-issued recall travels with: the page view (host and
  // path) and the landmark mask the strategy was learned under.
  const scope = {
    _recall: true,
    _scope_host: 'example.test',
    _scope_path: '/inbox',
    _landmarks: mask,
    _observe: true,
  };
  try {
    Object.assign(globalThis, globals);
    // The content script registers its listener when it is first imported, and
    // the module registry is shared across the test files in a run — so a
    // plain import would hand this test the listener the other file's mock
    // captured. The query makes this a second instance of the module, bound to
    // this file's chrome mock.
    const specifier = '../src/content?recall-applicability';
    await import(/* @vite-ignore */ specifier);
    expect(typeof listen).toBe('function');

    // The page matches: the read runs, and it reads the scoped target.
    const ok = await send('gettext', 'tr.zA', scope);
    expect(ok.status).toBe('ok');

    // A different path is a different page view, and the strategy does not
    // apply to it.
    const wrongPath = await send('gettext', 'tr.zA', {
      ...scope,
      _scope_path: '/other',
    });
    expect(wrongPath.status).toBe('error');
    if (wrongPath.status === 'error') {
      expect(wrongPath.error).toContain('does not apply');
    }

    // A different host is a different site.
    const wrongHost = await send('gettext', 'tr.zA', {
      ...scope,
      _scope_host: 'other.test',
    });
    expect(wrongHost.status).toBe('error');

    // A different landmark mask is a different view of the same page.
    const wrongLandmarks = await send('gettext', 'tr.zA', {
      ...scope,
      _landmarks: '00000',
    });
    expect(wrongLandmarks.status).toBe('error');

    // The strategy's own selector has to match too, and a miss says so
    // rather than handing the caller a null.
    const missing = await send('gettext', 'tr.missing', scope);
    expect(missing.status).toBe('error');
    if (missing.status === 'error') {
      expect(missing.error).toContain('Element not found');
    }

    // A recall never reads the whole page: a command that is not one of the
    // three scoped reads is refused outright.
    const notARead = await send('click', 'tr.zA', scope);
    expect(notARead.status).toBe('error');
  } finally {
    for (const key of Object.keys(globals)) {
      if (saved[key]) Object.defineProperty(globalThis, key, saved[key]);
      else Reflect.deleteProperty(globalThis, key);
    }
  }
});
