// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { describe, expect, it } from 'bun:test';
import {
  blocklistHit,
  type DenyReason,
  evaluatePolicy,
  type Grant,
  humanDenialMessage,
  isOriginRequestReason,
  originOf,
  type PolicyContext,
  takeoverDenied,
} from './index';
import type { CommandType } from './types';

const NOW = 1_700_000_000_000;
const HOUR = 60 * 60 * 1000;

function ctx(overrides: Partial<PolicyContext> = {}): PolicyContext {
  return {
    takeover: false,
    origin: 'https://example.com',
    originGrant: { read: 'always', write: 'always' },
    now: NOW,
    ...overrides,
  };
}

function grant(overrides: Partial<Grant> = {}): Grant {
  return {
    capability: 'submit',
    origin: 'https://example.com',
    expiresAt: NOW + HOUR,
    ...overrides,
  };
}

function expectDeny(
  decision: ReturnType<typeof evaluatePolicy>,
  reason: DenyReason,
) {
  expect(decision.allow).toBe(false);
  if (!decision.allow) expect(decision.denial.reason).toBe(reason);
}

describe('originOf', () => {
  it('returns origin for http and https URLs', () => {
    expect(originOf('https://a.b/example?x=1')).toBe('https://a.b');
    expect(originOf('http://a.b:8080/path')).toBe('http://a.b:8080');
  });

  it('returns null for protected or non-http(s) schemes', () => {
    for (const url of [
      'chrome://settings',
      'chrome-extension://abc/page.html',
      'chrome-devtools://x',
      'edge://settings',
      'about:blank',
      'file:///etc/passwd',
      'data:text/html,<h1>x</h1>',
      'javascript:alert(1)',
      'view-source:https://example.com',
      'brave://settings',
    ]) {
      expect(originOf(url)).toBeNull();
    }
  });

  it('returns null for unparseable URLs', () => {
    expect(originOf('not a url')).toBeNull();
    expect(originOf(undefined)).toBeNull();
  });
});

describe('takeover', () => {
  it('rejects every command while takeover is active', () => {
    const commands: CommandType[] = [
      'tab:list',
      'pageinfo',
      'snapshot',
      'goBack',
      'refresh',
      'navigate',
      'tab:new',
      'click',
      'type',
      'gettext',
      'screenshot',
      'tab:close',
      'tab:switch',
      'wait:element',
      'wait:navigation',
    ];
    for (const command of commands) {
      expectDeny(
        evaluatePolicy(command, ctx({ takeover: true })),
        'human_assist_active',
      );
    }
  });

  // The extension used to short-circuit url-less tab:new before reaching
  // evaluatePolicy, so Takeover did not cover it and blank tabs kept
  // appearing while the user believed they had the browser.
  it('rejects a blank tab:new while takeover is active', () => {
    expectDeny(
      evaluatePolicy(
        'tab:new',
        ctx({ takeover: true, origin: null, blankNewTab: true }),
      ),
      'human_assist_active',
    );
  });
});

describe('blank tab:new', () => {
  it('allows a url-less tab:new outside takeover', () => {
    // No navigation target exists, so there is no origin to gate and no
    // blocklist entry to match.
    expect(
      evaluatePolicy('tab:new', ctx({ origin: null, blankNewTab: true })),
    ).toEqual({ allow: true });
  });

  it('still hard-denies a named non-http(s) target', () => {
    // blankNewTab is what separates "no url at all" from "a url that parses
    // to a protected origin". Without the flag a file:// / data: target must
    // not slip through the blank-tab shortcut.
    expectDeny(
      evaluatePolicy('tab:new', ctx({ origin: null })),
      'origin_blocked',
    );
  });

  it('still requires an origin approval when a url is supplied', () => {
    expectDeny(
      evaluatePolicy(
        'tab:new',
        ctx({ origin: 'https://elsewhere.test', originGrant: undefined }),
      ),
      'origin_not_approved',
    );
  });

  it('still denies a url target that is on the blocklist', () => {
    expectDeny(
      evaluatePolicy(
        'tab:new',
        ctx({
          origin: 'https://chromewebstore.google.com',
          blocklistHit: true,
        }),
      ),
      'origin_blocked',
    );
  });
});

