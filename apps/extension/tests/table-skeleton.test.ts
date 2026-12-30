// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import type { CommandResultMap, DomCommandType } from '@browser-bridge/shared';

type Reply<K extends DomCommandType> =
  | { status: 'ok'; data: CommandResultMap[K] }
  | { status: 'error'; error: string };

interface FakeText {
  nodeType: number;
  textContent: string;
}

interface FakeElement {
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
}

function fakeElement(
  tagName: string,
  options: {
    children?: (FakeElement | FakeText)[];
    id?: string;
    data?: Record<string, string>;
    ariaLabel?: string;
  } = {},
): FakeElement {
  const attrs = new Map<string, string>();
  if (options.ariaLabel !== undefined)
    attrs.set('aria-label', options.ariaLabel);
  const attributes: { name: string; value: string }[] = [];
  for (const [name, value] of Object.entries(options.data ?? {})) {
    attrs.set(name, value);
    attributes.push({ name, value });
  }
  return {
    tagName,
    textContent: '',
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
  };
}

function textNode(content: string): FakeText {
  return { nodeType: 3, textContent: content };
}

// Rows and cells carry an id and data-* attributes on purpose: neither may
// earn a Ref, so sample cell text cannot enter the page digest (ADR-0066).
function tableRow(
  cells: string[],
  rowIndex: number,
  header = false,
): FakeElement {
  return fakeElement('TR', {
    id: `row-${rowIndex}`,
    data: { 'data-row': String(rowIndex) },
    children: cells.map((content, cellIndex) =>
      fakeElement(header ? 'TH' : 'TD', {
        id: `cell-${rowIndex}-${cellIndex}`,
        data: { 'data-cell': String(cellIndex) },
        children: [textNode(content)],
      }),
    ),
  });
}

function table(
  rows: string[][],
  tableIndex = 0,
  hasHeader = true,
): FakeElement {
  return fakeElement('TABLE', {
    data: { 'data-table': String(tableIndex) },
    children: rows.map((cells, rowIndex) =>
      tableRow(cells, rowIndex, hasHeader && rowIndex === 0),
    ),
  });
}

