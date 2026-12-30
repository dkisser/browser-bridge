// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { expect, test } from 'bun:test';
import {
  type FakeElement,
  fakeElement,
  openContentScript,
  textNode,
} from './helpers/content-script-env';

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

function openTableScript(tag: string, body: FakeElement) {
  return openContentScript(tag, { body, title: 'tables' });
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
  const script = await openTableScript('shape', body);
  try {
    const { snapshot } = await script.snapshot();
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
  const script = await openTableScript('no-th', body);
  try {
    const { snapshot } = await script.snapshot();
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
  const script = await openTableScript('multi', body);
  try {
    const { snapshot } = await script.snapshot();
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
  const script = await openTableScript('truncated', body);
  try {
    const { snapshot } = await script.snapshot();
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
  const script = await openTableScript('refs', body);
  try {
    const { snapshot } = await script.snapshot();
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