describe('protected context and blocklist', () => {
  const pageCommands: CommandType[] = [
    'navigate',
    'tab:new',
    'goBack',
    'goForward',
    'refresh',
    'click',
    'type',
    'select',
    'scroll',
    'hover',
    'gettext',
    'gethtml',
    'snapshot',
    'wait:element',
    'screenshot',
  ];

  it('hard-denies page commands in protected (null origin) contexts', () => {
    for (const command of pageCommands) {
      const decision = evaluatePolicy(command, ctx({ origin: null }));
      expectDeny(decision, 'origin_blocked');
      if (!decision.allow) {
        expect(decision.denial.detail).toContain('protected');
      }
    }
  });

  it('hard-denies page commands on blocklist hits, even if origin approved', () => {
    const decision = evaluatePolicy(
      'click',
      ctx({
        origin: 'https://chromewebstore.google.com',
        originGrant: { read: 'always', write: 'always' },
        blocklistHit: true,
      }),
    );
    expectDeny(decision, 'origin_blocked');
  });

  it('blocklist denial has no grant path', () => {
    const decision = evaluatePolicy(
      'navigate',
      ctx({
        origin: 'https://chromewebstore.google.com',
        blocklistHit: true,
        grants: [grant()],
      }),
    );
    expectDeny(decision, 'origin_blocked');
  });

  it('does not deny tab-management commands on protected tabs', () => {
    expect(evaluatePolicy('tab:switch', ctx({ origin: null })).allow).toBe(
      true,
    );
  });
});

describe('read-only commands', () => {
  it('allows tab:list and pageinfo anywhere', () => {
    expect(evaluatePolicy('tab:list', ctx({ origin: null })).allow).toBe(true);
    expect(evaluatePolicy('pageinfo', ctx({ origin: null })).allow).toBe(true);
  });
});

describe('origin gate', () => {
  it('allows gated commands on approved origins', () => {
    for (const command of [
      'navigate',
      'click',
      'type',
      'gettext',
      'snapshot',
      'wait:element',
    ] as const) {
      expect(evaluatePolicy(command, ctx()).allow).toBe(true);
    }
  });

  it('denies page-content reads (snapshot, gettext, gethtml) on unapproved origins', () => {
    for (const command of ['snapshot', 'gettext', 'gethtml'] as const) {
      expectDeny(
        evaluatePolicy(
          command,
          ctx({ origin: 'https://unapproved.site', originGrant: undefined }),
        ),
        'origin_not_approved',
      );
    }
  });

  it('denies with origin_not_approved on unknown origins', () => {
    const decision = evaluatePolicy(
      'click',
      ctx({ origin: 'https://new.site', originGrant: undefined }),
    );
    expectDeny(decision, 'origin_not_approved');
    if (!decision.allow)
      expect(decision.denial.origin).toBe('https://new.site');
  });

  it('denies navigation to unapproved origins', () => {
    expectDeny(
      evaluatePolicy(
        'navigate',
        ctx({ origin: 'https://new.site', originGrant: undefined }),
      ),
      'origin_not_approved',
    );
    expectDeny(
      evaluatePolicy(
        'tab:new',
        ctx({ origin: 'https://new.site', originGrant: undefined }),
      ),
      'origin_not_approved',
    );
  });

  it('denies with origin_denied on denied origins', () => {
    expectDeny(
      evaluatePolicy('click', ctx({ originState: 'denied' })),
      'origin_denied',
    );
  });

  it('one-shot origin grants no longer bypass origin_not_approved (ADR-0073)', () => {
    // No card ever offered "this one action on this origin"; the policy core
    // stops honouring a grant carrying the origin capability altogether.
    expectDeny(
      evaluatePolicy(
        'click',
        ctx({ originGrant: undefined, grants: [grant()] }),
      ),
      'origin_not_approved',
    );
  });

  it('a one-shot grant does not override an explicit denial', () => {
    expectDeny(
      evaluatePolicy(
        'type',
        ctx({
          originState: 'denied',
          submit: true,
          grants: [grant({ capability: 'submit' })],
        }),
      ),
      'origin_denied',
    );
  });

  it('expired grants are ignored', () => {
    expectDeny(
      evaluatePolicy(
        'type',
        ctx({
          submit: true,
          grants: [grant({ capability: 'submit', expiresAt: NOW - 1 })],
        }),
      ),
      'approval_required',
    );
  });

  it('grants scoped to another origin do not apply', () => {
    expectDeny(
      evaluatePolicy(
        'type',
        ctx({
          submit: true,
          grants: [
            grant({ capability: 'submit', origin: 'https://other.site' }),
          ],
        }),
      ),
      'approval_required',
    );
  });
});

