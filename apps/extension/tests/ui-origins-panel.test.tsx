// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { describe, expect, it } from 'bun:test';
import type { OriginGrant } from '@browser-bridge/shared';
import { renderToStaticMarkup } from 'react-dom/server';
import { OriginsPanel } from '../src/ui/panels/OriginsPanel';

function render(
  origins: Record<string, OriginGrant>,
  deniedOrigins: Record<string, 'always' | 'session'> = {},
): string {
  return renderToStaticMarkup(
    <OriginsPanel
      origins={origins}
      deniedOrigins={deniedOrigins}
      onRevokeGrant={() => {}}
      onRemoveDenied={() => {}}
    />,
  );
}

describe('Origins panel shows each grant level separately (ADR-0070)', () => {
  it('shows the read and write levels of one origin with their scopes', () => {
    const html = render({
      'https://a.example': { read: 'always', write: 'session' },
    });
    expect(html).toContain('https://a.example — read (always)');
    expect(html).toContain('https://a.example — write (session)');
    expect(html).toContain(
      'aria-label="Revoke read grant for https://a.example"',
    );
    expect(html).toContain(
      'aria-label="Revoke write grant for https://a.example"',
    );
  });

  it('shows only the level that is granted', () => {
    const html = render({ 'https://a.example': { read: 'session' } });
    expect(html).toContain('https://a.example — read (session)');
    expect(html).not.toContain('write grant');
    expect(html).not.toContain('— write');
  });

  it('shows a denied origin with a single remove and no level rows', () => {
    const html = render({}, { 'https://b.example': 'always' });
    expect(html).toContain('https://b.example (always)');
    expect(html).toContain('aria-label="Remove denial for https://b.example"');
    expect(html).not.toContain('grant for');
  });

  it('shows the empty state when there is nothing to list', () => {
    expect(render({})).toContain('No origins approved or denied yet.');
  });
});
