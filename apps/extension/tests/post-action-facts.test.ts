// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import type { CommandResultMap, DomCommandType } from '@browser-bridge/shared';

type Reply<K extends DomCommandType> =
  | { status: 'ok'; data: CommandResultMap[K] }
  | { status: 'error'; error: string };

interface FakeElement {
  tagName: string;
  textContent: string;
  nodeType: number;
  id: string;
  attributes: { name: string; value: string }[];
  childNodes: FakeElement[];
  checkVisibility: () => boolean;
  getRootNode: () => object;
  getAttribute: (name: string) => string | null;
  setAttribute: (name: string, value: string) => void;
  hasAttribute: (name: string) => boolean;
  click: () => void;
  matches: (selector: string) => boolean;
  focus: () => void;
  dispatchEvent: (event: { type: string }) => boolean;
  querySelector: (selector: string) => FakeElement | null;
  value: string;
}

function fakeElement(tagName: string, textContent = ''): FakeElement {
  const attrs = new Map<string, string>();
  return {
    tagName,
    textContent,
    nodeType: 1,
    id: '',
    attributes: [],
    childNodes: [],
    checkVisibility: () => true,
    getRootNode: () => document,
    getAttribute: (name) => attrs.get(name) ?? null,
    setAttribute: (name, value) => {
      attrs.set(name, value);
    },
    hasAttribute: (name) => attrs.has(name),
    click: () => {},
    matches: () => false,
    focus: () => {},
    dispatchEvent: () => true,
    querySelector: () => null,
    value: '',
  };
}