describe('type: submit and sensitive fields', () => {
  it('allows plain typing on approved origins without preflight flags', () => {
    const decision = evaluatePolicy('type', ctx());
    expect(decision.allow).toBe(true);
    if (decision.allow) expect(decision.matchedGrants).toBeUndefined();
  });

  it('requires a submit grant for submit=true', () => {
    expectDeny(
      evaluatePolicy('type', ctx({ submit: true })),
      'approval_required',
    );
  });

  it('requires a sensitive-field grant for password fields', () => {
    expectDeny(
      evaluatePolicy('type', ctx({ sensitiveField: true })),
      'approval_required',
    );
  });

  it('a submit grant does not short-circuit the sensitive-field check', () => {
    // A grant for one capability authorizes only that capability: a submit
    // approval does not carry a `type` into a password field.
    const decision = evaluatePolicy(
      'type',
      ctx({
        submit: true,
        sensitiveField: true,
        grants: [grant({ capability: 'submit' })],
      }),
    );
    expectDeny(decision, 'approval_required');
    if (!decision.allow)
      expect(decision.denial.capability).toBe('sensitive-field');
  });

  it('matches the submit and sensitive grants together', () => {
    const g1 = grant({ capability: 'submit' });
    const g2 = grant({ capability: 'sensitive-field' });
    const decision = evaluatePolicy(
      'type',
      ctx({ submit: true, sensitiveField: true, grants: [g1, g2] }),
    );
    expect(decision.allow).toBe(true);
    if (decision.allow) expect(decision.matchedGrants).toEqual([g1, g2]);
  });

  it('matches both grants when submit and sensitive apply together', () => {
    const g1 = grant({ capability: 'submit' });
    const g2 = grant({ capability: 'sensitive-field' });
    const decision = evaluatePolicy(
      'type',
      ctx({ submit: true, sensitiveField: true, grants: [g1, g2] }),
    );
    expect(decision.allow).toBe(true);
    if (decision.allow) expect(decision.matchedGrants).toEqual([g1, g2]);
  });
});

describe('screenshot (ADR-0071)', () => {
  it('allows silently on an Agent tab whose origin has a Read grant', () => {
    for (const read of ['session', 'always'] as const) {
      expect(
        evaluatePolicy(
          'screenshot',
          ctx({ isAgentTab: true, originGrant: { read } }),
        ).allow,
      ).toBe(true);
    }
  });

  it('asks on a human tab even when the origin has a Read grant', () => {
    for (const isAgentTab of [false, undefined] as const) {
      const decision = evaluatePolicy(
        'screenshot',
        ctx({
          isAgentTab,
          originGrant: { read: 'always', write: 'always' },
        }),
      );
      expectDeny(decision, 'action_out_of_scope');
      if (!decision.allow)
        expect(decision.denial.capability).toBe('screenshot');
    }
  });

  it('asks on an Agent tab whose origin has no Read grant', () => {
    for (const originGrant of [undefined, { write: 'always' as const }]) {
      const decision = evaluatePolicy(
        'screenshot',
        ctx({ isAgentTab: true, originGrant }),
      );
      expectDeny(decision, 'action_out_of_scope');
      if (!decision.allow)
        expect(decision.denial.capability).toBe('screenshot');
    }
  });

  it('matches a one-shot screenshot grant for the executor to consume on success', () => {
    const g = grant({ capability: 'screenshot' });
    const decision = evaluatePolicy(
      'screenshot',
      ctx({ isAgentTab: false, grants: [g] }),
    );
    expect(decision.allow).toBe(true);
    if (decision.allow) expect(decision.matchedGrants).toEqual([g]);
  });

  it('hard-denies a denied origin, with or without a one-shot grant', () => {
    const decision = evaluatePolicy(
      'screenshot',
      ctx({
        isAgentTab: true,
        originState: 'denied',
        grants: [grant({ capability: 'screenshot' })],
      }),
    );
    expectDeny(decision, 'origin_denied');
    if (!decision.allow) expect(decision.denial.capability).toBeUndefined();
  });
});

