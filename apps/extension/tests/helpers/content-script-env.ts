// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// The one place that loads content.ts with fake browser globals.
//
// The module registers its chrome.runtime.onMessage listener at import time.
// Bun evaluates a module once per test run, so every test gets a private
// instance through a unique query-string tag, with the listener bound to the
// globals installed for that test.

import type { CommandResultMap, DomCommandType } from '@browser-bridge/shared';

export type Reply<K extends DomCommandType> =
  | { status: 'ok'; data: CommandResultMap[K] }
  | { status: 'error'; error: string };

export interface FakeText {
  nodeType: number;
  textContent: string;
}

export interface FakeElement {
  tagName: string;
  textContent: string;
  nodeType: number;
  id: string;
  attributes: { name: string; value: string }[];
  childNodes: (FakeElement | FakeText)[];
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

export function fakeElement(
  tagName: string,
  options: {
    textContent?: string;
    children?: (FakeElement | FakeText)[];
    id?: string;
    data?: Record<string, string>;
    ariaLabel?: string;
  } = {},
): FakeElement {
  const attrs = new Map<string, string>();
  if (options.ariaLabel !== undefined) {
    attrs.set('aria-label', options.ariaLabel);
  }
  const attributes: { name: string; value: string }[] = [];
  for (const [name, value] of Object.entries(options.data ?? {})) {
    attrs.set(name, value);
    attributes.push({ name, value });
  }
  return {
    tagName,
    textContent: options.textContent ?? '',
    nodeType: 1,
    id: options.id ?? '',
    attributes,
    childNodes: options.children ?? [],
    checkVisibility: () => true,
    getRootNode: () => globalThis.document,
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

export function textNode(content: string): FakeText {
  return { nodeType: 3, textContent: content };
}

export interface ContentScriptPage {
  body: FakeElement;
  title?: string;
  querySelector?: (selector: string) => FakeElement | null;
  location?: { href: string };
}

export async function openContentScript(tag: string, page: ContentScriptPage) {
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
      title: page.title ?? 'page',
      querySelector: page.querySelector ?? (() => null),
    },
    location: page.location ?? { href: 'https://example.test/' },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    HTMLElement: class {},
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  Object.assign(globalThis, globals);
  const specifier = `../../src/content?${tag}`;
  await import(/* @vite-ignore */ specifier);
  if (typeof listen !== 'function') {
    throw new Error('the content script registered no listener');
  }
  const onMessage = listen;

  function send<K extends DomCommandType>(
    command: K,
    params: Record<string, unknown> = {},
  ) {
    return new Promise<Reply<K>>((resolve) =>
      onMessage(
        { type: 'command', payload: { command, params } },
        {},
        resolve as (reply: Reply<DomCommandType>) => void,
      ),
    );
  }

  async function snapshot(params: Record<string, unknown> = {}) {
    const reply = await send('snapshot', params);
    if (reply.status === 'error') throw new Error(reply.error);
    return reply.data;
  }

  return {
    send,
    snapshot,
    restore() {
      for (const key of Object.keys(globals)) {
        if (saved[key]) Object.defineProperty(globalThis, key, saved[key]);
        else Reflect.deleteProperty(globalThis, key);
      }
    },
  };
}