// Installs the browser globals the content script reads, imports a private
// instance of it (the module registry is shared across test files, so a plain
// import would hand this test another file's listener), and exposes the
// content-script message seam.
async function openContentScript(
  tag: string,
  page: {
    body: FakeElement;
    querySelector: (selector: string) => FakeElement | null;
    location: { href: string };
  },
) {
  let listen:
    | ((
        request: unknown,
        sender: unknown,
        respond: (reply: Reply<DomCommandType>) => void,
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
    document: {
      body: page.body,
      title: 'page',
      querySelector: page.querySelector,
    },
    location: page.location,
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  Object.assign(globalThis, globals);
  const specifier = `../src/content?post-action-${tag}`;
  await import(/* @vite-ignore */ specifier);
  if (typeof listen !== 'function') {
    throw new Error('the content script registered no listener');
  }
  const onMessage = listen;

  function send<K extends DomCommandType>(
    command: K,
    selector?: string,
    overrides: Record<string, unknown> = {},
  ) {
    return new Promise<Reply<K>>((resolve) =>
      onMessage(
        {
          type: 'command',
          payload: { command, params: { selector, ...overrides } },
        },
        {},
        resolve as (reply: Reply<DomCommandType>) => void,
      ),
    );
  }

  return {
    send,
    async snapshot() {
      const reply = await send('snapshot');
      if (reply.status === 'error') throw new Error(reply.error);
      return { data: reply.data, documentId: reply.data.documentId };
    },
    restore() {
      for (const key of Object.keys(globals)) {
        if (saved[key]) Object.defineProperty(globalThis, key, saved[key]);
        else Reflect.deleteProperty(globalThis, key);
      }
    },
  };
}

function pageWith(button: FakeElement, location: { href: string }) {
  return pageHolding('#save', button, location);
}

function pageHolding(
  selector: string,
  element: FakeElement,
  location: { href: string },
) {
  const body = { ...fakeElement('BODY'), childNodes: [element] };
  return {
    body,
    location,
    querySelector: (s: string) => (s === selector ? element : null),
  };
}

test('click reports the URL unchanged and the target intact at response time', async () => {
  const button = fakeElement('BUTTON', 'Save');
  const page = pageWith(button, { href: 'https://example.test/start' });
  const script = await openContentScript('plain', page);
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', '#save', { documentId });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports a URL change the click handler made synchronously', async () => {
  const location = { href: 'https://example.test/start' };
  const button = fakeElement('BUTTON', 'Save');
  button.click = () => {
    location.href = 'https://example.test/next';
  };
  const script = await openContentScript('url', pageWith(button, location));
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', '#save', { documentId });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: true,
        target_intact: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports the target as not intact when its semantics changed', async () => {
  const button = fakeElement('BUTTON', 'Save');
  button.click = () => {
    button.textContent = 'Saved';
  };
  const script = await openContentScript(
    'semantics',
    pageWith(button, { href: 'https://example.test/start' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', '#save', { documentId });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports the value read back and the target intact at response time', async () => {
  const input = fakeElement('INPUT');
  const script = await openContentScript(
    'type',
    pageHolding('#name', input, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', '#name', {
      documentId,
      text: 'Ada',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'Ada',
        url_changed: false,
        target_intact: true,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports value_read_back false when the control did not keep the value', async () => {
  const input = fakeElement('INPUT');
  let stored = '';
  Object.defineProperty(input, 'value', {
    get: () => stored,
    set: (next: string) => {
      stored = next.slice(0, 3);
    },
  });
  const script = await openContentScript(
    'type-truncated',
    pageHolding('#name', input, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', '#name', {
      documentId,
      text: 'AdaLovelace',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'AdaLovelace',
        url_changed: false,
        target_intact: true,
        value_read_back: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('type reports the URL and target changes the page made in response', async () => {
  const location = { href: 'https://example.test/form' };
  const input = fakeElement('INPUT');
  input.dispatchEvent = (event) => {
    if (event.type === 'change') {
      location.href = 'https://example.test/done';
      input.setAttribute('placeholder', 'Saved');
    }
    return true;
  };
  const script = await openContentScript(
    'type-response',
    pageHolding('#name', input, location),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('type', '#name', {
      documentId,
      text: 'Ada',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        typed: 'Ada',
        url_changed: true,
        target_intact: false,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports the selected value read back and the target intact', async () => {
  const select = fakeElement('SELECT');
  const labels: Record<string, string> = { a: 'Alpha', b: 'Beta' };
  let chosen = 'a';
  Object.defineProperty(select, 'value', {
    get: () => chosen,
    set: (next: string) => {
      chosen = next in labels ? next : '';
    },
  });
  select.querySelector = (selector) =>
    selector === 'option:checked'
      ? fakeElement('OPTION', labels[chosen] ?? '')
      : null;
  const script = await openContentScript(
    'select',
    pageHolding('#status', select, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', '#status', {
      documentId,
      value: 'b',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'b',
        url_changed: false,
        target_intact: true,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports value_read_back false when the control rejected the value', async () => {
  const select = fakeElement('SELECT');
  const labels: Record<string, string> = { a: 'Alpha', b: 'Beta' };
  let chosen = 'a';
  Object.defineProperty(select, 'value', {
    get: () => chosen,
    set: (next: string) => {
      chosen = next in labels ? next : '';
    },
  });
  select.querySelector = (selector) =>
    selector === 'option:checked'
      ? fakeElement('OPTION', labels[chosen] ?? '')
      : null;
  const script = await openContentScript(
    'select-rejected',
    pageHolding('#status', select, { href: 'https://example.test/form' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', '#status', {
      documentId,
      value: 'missing',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'missing',
        url_changed: false,
        target_intact: true,
        value_read_back: false,
      },
    });
  } finally {
    script.restore();
  }
});

test('select reports the URL and target changes the page made in response', async () => {
  const location = { href: 'https://example.test/form' };
  const select = fakeElement('SELECT');
  select.dispatchEvent = (event) => {
    if (event.type === 'change') {
      location.href = 'https://example.test/done';
      select.getRootNode = () => select;
    }
    return true;
  };
  const script = await openContentScript(
    'select-response',
    pageHolding('#status', select, location),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('select', '#status', {
      documentId,
      value: 'b',
    });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        selected: 'b',
        url_changed: true,
        target_intact: false,
        value_read_back: true,
      },
    });
  } finally {
    script.restore();
  }
});

test('click reports the target as not intact when it left the document', async () => {
  const button = fakeElement('BUTTON', 'Save');
  button.click = () => {
    button.getRootNode = () => button;
  };
  const script = await openContentScript(
    'detached',
    pageWith(button, { href: 'https://example.test/start' }),
  );
  try {
    const { documentId } = await script.snapshot();
    const reply = await script.send('click', '#save', { documentId });

    expect(reply).toEqual({
      status: 'ok',
      data: {
        clicked: '#save',
        url_changed: false,
        target_intact: false,
      },
    });
  } finally {
    script.restore();
  }
});
