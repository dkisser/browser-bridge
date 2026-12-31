import { describe, expect, it } from 'bun:test';
import { readFileSync } from 'node:fs';
import {
  DEFAULT_INTERACTIVE_MAX_CHARS,
  DEFAULT_SNAPSHOT_MAX_CHARS,
  renderSnapshotTree,
  type SnapshotNode,
} from '../src/snapshot';

const META = { title: 'Example', url: 'https://example.com' };

function node(
  partial: Partial<SnapshotNode> & { role: SnapshotNode['role'] },
): SnapshotNode {
  return { children: [], ...partial };
}

function text(content: string): SnapshotNode {
  return node({ role: 'text', text: content });
}

describe('renderSnapshotTree', () => {
  it('starts with the metadata line', () => {
    const result = renderSnapshotTree(node({ role: 'generic' }), 3000, META);
    expect(result.snapshot).toBe('Page: Example | https://example.com');
  });

  it('formats heading with level and name', () => {
    const tree = node({
      role: 'generic',
      children: [node({ role: 'heading', level: 1, name: 'Welcome' })],
    });
    const result = renderSnapshotTree(tree, 3000, META);
    expect(result.snapshot).toContain('heading(1) [Welcome]');
  });

  it('formats link href as attr and img line with alt name and ref', () => {
    const tree = node({
      role: 'generic',
      children: [
        node({
          role: 'link',
          name: 'Docs',
          attrs: { href: '/docs' },
          ref: 'e1',
        }),
        node({ role: 'img', name: 'Logo', ref: 'e2' }),
      ],
    });
    const result = renderSnapshotTree(tree, 3000, META, 'full');
    const [meta, link, img] = result.snapshot.split('\n');
    expect(meta).toBe('Page: Example | https://example.com');
    expect(link).toBe('link [Docs] href="/docs" @e1');
    expect(img).toBe('img [Logo] @e2');
  });

  it('indents two spaces per level', () => {
    const tree = node({
      role: 'generic',
      children: [
        node({
          role: 'list',
          children: [node({ role: 'listitem', children: [text('Item one')] })],
        }),
      ],
    });
    const result = renderSnapshotTree(tree, 3000, META, 'full');
    expect(result.snapshot).toBe(
      [
        'Page: Example | https://example.com',
        'list',
        '  listitem',
        '    text [Item one]',
      ].join('\n'),
    );
  });

  it('truncates attr values at 60 chars with an ellipsis', () => {
    const long = 'v'.repeat(70);
    const tree = node({
      role: 'generic',
      children: [node({ role: 'link', name: 'x', attrs: { href: long } })],
    });
    const result = renderSnapshotTree(tree, 3000, META);
    expect(result.snapshot).toContain(`href="${'v'.repeat(60)}…"`);
  });

  it('normalizes whitespace in names', () => {
    const tree = node({
      role: 'generic',
      children: [node({ role: 'button', name: '  Buy\n now  ' })],
    });
    const result = renderSnapshotTree(tree, 3000, META);
    expect(result.snapshot).toContain('button [Buy now]');
  });

  it('never emits empty non-interactive containers', () => {
    const tree = node({
      role: 'generic',
      children: [node({ role: 'generic' })],
    });
    const result = renderSnapshotTree(tree, 3000, META);
    expect(result.snapshot).toBe('Page: Example | https://example.com');
    expect(result.nodes_total).toBe(2);
    expect(result.nodes_emitted).toBe(0);
  });

  it('counts all tree nodes in nodes_total and lines in nodes_emitted', () => {
    const tree = node({
      role: 'generic',
      children: [
        node({ role: 'button', name: 'OK' }),
        node({ role: 'generic' }), // visited but never emitted
        node({ role: 'text', text: 'hi' }),
      ],
    });
    const result = renderSnapshotTree(tree, 3000, META, 'full');
    expect(result.nodes_total).toBe(4);
    expect(result.nodes_emitted).toBe(2);
    expect(result.truncated).toBe(false);
    expect(result.tier).toBe(0);
  });

  it('falls back to tier 1 and truncates text runs to 40 chars', () => {
    const longText = 'word '.repeat(20).trim(); // 99 chars
    const tree = node({
      role: 'generic',
      children: [text(longText)],
    });
    const result = renderSnapshotTree(tree, 50, META, 'full');
    expect(result.truncated).toBe(true);
    expect(result.tier).toBe(1);
    expect(result.snapshot).toContain(`text [${longText.slice(0, 40)}…]`);
    expect(result.nodes_emitted).toBe(1);
  });

  it('falls back to tier 2, marking suppressed text with a placeholder', () => {
    const longText = 'word '.repeat(20).trim();
    const tree = node({
      role: 'generic',
      children: [node({ role: 'button', name: 'Submit' }), text(longText)],
    });
    const result = renderSnapshotTree(tree, 40, META, 'full');
    expect(result.truncated).toBe(true);
    expect(result.tier).toBe(2);
    expect(result.snapshot).toContain('button [Submit]');
    expect(result.snapshot).toContain('text [text suppressed]');
    expect(result.snapshot).not.toContain('word ');
    expect(result.nodes_emitted).toBe(2);
  });

  it('hard-truncates with the marker when tier 2 still exceeds the budget', () => {
    const tree = node({
      role: 'generic',
      children: [
        node({ role: 'button', name: 'First button here' }),
        node({ role: 'button', name: 'Second button here' }),
        node({ role: 'button', name: 'Third button here' }),
      ],
    });
    const maxChars = 20;
    const result = renderSnapshotTree(tree, maxChars, META);
    expect(result.truncated).toBe(true);
    expect(result.snapshot.endsWith('\n... [truncated]')).toBe(true);
    const body = result.snapshot.slice(result.snapshot.indexOf('\n') + 1);
    expect(body.length).toBe(maxChars + '\n... [truncated]'.length);
  });

  it('keeps the metadata line outside the budget', () => {
    const tree = node({
      role: 'generic',
      children: [node({ role: 'button', name: 'A very long button name' })],
    });
    const result = renderSnapshotTree(tree, 5, META);
    expect(
      result.snapshot.startsWith('Page: Example | https://example.com\n'),
    ).toBe(true);
  });

  it('handles an empty page (bare generic root)', () => {
    const result = renderSnapshotTree(node({ role: 'generic' }), 3000, META);
    expect(result.snapshot).toBe('Page: Example | https://example.com');
    expect(result.nodes_total).toBe(1);
    expect(result.nodes_emitted).toBe(0);
    expect(result.truncated).toBe(false);
  });

  it('defaults the budget by filter: 3000 for full, 8000 for interactive', () => {
    expect(DEFAULT_SNAPSHOT_MAX_CHARS).toBe(3000);
    expect(DEFAULT_INTERACTIVE_MAX_CHARS).toBe(8000);
    const bigName = node({
      role: 'generic',
      children: [node({ role: 'button', name: 'x'.repeat(5000) })],
    });
    expect(renderSnapshotTree(bigName, undefined, META, 'full').truncated).toBe(
      true,
    );
    expect(renderSnapshotTree(bigName, undefined, META).truncated).toBe(false);
  });

  describe('interactive filter (the default)', () => {
    it('surfaces the table line and nests interactive children under it', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'table',
            ref: 'e0',
            children: [
              node({
                role: 'row',
                children: [
                  node({
                    role: 'cell',
                    children: [
                      node({
                        role: 'link',
                        name: 'Open',
                        attrs: { href: '/x' },
                        ref: 'e1',
                      }),
                    ],
                  }),
                ],
              }),
            ],
          }),
          text('body copy here'),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META);
      expect(result.snapshot).toBe(
        [
          'Page: Example | https://example.com',
          'table @e0',
          '  Note: sample only - showing 0 of 1 rendered rows; use get_text for all data',
          '  link [Open] href="/x" @e1',
        ].join('\n'),
      );
      expect(result.nodes_total).toBe(6);
      expect(result.nodes_emitted).toBe(3);
    });

    it('counts the skeleton lines toward the interactive budget', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'table',
            ref: 'e0',
            children: [
              node({
                role: 'row',
                children: [
                  node({
                    role: 'cell',
                    children: [
                      node({
                        role: 'link',
                        name: 'Open',
                        attrs: { href: '/x' },
                        ref: 'e1',
                      }),
                    ],
                  }),
                ],
              }),
            ],
          }),
        ],
      });
      const result = renderSnapshotTree(tree, 30, META);
      expect(result.truncated).toBe(true);
      expect(result.tier).toBe(2);
      expect(result.nodes_emitted).toBe(2);
      expect(result.snapshot).toBe(
        [
          'Page: Example | https://example.com',
          'table @e0',
          '  Note: sample only ',
          '... [truncated]',
        ].join('\n'),
      );
    });

    describe('table skeleton', () => {
      function cell(
        content: string,
        role: 'cell' | 'columnheader' = 'cell',
      ): SnapshotNode {
        return node({ role, children: [text(content)] });
      }

      function table(
        rows: string[][],
        ref = 'e1',
        hasHeader = true,
      ): SnapshotNode {
        return node({
          role: 'table',
          ref,
          children: rows.map((cells, index) =>
            node({
              role: 'row',
              children: cells.map((content) =>
                cell(
                  content,
                  hasHeader && index === 0 ? 'columnheader' : 'cell',
                ),
              ),
            }),
          ),
        });
      }

      it('renders header names, two sample rows and a note with the rendered row count', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['Order', 'Status'],
                ['#1001', 'Paid'],
                ['#1002', 'Open'],
                ['#1003', 'Shipped'],
              ],
              'e1',
            ),
          ],
        });
        const result = renderSnapshotTree(tree, 3000, META);
        expect(result.snapshot).toBe(
          [
            'Page: Example | https://example.com',
            'table @e1',
            '  Header: Order | Status',
            '  Row: #1001 | Paid',
            '  Row: #1002 | Open',
            '  Note: sample only - showing 2 of 3 rendered rows; use get_text for all data',
          ].join('\n'),
        );
        expect(result.nodes_emitted).toBe(5);
      });

      it('keeps the cross-language fixture equal to the renderer output', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['Order', 'Status'],
                ['#1001', 'Paid @e12'],
                ['#1002', 'Open'],
                ['#1003', 'Shipped'],
              ],
              'e1',
            ),
          ],
        });
        const fixture = readFileSync(
          new URL(
            '../../../apps/bridge-core/internal/memory/testdata/table-skeleton.txt',
            import.meta.url,
          ),
          'utf8',
        );
        const meta = { title: 'Orders', url: 'https://shop.example.com/' };
        expect(`${renderSnapshotTree(tree, 3000, meta).snapshot}\n`).toBe(
          fixture,
        );
      });

      it('renders no header line and treats every row as data when there is no th cell', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['#1001', 'Paid'],
                ['#1002', 'Open'],
                ['#1003', 'Shipped'],
              ],
              'e1',
              false,
            ),
          ],
        });
        const result = renderSnapshotTree(tree, 3000, META);
        expect(result.snapshot).toBe(
          [
            'Page: Example | https://example.com',
            'table @e1',
            '  Row: #1001 | Paid',
            '  Row: #1002 | Open',
            '  Note: sample only - showing 2 of 3 rendered rows; use get_text for all data',
          ].join('\n'),
        );
      });

      it('gives each table its own note indented under its own table', () => {
        const tree = node({
          role: 'generic',
          children: [
            node({
              role: 'generic',
              name: 'Panel',
              children: [
                table([['Order'], ['#1'], ['#2'], ['#3']], 'e1'),
                table([['Name'], ['Widget']], 'e2'),
              ],
            }),
          ],
        });
        const result = renderSnapshotTree(tree, 3000, META);
        expect(result.snapshot).toBe(
          [
            'Page: Example | https://example.com',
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
          ].join('\n'),
        );
      });

      it('omits the row count when the page walk was truncated', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['Order', 'Status'],
                ['#1001', 'Paid'],
              ],
              'e1',
            ),
          ],
        });
        const result = renderSnapshotTree(
          tree,
          3000,
          META,
          'interactive',
          true,
        );
        const noteLine = result.snapshot
          .split('\n')
          .find((line) => line.includes('Note:'));
        expect(noteLine).toBe(
          '  Note: sample only - page walk truncated; use get_text for all data',
        );
        expect(noteLine).not.toMatch(/\d/);
      });

      it('renders the same skeleton when the tier escalates', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['Order', 'Status'],
                ['#1001', 'Paid'],
              ],
              'e1',
            ),
            node({
              role: 'link',
              name: 'x'.repeat(500),
              attrs: { href: '/long' },
              ref: 'e2',
            }),
          ],
        });
        const full = renderSnapshotTree(tree, 3000, META).snapshot.split('\n');
        const cut = renderSnapshotTree(tree, 300, META).snapshot.split('\n');
        expect(cut.at(-1)).toBe('... [truncated]');
        const skeleton = (lines: string[]) =>
          lines.filter(
            (line) =>
              line.trimStart().startsWith('Header:') ||
              line.trimStart().startsWith('Row:') ||
              line.includes('Note:'),
          );
        expect(skeleton(full)).toEqual([
          '  Header: Order | Status',
          '  Row: #1001 | Paid',
          '  Note: sample only - showing 1 of 1 rendered rows; use get_text for all data',
        ]);
        expect(skeleton(cut)).toEqual(skeleton(full));
      });

      it('leaves the full filter without skeleton lines', () => {
        const tree = node({
          role: 'generic',
          children: [
            table(
              [
                ['Order', 'Status'],
                ['#1001', 'Paid'],
              ],
              'e1',
            ),
          ],
        });
        const result = renderSnapshotTree(tree, 3000, META, 'full');
        expect(result.snapshot).not.toContain('Note:');
        expect(result.snapshot).not.toContain('Header:');
        expect(result.snapshot).not.toContain('Row:');
        expect(result.snapshot).toContain('table @e1');
      });
    });

    it('keeps named generics but drops images', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({ role: 'generic', name: 'Inbox', ref: 'e2' }),
          node({ role: 'img', attrs: { src: 'logo.png' }, ref: 'e3' }),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META);
      expect(result.snapshot).toBe(
        ['Page: Example | https://example.com', 'generic [Inbox] @e2'].join(
          '\n',
        ),
      );
    });

    it('drops text runs without emitting tier-2 placeholders', () => {
      const tree = node({
        role: 'generic',
        children: [text('word '.repeat(20).trim())],
      });
      const result = renderSnapshotTree(tree, 30, META);
      expect(result.snapshot).toBe('Page: Example | https://example.com');
      expect(result.nodes_emitted).toBe(0);
      expect(result.snapshot).not.toContain('text suppressed');
    });
  });

  describe('full filter: wrapper generic collapsing', () => {
    it('collapses chains of single-child nameless generics', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'generic',
            children: [
              node({
                role: 'generic',
                children: [node({ role: 'button', name: 'OK' })],
              }),
            ],
          }),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META, 'full');
      expect(result.snapshot).toBe(
        ['Page: Example | https://example.com', 'button [OK]'].join('\n'),
      );
      expect(result.nodes_total).toBe(4);
      expect(result.nodes_emitted).toBe(1);
    });

    it('keeps ref-bearing generics addressable', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'generic',
            ref: 'e5',
            children: [node({ role: 'button', name: 'OK' })],
          }),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META, 'full');
      expect(result.snapshot).toBe(
        [
          'Page: Example | https://example.com',
          'generic @e5',
          '  button [OK]',
        ].join('\n'),
      );
    });

    it('keeps named generics and multi-child generics as structure', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'generic',
            name: 'Inbox',
            children: [node({ role: 'button', name: 'Open' })],
          }),
          node({
            role: 'generic',
            children: [text('one'), text('two')],
          }),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META, 'full');
      expect(result.snapshot).toBe(
        [
          'Page: Example | https://example.com',
          'generic [Inbox]',
          '  button [Open]',
          'generic',
          '  text [one]',
          '  text [two]',
        ].join('\n'),
      );
    });

    it('keeps the table line unchanged across tiers', () => {
      const longText = 'word '.repeat(20).trim(); // 99 chars
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'table',
            ref: 'e1',
            children: [
              node({
                role: 'row',
                children: [node({ role: 'cell', children: [text(longText)] })],
              }),
            ],
          }),
        ],
      });
      const tier0 = renderSnapshotTree(tree, 3000, META, 'full');
      const tier1 = renderSnapshotTree(tree, 90, META, 'full');
      const tier2 = renderSnapshotTree(tree, 70, META, 'full');
      expect(tier0.tier).toBe(0);
      expect(tier1.tier).toBe(1);
      expect(tier2.tier).toBe(2);
      for (const result of [tier0, tier1, tier2]) {
        expect(result.snapshot.split('\n')).toContain('table @e1');
      }
    });

    it('does not collapse wrappers in the interactive filter', () => {
      const tree = node({
        role: 'generic',
        children: [
          node({
            role: 'generic',
            children: [node({ role: 'button', name: 'OK' })],
          }),
        ],
      });
      const result = renderSnapshotTree(tree, 3000, META, 'interactive');
      expect(result.snapshot).toBe(
        ['Page: Example | https://example.com', 'button [OK]'].join('\n'),
      );
    });
  });
});
