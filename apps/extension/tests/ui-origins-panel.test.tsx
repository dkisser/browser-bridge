// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { describe, expect, it } from 'bun:test';
import type { OriginGrant } from '@browser-bridge/shared';
import { renderToStaticMarkup } from 'react-dom/server';
import type { PolicyState } from '../src/policy-state';
import { OriginsPanel } from '../src/ui/panels/OriginsPanel';

function render(
  origins: Record<string, OriginGrant>,
  deniedOrigins: Record<string, 'always' | 'session'> = {},
  ignoredOrigins: PolicyState['ignoredOrigins'] = {},
): string {
  return renderToStaticMarkup(
    <OriginsPanel
      origins={origins}
      deniedOrigins={deniedOrigins}
      ignoredOrigins={ignoredOrigins}
      onRevokeGrant={() => {}}
      onRemoveDenied={() => {}}
      onRevokeStance={() => {}}
      onAddGrant={() => {}}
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
    expect(render({})).toContain(
      'No origins granted, denied or dismissed yet.',
    );
  });
});

describe('Origins panel lists dismissed stances and can revoke them (ADR-0072)', () => {
  const ORIGIN = 'https://dismissed.example';

  it('lists each stance with its command and capability', () => {
    const html = render(
      {},
      {},
      {
        [ORIGIN]: [
          { command: 'click', capability: 'origin' },
          { command: 'type', capability: 'submit' },
        ],
      },
    );
    expect(html).toContain(`${ORIGIN} — click (origin)`);
    expect(html).toContain(`${ORIGIN} — type (submit)`);
    expect(html).toContain(
      `aria-label="Revoke dismissal for ${ORIGIN} click (origin)"`,
    );
    expect(html).toContain(
      `aria-label="Revoke dismissal for ${ORIGIN} type (submit)"`,
    );
  });

  it('is not empty when only stances are present', () => {
    const html = render(
      {},
      {},
      {
        [ORIGIN]: [{ command: 'click', capability: 'origin' }],
      },
    );
    expect(html).not.toContain('No origins granted, denied or dismissed yet.');
  });
});

// Without a by-hand grant entry an origin can never be approved in standard
// or relaxed, where no command raises an origin card (ADR-0070) — and the
// Read grant that screenshot's silent path needs (ADR-0071) is unreachable.
describe('Origins panel can add a grant by hand (ADR-0070)', () => {
  it('offers an origin input, both levels, both scopes and an add button', () => {
    const html = render({});
    expect(html).toContain('aria-label="Origin to grant"');
    expect(html).toContain('placeholder="https://example.com"');
    expect(html).toContain('aria-label="Grant level"');
    expect(html).toContain('aria-label="Grant scope"');
    expect(html).toContain('>Read<');
    expect(html).toContain('>Write<');
    expect(html).toContain('>This session<');
    expect(html).toContain('>Always<');
    expect(html).toContain('>Add grant<');
  });

  it('defaults to the narrowest grant — read, this session', () => {
    const html = render({});
    expect(html).toMatch(/<option value="read" selected="">Read<\/option>/);
    expect(html).toMatch(
      /<option value="session" selected="">This session<\/option>/,
    );
    expect(html).not.toMatch(/<option value="write" selected="">/);
    expect(html).not.toMatch(/<option value="always" selected="">/);
  });
});