describe('tab:close', () => {
  it('allows closing agent-opened tabs', () => {
    expect(evaluatePolicy('tab:close', ctx({ isAgentTab: true })).allow).toBe(
      true,
    );
  });

  it('denies closing user tabs with the tab-close capability', () => {
    const decision = evaluatePolicy('tab:close', ctx({ isAgentTab: false }));
    expectDeny(decision, 'action_out_of_scope');
    if (!decision.allow) expect(decision.denial.capability).toBe('tab-close');
  });

  it('tab-close grant allows a one-time bypass', () => {
    const g = grant({ capability: 'tab-close' });
    const decision = evaluatePolicy(
      'tab:close',
      ctx({ isAgentTab: false, grants: [g] }),
    );
    expect(decision.allow).toBe(true);
    if (decision.allow) expect(decision.matchedGrants).toEqual([g]);
  });
});

describe('unrestricted commands', () => {
  it('allows goBack/goForward/refresh/wait:navigation/tab:switch on normal origins', () => {
    for (const command of [
      'goBack',
      'goForward',
      'refresh',
      'wait:navigation',
      'tab:switch',
    ] as const) {
      expect(evaluatePolicy(command, ctx()).allow).toBe(true);
    }
  });
});
describe('fail-closed policy', () => {
  it('denies commands it does not recognize instead of allowing them', () => {
    const decision = evaluatePolicy('wipeHistory' as CommandType, ctx());
    expectDeny(decision, 'unknown_command');
  });

  it('denies unknown commands even on approved origins with grants', () => {
    const decision = evaluatePolicy(
      'eval' as CommandType,
      ctx({ grants: [grant()], sensitiveField: true, submit: true }),
    );
    expectDeny(decision, 'unknown_command');
  });
});

describe('blocklistHit', () => {
  it('matches hostnames and subdomains', () => {
    expect(blocklistHit('https://chromewebstore.google.com')).toBe(true);
    expect(blocklistHit('https://sub.chromewebstore.google.com')).toBe(true);
    expect(blocklistHit('https://example.com')).toBe(false);
  });

  it('matches extra entries, including full origins', () => {
    expect(blocklistHit('https://evil.example', ['evil.example'])).toBe(true);
    expect(blocklistHit('https://evil.example', ['https://evil.example'])).toBe(
      true,
    );
    expect(
      blocklistHit('https://other.example', ['https://evil.example']),
    ).toBe(false);
  });

  it('ignores null origins (protected denial is a separate rule)', () => {
    expect(blocklistHit(null)).toBe(false);
  });
});

describe('humanDenialMessage', () => {
  it('produces non-empty text for every reason', () => {
    const reasons = [
      'human_assist_active',
      'origin_not_approved',
      'origin_ignored',
      'request_dismissed',
      'origin_denied',
      'origin_blocked',
      'action_out_of_scope',
      'approval_required',
      'unknown_command',
    ] as const;
    for (const reason of reasons) {
      const message = humanDenialMessage({
        reason,
        command: 'click',
        origin: 'https://example.com',
      });
      expect(message.length).toBeGreaterThan(10);
    }
  });

  it('tells the agent a human must approve the origin in the side panel', () => {
    const message = humanDenialMessage({
      reason: 'origin_not_approved',
      command: 'navigate',
      origin: 'https://example.com',
    });
    expect(message).toContain('https://example.com');
    expect(message).toContain('Browser Bridge side panel');
    expect(message).toContain('WebFetch');
  });
});