// Installs the browser globals the content script reads and imports a private
// instance of it (the module registry is shared across test files, so a plain
// import would hand this test another file's listener).
async function openContentScript(tag: string, body: FakeElement) {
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
      body,
      title: 'tables',
      querySelector: () => null,
    },
    location: { href: 'https://example.test/' },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  };
  const saved = Object.getOwnPropertyDescriptors(globalThis);
  Object.assign(globalThis, globals);
  const specifier = `../src/content?table-skeleton-${tag}`;
  await import(/* @vite-ignore */ specifier);
  if (typeof listen !== 'function') {
    throw new Error('the content script registered no listener');
  }
  const onMessage = listen;
  function send<K extends DomCommandType>(
    command: K,
    overrides: Record<string, unknown> = {},
  ) {
    return new Promise<Reply<K>>((resolve) =>
      onMessage(
        { type: 'command', payload: { command, params: { ...overrides } } },
        {},
        resolve as (reply: Reply<DomCommandType>) => void,
      ),
    );
  }
  async function snapshot(filter?: string) {
    const reply = await send('snapshot', filter ? { filter } : {});
    if (reply.status === 'error') throw new Error(reply.error);
    return reply.data.snapshot;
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

test('renders header names, one or two sample rows and a note with the rendered row count', async () => {
  const body = fakeElement('BODY', {
    children: [
      table([
        ['Order', 'Status'],
        ['#1001', 'Paid'],
        ['#1002', 'Open'],
        ['#1003', 'Shipped'],
      ]),
    ],
  });
  const script = await openContentScript('shape', body);
  try {
    const snapshot = await script.snapshot();
    const lines = snapshot.split('\n');
    expect(lines[0]).toBe('Page: tables | https://example.test/');
    expect(lines[1]).toMatch(/^table @e\d+$/);
    expect(lines.slice(2)).toEqual([
      '  Header: Order | Status',
      '  Row: #1001 | Paid',
      '  Row: #1002 | Open',
      '  Note: sample only - showing 2 of 3 rendered rows; use get_text for all data',
    ]);
    const note = lines.find((line) => line.includes('Note:')) ?? '';
    expect(note.trimStart()[0]).toBe('N');
    expect(snapshot).not.toContain('#1003');
  } finally {
    script.restore();
  }
});

test('renders no header line and counts every row as data when the table has no th', async () => {
  const body = fakeElement('BODY', {
    children: [
      table(
        [
          ['#1001', 'Paid'],
          ['#1002', 'Open'],
          ['#1003', 'Shipped'],
        ],
        0,
        false,
      ),
    ],
  });
  const script = await openContentScript('no-th', body);
  try {
    const snapshot = await script.snapshot();
    expect(snapshot.split('\n')).toEqual([
      'Page: tables | https://example.test/',
      'table @e1',
      '  Row: #1001 | Paid',
      '  Row: #1002 | Open',
      '  Note: sample only - showing 2 of 3 rendered rows; use get_text for all data',
    ]);
  } finally {
    script.restore();
  }
});

test('gives each table its own note indented under its own table', async () => {
  const panel = fakeElement('DIV', {
    ariaLabel: 'Panel',
    children: [
      table([['Order'], ['#1'], ['#2'], ['#3']], 0),
      table([['Name'], ['Widget']], 1),
    ],
  });
  const body = fakeElement('BODY', { children: [panel] });
  const script = await openContentScript('multi', body);
  try {
    const snapshot = await script.snapshot();
    expect(snapshot.split('\n')).toEqual([
      'Page: tables | https://example.test/',
      'generic [Panel]',
      '  table @e1',
      '    Header: Order',
      '    Row: #1',
      '    Row: #2',
      '    Note: sample only - showing 2 of 3 rendered rows; use get_text for all data',
      '  table @e2',
      '    Header: Name',
      '    Row: Widget',
      '    Note: sample only - showing 1 of 1 rendered rows; use get_text for all data',
    ]);
  } finally {
    script.restore();
  }
});

test('omits the row count from the note when the page walk was truncated', async () => {
  const filler = fakeElement('DIV');
  const fillerChildren = Array.from({ length: 21000 }, () => filler);
  const body = fakeElement('BODY', {
    children: [
      table([
        ['Order', 'Status'],
        ['#1001', 'Paid'],
      ]),
      fakeElement('DIV', { children: fillerChildren }),
    ],
  });
  const script = await openContentScript('truncated', body);
  try {
    const snapshot = await script.snapshot();
    const note =
      snapshot.split('\n').find((line) => line.includes('Note:')) ?? '';
    expect(note).toBe(
      '  Note: sample only - page walk truncated; use get_text for all data',
    );
    expect(note).not.toMatch(/\d/);
  } finally {
    script.restore();
  }
});

test('keeps row, cell and sample text lines free of refs even with id or data-* attributes', async () => {
  const body = fakeElement('BODY', {
    children: [
      table([
        ['Order', 'Status'],
        ['#1001', 'Paid'],
      ]),
    ],
  });
  const script = await openContentScript('refs', body);
  try {
    const snapshot = await script.snapshot();
    const lines = snapshot.split('\n');
    const tableLines = lines.filter((line) => /^\s*table\b/.test(line));
    expect(tableLines).toHaveLength(1);
    expect(tableLines[0]).toMatch(/@e\d+$/);
    for (const line of lines) {
      if (tableLines.includes(line) || line.startsWith('Page:')) continue;
      expect(line).not.toContain('@');
    }
    expect(snapshot).not.toMatch(/^\s*(row|cell)(\s|@|$)/m);
    expect(snapshot).toContain('  Row: #1001 | Paid');
  } finally {
    script.restore();
  }
});