describe('dismissed stance (ADR-0072)', () => {
  const DISMISSED = {
    origin: 'https://unapproved.site',
    dismissedCapabilities: ['origin' as const],
    originGrant: undefined,
  };

  const READ_GATED: CommandType[] = [
    'navigate',
    'tab:new',
    'snapshot',
    'gettext',
    'gethtml',
  ];
  const WRITE_GATED: CommandType[] = [
    'click',
    'type',
    'select',
    'scroll',
    'hover',
  ];

  it('answers a dismissed request with its own reason, not as unapproved', () => {
    // The two reasons ask the agent for opposite things — "go and get it
    // approved" against "stop knocking" — so the dismissal cannot ride the
    // existing reason with a different label somewhere in the UI. It is also
    // its own reason rather than the old origin_ignored: ADR-0072 covers
    // every card, including the one-shot action cards.
    for (const mode of ['strict', 'standard'] as const) {
      for (const command of WRITE_GATED) {
        const decision = evaluatePolicy(
          command,
          ctx({ ...DISMISSED, permissionMode: mode }),
        );
        expectDeny(decision, 'request_dismissed');
        if (!decision.allow) expect(decision.denial.capability).toBe('origin');
      }
    }
    // Reads are only gated in strict (ADR-0038), so that is the only mode in
    // which a dismissed read has a request to have been declined.
    for (const command of READ_GATED) {
      expectDeny(
        evaluatePolicy(
          command,
          ctx({ ...DISMISSED, permissionMode: 'strict' }),
        ),
        'request_dismissed',
      );
    }
  });

  it('never outranks a denial', () => {
    // Deny is a hard rail in every mode. A dismissal is the absence of a
    // decision, so it must not be able to read as anything weaker.
    for (const mode of ['strict', 'standard', 'relaxed'] as const) {
      expectDeny(
        evaluatePolicy(
          'navigate',
          ctx({ ...DISMISSED, originState: 'denied', permissionMode: mode }),
        ),
        'origin_denied',
      );
    }
  });

  it('says nothing in a mode that does not gate this command', () => {
    // Relaxed gates nothing origin-scoped, and standard gates reads no
    // longer, so there is no request to have been declined. A dismissal that
    // reached here would invent an objection the human never made — and would
    // hold back a command the mode had already released.
    for (const command of WRITE_GATED) {
      expect(
        evaluatePolicy(
          command,
          ctx({ ...DISMISSED, permissionMode: 'relaxed' }),
        ).allow,
      ).toBe(true);
    }
    for (const command of READ_GATED) {
      for (const mode of ['standard', 'relaxed'] as const) {
        expect(
          evaluatePolicy(command, ctx({ ...DISMISSED, permissionMode: mode }))
            .allow,
        ).toBe(true);
      }
    }
  });

  it('leaves commands outside the origin gate alone', () => {
    // Observer commands were never gated on the origin, so a dismissal has
    // nothing to say about them either.
    for (const command of [
      'tab:list',
      'pageinfo',
      'tab:switch',
      'wait:element',
      'wait:navigation',
      'goBack',
      'goForward',
      'refresh',
    ] as CommandType[]) {
      for (const mode of ['strict', 'standard'] as const) {
        expect(
          evaluatePolicy(command, ctx({ ...DISMISSED, permissionMode: mode }))
            .allow,
        ).toBe(true);
      }
    }
  });

  it('covers one-shot action cards by capability, not command alone', () => {
    // ADR-0072 keys a stance on (origin, command, capability): closing the
    // submit card on `type` is not a statement about a password field on the
    // same command.
    const submit = evaluatePolicy(
      'type',
      ctx({
        permissionMode: 'strict',
        originGrant: { write: 'always' },
        submit: true,
        dismissedCapabilities: ['submit'],
      }),
    );
    expectDeny(submit, 'request_dismissed');
    if (!submit.allow) expect(submit.denial.capability).toBe('submit');

    const otherCapability = evaluatePolicy(
      'type',
      ctx({
        permissionMode: 'strict',
        originGrant: { write: 'always' },
        submit: true,
        dismissedCapabilities: ['origin'],
      }),
    );
    expectDeny(otherCapability, 'approval_required');

    const sensitive = evaluatePolicy(
      'type',
      ctx({
        permissionMode: 'strict',
        originGrant: { write: 'always' },
        sensitiveField: true,
        dismissedCapabilities: ['sensitive-field'],
      }),
    );
    expectDeny(sensitive, 'request_dismissed');
    if (!sensitive.allow)
      expect(sensitive.denial.capability).toBe('sensitive-field');
  });

  it('covers screenshot and tab:close cards', () => {
    for (const [command, capability] of [
      ['screenshot', 'screenshot'],
      ['tab:close', 'tab-close'],
    ] as const) {
      const decision = evaluatePolicy(
        command,
        ctx({
          permissionMode: 'strict',
          isAgentTab: false,
          originGrant: undefined,
          dismissedCapabilities: [capability],
        }),
      );
      expectDeny(decision, 'request_dismissed');
      if (!decision.allow) expect(decision.denial.capability).toBe(capability);
    }
  });

  it('a silent standing grant outranks a stale stance', () => {
    // A granted level runs silent; clearing a stale stance is the job of
    // granting or denying, not of the gate letting the stance override it.
    expect(
      evaluatePolicy(
        'screenshot',
        ctx({
          isAgentTab: true,
          originGrant: { read: 'always' },
          dismissedCapabilities: ['screenshot'],
        }),
      ).allow,
    ).toBe(true);
  });

  it('tells the agent the human did not approve and not to repeat it', () => {
    const message = humanDenialMessage({
      reason: 'request_dismissed',
      command: 'click',
      origin: 'https://unapproved.site',
      capability: 'origin',
    });
    expect(message).toContain('https://unapproved.site');
    expect(message).toMatch(/did not approve/i);
    expect(message).toMatch(/do not repeat/i);
    expect(message.toLowerCase()).toContain('session');
    // The unapproved text ends "then the command can be retried". Reused
    // here it would instruct the agent to do exactly what the human closed.
    expect(message).not.toContain('can be retried');
    // The do-not-route-around-the-gate warning stays: it is a security note,
    // not an instruction to ask, and an agent told to stop is exactly the one
    // that starts looking for a side door.
    expect(message).toContain('WebFetch');
    // A dismissal is not a refusal, so the text has to leave the human a way
    // back in rather than silently ending the origin for good.
    expect(message.toLowerCase()).toContain('block');
    // And the words differ from every neighbouring reason, so an agent that
    // only reads text can tell them apart.
    for (const reason of [
      'origin_not_approved',
      'origin_ignored',
      'origin_denied',
    ] as const) {
      expect(message).not.toBe(
        humanDenialMessage({
          reason,
          command: 'click',
          origin: 'https://unapproved.site',
        }),
      );
    }
  });
});

describe('isOriginRequestReason', () => {
  it('covers exactly the reasons a human can grant or refuse an origin', () => {
    // Four call sites used to spell this set out independently, and the
    // 11-test first version stayed green through all of them disagreeing.
    for (const reason of ['origin_not_approved', 'origin_ignored'] as const) {
      expect(isOriginRequestReason(reason)).toBe(true);
    }
  });

  it('excludes every reason that is not a request about the origin', () => {
    for (const reason of [
      'human_assist_active',
      'request_dismissed',
      'origin_denied',
      'origin_blocked',
      'action_out_of_scope',
      'approval_required',
      'unknown_command',
    ] as const) {
      expect(isOriginRequestReason(reason)).toBe(false);
    }
  });

  it('is exhaustive, so a new reason cannot be silently left out', () => {
    // The reason this exists: a follow-up adding a new origin-scoped reason
    // had to remember four places. A record that must be updated keeps the
    // set open by accident.
    const reasons: DenyReason[] = [
      'human_assist_active',
      'origin_not_approved',
      'origin_ignored',
      'request_dismissed',
      'origin_denied',
      'origin_blocked',
      'action_out_of_scope',
      'approval_required',
      'unknown_command',
    ];
    for (const reason of reasons) {
      expect(typeof isOriginRequestReason(reason)).toBe('boolean');
    }
  });
});

describe('takeover denials carry the real mode', () => {
  it('does not report strict for a profile in another mode', () => {
    // The field is optional on PolicyContext, so a caller omitting it
    // type-checks and then falls back to DEFAULT_PERMISSION_MODE. That put a
    // guaranteed-wrong value on the wire for every Takeover refusal from a
    // relaxed or standard profile, and this function is the one that stamps
    // it (F5).
    for (const mode of ['strict', 'standard', 'relaxed'] as const) {
      const decision = takeoverDenied('click', true, {
        origin: 'https://example.com',
        permissionMode: mode,
      });
      expect(decision).not.toBeNull();
      if (decision && !decision.allow) expect(decision.denial.mode).toBe(mode);
    }
  });

  it('resolves an omitted mode the same way the gate does', () => {
    const omitted = takeoverDenied('click', true, { origin: null });
    const explicit = takeoverDenied('click', true, {
      origin: null,
      permissionMode: 'strict',
    });
    expect(omitted).toEqual(explicit);
  });
});
