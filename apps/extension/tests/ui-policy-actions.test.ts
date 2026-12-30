import { beforeEach, describe, expect, it } from 'bun:test';
import { applyPolicyOp, type PolicyOp } from '../src/policy-operations';
import {
  clearSessionScoped,
  getPolicyState,
  invalidatePolicyCache,
  normalizePolicyState,
  recordDenial,
  updatePolicyState,
} from '../src/policy-state';
import {
  addGrantEntry,
  type DenialAction,
  handleDenialAction,
  revokeGrantEntry,
  revokeStanceEntry,
} from '../src/ui/policy-actions';
import { requestPolicyOp } from '../src/ui/policy-ops';

// In-memory chrome.storage.local stand-in. Mirrors the fixture used by
// tests/policy-state.test.ts so the two suites stay self-contained.
class PolicyStorageStub extends Map<string, unknown> {
  override set(key: string, value: unknown): this {
    super.set(key, value);
    if (key === 'policyState') invalidatePolicyCache();
    return this;
  }
  override delete(key: string): boolean {
    const removed = super.delete(key);
    if (key === 'policyState') invalidatePolicyCache();
    return removed;
  }
  override clear(): void {
    super.clear();
    invalidatePolicyCache();
  }
}
const store = new PolicyStorageStub();

(globalThis as Record<string, unknown>).chrome = {
  storage: {
    local: {
      get: async (key: string): Promise<Record<string, unknown>> =>
        store.has(key) ? { [key]: store.get(key) } : {},
      set: async (entries: Record<string, unknown>): Promise<void> => {
        for (const [key, value] of Object.entries(entries)) {
          store.set(key, value);
        }
      },
    },
  },
  // The side panel does not write policy state itself: it sends a `policy_op`
  // message and the service worker applies it inside its own write queue
  // (see src/policy-operations.ts). This mock stands in for that handler so
  // the test still exercises the real reducer end to end, including the
  // message shape the UI actually sends.
  runtime: {
    sendMessage: async (message: { type: string; op: PolicyOp }) => {
      if (message.type !== 'policy_op') return undefined;
      const current = normalizePolicyState(store.get('policyState'));
      const patch = applyPolicyOp(current, message.op);
      if (patch === null) {
        return { status: 'ok', data: current };
      }
      const next = { ...current, ...patch };
      store.set('policyState', next);
      return { status: 'ok', data: next };
    },
  },
  // The service worker refreshes the badge as part of the same operation;
  // the action API is irrelevant here, so stub every method it can call.
  action: {
    setBadgeBackgroundColor: async () => {},
    setBadgeText: async () => {},
    setTitle: async () => {},
  },
};

function clickDenial(
  origin: string,
  command: Parameters<typeof recordDenial>[0]['command'] = 'click',
): Parameters<typeof recordDenial>[0] {
  return {
    reason: 'origin_not_approved',
    command,
    origin,
  };
}

describe('handleDenialAction — stable key resolution', () => {
  beforeEach(() => {
    store.clear();
  });

  it('approves the denial the user actually clicked, not the one that ends up at the same index', async () => {
    // recordDenial prepends and dedupes, so seeding order produces
    // [B, A] — most-recent first. Capture B's stable key.
    const denialA = clickDenial('https://a.example');
    const denialB = clickDenial('https://b.example');
    await recordDenial(denialA);
    await recordDenial(denialB);
    const before = await getPolicyState();
    expect(before.recentDenials.map((d) => d.origin)).toEqual([
      'https://b.example',
      'https://a.example',
    ]);
    const keyB = `${denialB.reason}|${denialB.origin ?? ''}|${denialB.command}`;

    // The panel would render [B, A]. The user clicks 'Always' on B
    // (visible at index 0). Between render and click, the agent records
    // a new denial C, which prepends and shifts B from index 0 to index 1.
    await recordDenial(clickDenial('https://c.example'));
    const mid = await getPolicyState();
    expect(mid.recentDenials.map((d) => d.origin)).toEqual([
      'https://c.example',
      'https://b.example',
      'https://a.example',
    ]);

    // The click handler still has the key it captured for B — verify that
    // handleDenialAction resolves against B, not whatever now sits at the
    // original positional index (which would be C, the freshly recorded
    // denial the user did not click on).
    await handleDenialAction('approve-read-write-always', keyB);

    const after = await getPolicyState();
    expect(after.origins['https://b.example']).toEqual({
      read: 'always',
      write: 'always',
    });
    expect(after.origins['https://a.example']).toBeUndefined();
    expect(after.origins['https://c.example']).toBeUndefined();
    expect(after.recentDenials.map((d) => d.origin)).toEqual([
      'https://c.example',
      'https://a.example',
    ]);
  });

  it('dismisses the targeted denial without shifting siblings', async () => {
    const denialA = clickDenial('https://a.example', 'click');
    // 'submit' is a GrantCapability, not a CommandType — passing it here was
    // invisible until these tests were type-checked.
    const denialB = clickDenial('https://b.example', 'type');
    await recordDenial(denialA);
    await recordDenial(denialB);
    const keyA = `${denialA.reason}|${denialA.origin ?? ''}|${denialA.command}`;

    await handleDenialAction('dismiss', keyA);

    const after = await getPolicyState();
    expect(after.recentDenials.map((d) => d.origin)).toEqual([
      'https://b.example',
    ]);
  });

  it('is a no-op when the key no longer exists (already dismissed elsewhere)', async () => {
    await recordDenial(clickDenial('https://a.example'));
    const keyA = 'origin_not_approved|https://a.example|click';
    // Pretend another surface already cleared this denial between render
    // and click — the action must not throw and must not mutate state.
    await updatePolicyState((_state) => ({
      recentDenials: [],
    }));

    await expect(
      handleDenialAction('approve-read-write-always', keyA),
    ).resolves.toBeUndefined();

    const after = await getPolicyState();
    expect(after.origins).toEqual({});
    expect(after.recentDenials).toEqual([]);
  });

  it('approve-read-write-always is a no-op when the denial carries no origin', async () => {
    const denial: Parameters<typeof recordDenial>[0] = {
      reason: 'approval_required',
      command: 'type',
    };
    await recordDenial(denial);
    const key = `${denial.reason}|${denial.command}`;
    const before = await getPolicyState();

    await handleDenialAction('approve-read-write-always', key);

    const after = await getPolicyState();
    expect(after.origins).toEqual(before.origins);
    expect(after.deniedOrigins).toEqual(before.deniedOrigins);
    expect(after.recentDenials.length).toBe(before.recentDenials.length);
  });

  it('allow-once installs a single-use grant scoped to the denial origin', async () => {
    const before = Date.now();
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('allow-once', key);

    const after = await getPolicyState();
    expect(after.recentDenials).toEqual([]);
    expect(after.grants).toHaveLength(1);
    const grant = after.grants[0];
    expect(grant).not.toHaveProperty('singleUse');
    expect(grant.origin).toBe('https://a.example');
    expect(grant.expiresAt).toBeGreaterThan(Date.now());
    // Single-use with a 5-minute TTL (ADR-0073).
    expect(grant.expiresAt).toBeLessThanOrEqual(before + 5 * 60 * 1000 + 1000);
  });
});

// Quick sanity check that the imports + exports wired by the rename still
// flow through the serialized write queue.
describe('handleDenialAction — interaction with policy state', () => {
  beforeEach(() => {
    store.clear();
  });

  it('dismissing a denial updates the badge path without throwing', async () => {
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';
    await expect(handleDenialAction('dismiss', key)).resolves.toBeUndefined();
    const after = await getPolicyState();
    expect(after.recentDenials).toEqual([]);
  });

  it('deny-origin records into deniedOrigins under the same stable key', async () => {
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('deny-origin', key);

    const after = await getPolicyState();
    expect(after.deniedOrigins['https://a.example']).toBe('always');
    expect(after.recentDenials).toEqual([]);
  });
});

// origins / deniedOrigins must stay mutually exclusive — OriginsPanel
// renders both maps together and would show the same origin twice if a
// later action on the same origin did not clear the prior opposite entry.
describe('handleDenialAction — origin map hygiene', () => {
  beforeEach(() => {
    store.clear();
  });

  it('approve-read-write-always on an origin removes any prior deniedOrigins entry', async () => {
    // Seed: origin is currently in deniedOrigins.
    await updatePolicyState((state) => ({
      deniedOrigins: { ...state.deniedOrigins, 'https://a.example': 'always' },
    }));
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('approve-read-write-always', key);

    const after = await getPolicyState();
    expect(after.origins['https://a.example']).toEqual({
      read: 'always',
      write: 'always',
    });
    expect(after.deniedOrigins['https://a.example']).toBeUndefined();
  });

  it('approve-read-write-session on an origin removes any prior deniedOrigins entry', async () => {
    await updatePolicyState((state) => ({
      deniedOrigins: { ...state.deniedOrigins, 'https://a.example': 'always' },
    }));
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('approve-read-write-session', key);

    const after = await getPolicyState();
    expect(after.origins['https://a.example']).toEqual({
      read: 'session',
      write: 'session',
    });
    expect(after.deniedOrigins['https://a.example']).toBeUndefined();
  });

  it('deny-origin on an origin removes any prior origins entry', async () => {
    await updatePolicyState((state) => ({
      origins: {
        ...state.origins,
        'https://a.example': { read: 'session', write: 'session' },
      },
    }));
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('deny-origin', key);

    const after = await getPolicyState();
    expect(after.deniedOrigins['https://a.example']).toBe('always');
    expect(after.origins['https://a.example']).toBeUndefined();
  });

  it('leaves other origins untouched when clearing the conflict on one', async () => {
    await updatePolicyState((state) => ({
      origins: {
        ...state.origins,
        'https://a.example': { read: 'always', write: 'always' },
        'https://b.example': { read: 'session', write: 'session' },
      },
      deniedOrigins: { ...state.deniedOrigins, 'https://a.example': 'always' },
    }));
    await recordDenial(clickDenial('https://a.example'));
    const key = 'origin_not_approved|https://a.example|click';

    await handleDenialAction('approve-read-write-always', key);

    const after = await getPolicyState();
    expect(after.origins['https://a.example']).toEqual({
      read: 'always',
      write: 'always',
    });
    expect(after.origins['https://b.example']).toEqual({
      read: 'session',
      write: 'session',
    });
    expect(after.deniedOrigins['https://a.example']).toBeUndefined();
    expect(after.deniedOrigins['https://b.example']).toBeUndefined();
  });
});

describe('dismissed stance (ADR-0072)', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
  });

  it('records the stance keyed on origin, command and capability, with no mode', async () => {
    await updatePolicyState(() => ({ permissionMode: 'standard' }));
    await recordDenial(clickDenial(ORIGIN, 'click'));

    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
    expect(after.ignoredOrigins[ORIGIN][0]).not.toHaveProperty('mode');
    expect(after.recentDenials).toEqual([]);
  });

  it('records a stance when a one-shot action card is closed', async () => {
    // ADR-0072 unifies origin and action cards: closing the submit card on
    // `type` leaves a stance about that capability, not about the origin.
    await recordDenial({
      reason: 'approval_required',
      command: 'type',
      origin: ORIGIN,
      capability: 'submit',
    });

    await handleDenialAction(
      'dismiss',
      'approval_required|https://a.example|type',
    );

    const after = await getPolicyState();
    expect(after.recentDenials).toEqual([]);
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'type', capability: 'submit' },
    ]);
  });

  it('records a stance when a screenshot or tab-close card is closed', async () => {
    for (const [reason, command, capability] of [
      ['action_out_of_scope', 'screenshot', 'screenshot'],
      ['action_out_of_scope', 'tab:close', 'tab-close'],
    ] as const) {
      store.clear();
      await recordDenial({
        reason,
        command,
        origin: ORIGIN,
        capability,
      });
      await handleDenialAction(
        'dismiss',
        `${reason}|https://a.example|${command}`,
      );

      const after = await getPolicyState();
      expect(after.ignoredOrigins[ORIGIN]).toEqual([{ command, capability }]);
    }
  });

  it('records nothing when closing a card that is not a request', async () => {
    // origin_denied carries only a Dismiss button to take the record away;
    // the human already refused the origin, and a stance is not a refusal.
    await recordDenial({
      reason: 'origin_denied',
      command: 'click',
      origin: ORIGIN,
    });

    await handleDenialAction(
      'dismiss',
      'origin_denied|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(after.recentDenials).toEqual([]);
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
  });

  it('keeps the stance scoped to the command that was closed', async () => {
    await updatePolicyState(() => ({ permissionMode: 'standard' }));
    await recordDenial(clickDenial(ORIGIN, 'tab:new'));

    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|tab:new',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'tab:new', capability: 'origin' },
    ]);
  });

  it('drops the stance when the human grants the origin', async () => {
    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );
    expect((await getPolicyState()).ignoredOrigins[ORIGIN]).toBeDefined();

    // The agent retries, raises the card again, and the human approves.
    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'approve-read-write-always',
      'origin_not_approved|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
    expect(after.origins[ORIGIN]).toEqual({
      read: 'always',
      write: 'always',
    });
  });

  it('a denial clears every stance of the origin', async () => {
    await updatePolicyState((state) => ({
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'click' as const, capability: 'origin' as const },
          { command: 'type' as const, capability: 'submit' as const },
          { command: 'screenshot' as const, capability: 'screenshot' as const },
          { command: 'tab:close' as const, capability: 'tab-close' as const },
        ],
      },
    }));
    await recordDenial(clickDenial(ORIGIN));

    await handleDenialAction(
      'deny-origin',
      'origin_not_approved|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(after.deniedOrigins[ORIGIN]).toBe('always');
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
  });

  it('drops the stance when the human denies the origin outright', async () => {
    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'deny-origin',
      'origin_not_approved|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
    expect(after.deniedOrigins[ORIGIN]).toBe('always');
  });

  it('is idempotent across repeated dismissals of the same request', async () => {
    // Closing the same request twice must not stack a second stance or widen
    // one.
    for (let i = 0; i < 2; i++) {
      await recordDenial(clickDenial(ORIGIN));
      await handleDenialAction(
        'dismiss',
        'origin_not_approved|https://a.example|click',
      );
    }

    const after = await getPolicyState();
    expect(Object.keys(after.ignoredOrigins)).toEqual([ORIGIN]);
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });

  it('does not touch other origins stances', async () => {
    await recordDenial(clickDenial('https://b.example'));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://b.example|click',
    );

    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    const after = await getPolicyState();
    expect(Object.keys(after.ignoredOrigins).sort()).toEqual([
      'https://a.example',
      'https://b.example',
    ]);
  });

  it('works on a profile stored before stances existed', async () => {
    // A pre-ADR-0040 profile has no ignoredOrigins key at all. The merge has
    // to supply the empty map: the gate reads this field on every command,
    // so a missing key read off undefined is a TypeError that takes the whole
    // gate down on the first command after the upgrade.
    store.set('policyState', { origins: {}, deniedOrigins: {} });

    expect((await getPolicyState()).ignoredOrigins).toEqual({});

    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    expect((await getPolicyState()).ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });
});

describe('dismissed stance — regressions for the ways it first shipped wrong', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
  });

  it('keeps a second dismissal from retiring the first', async () => {
    // One slot per origin made the second close overwrite the first, which is
    // exactly the widening ADR-0040 rejects: closing `click` must never decide
    // anything about `type` on the same origin.
    await recordDenial(clickDenial(ORIGIN, 'click'));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    // The agent retries with a different command, is asked again, and the
    // human closes that one too.
    await recordDenial(clickDenial(ORIGIN, 'type'));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|type',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
      { command: 'type', capability: 'origin' },
    ]);
  });

  it('keeps the same command apart by capability', async () => {
    // Closing the submit card on `type` is not a statement about a password
    // field on the same command (ADR-0072).
    await recordDenial({
      reason: 'approval_required',
      command: 'type',
      origin: ORIGIN,
      capability: 'submit',
    });
    await handleDenialAction(
      'dismiss',
      'approval_required|https://a.example|type',
    );

    await recordDenial({
      reason: 'approval_required',
      command: 'type',
      origin: ORIGIN,
      capability: 'sensitive-field',
    });
    await handleDenialAction(
      'dismiss',
      'approval_required|https://a.example|type',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'type', capability: 'submit' },
      { command: 'type', capability: 'sensitive-field' },
    ]);
  });

  it('switching permission mode leaves the stance unchanged', async () => {
    // ADR-0072 drops the mode from the key: a human who switched mode would
    // otherwise be asked again about something they already closed.
    await updatePolicyState(() => ({ permissionMode: 'standard' }));
    await recordDenial(clickDenial(ORIGIN));
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );
    const before = (await getPolicyState()).ignoredOrigins[ORIGIN];

    await requestPolicyOp({ op: 'set_permission_mode', mode: 'strict' });

    const after = await getPolicyState();
    expect(after.permissionMode).toBe('strict');
    expect(after.ignoredOrigins[ORIGIN]).toEqual(before);
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });

  it('a retry under a stance raises no card and leaves the queue empty', async () => {
    // Under ADR-0072 the gate answers a retry under a stance with
    // request_dismissed and records nothing, so the earlier card cannot be
    // replaced by a new one.
    await recordDenial({ ...clickDenial(ORIGIN), mode: 'standard' });
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    await recordDenial({
      reason: 'request_dismissed',
      command: 'click',
      origin: ORIGIN,
      capability: 'origin',
    });

    const after = await getPolicyState();
    expect(after.recentDenials).toEqual([]);
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });
});

describe('revoking a dismissed stance (ADR-0072)', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
    store.set('policyState', {
      ignoredOrigins: {
        [ORIGIN]: [
          { command: 'click', capability: 'origin' },
          { command: 'type', capability: 'submit' },
        ],
        'https://b.example': [
          { command: 'screenshot', capability: 'screenshot' },
        ],
      },
    });
  });

  it('removes only the matching stance and leaves its siblings alone', async () => {
    await revokeStanceEntry(ORIGIN, 'click', 'origin');

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'type', capability: 'submit' },
    ]);
    expect(after.ignoredOrigins['https://b.example']).toHaveLength(1);
  });

  it('drops the origin key once its last stance is revoked', async () => {
    await revokeStanceEntry('https://b.example', 'screenshot', 'screenshot');

    const after = await getPolicyState();
    expect(after.ignoredOrigins['https://b.example']).toBeUndefined();
  });

  it('is a no-op for a stance that is not there', async () => {
    const before = (await getPolicyState()).ignoredOrigins;
    await revokeStanceEntry(ORIGIN, 'click', 'submit');
    expect((await getPolicyState()).ignoredOrigins).toEqual(before);
  });
});

describe('allow-once is not an answer about the origin (ADR-0040)', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
  });

  it('leaves a dismissal standing when the human allows one action instead', async () => {
    // The human closed `click` on this origin. The agent then asked for a
    // screenshot, which is a different question — scoped to a capability, not
    // to the origin — and the human allowed it once. That answer is not about
    // click, so it must not retire the click dismissal: doing so is exactly
    // the widening withStance exists to prevent, reached from the other
    // direction.
    await updatePolicyState(() => ({ permissionMode: 'standard' }));
    await recordDenial({ ...clickDenial(ORIGIN), mode: 'standard' });
    await handleDenialAction(
      'dismiss',
      'origin_not_approved|https://a.example|click',
    );

    await recordDenial({
      reason: 'action_out_of_scope',
      command: 'screenshot',
      origin: ORIGIN,
      capability: 'screenshot',
    });
    await handleDenialAction(
      'allow-once',
      'action_out_of_scope|https://a.example|screenshot',
    );

    const after = await getPolicyState();
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
    // The one-shot grant was still written — that is what was asked for.
    expect(after.grants).toHaveLength(1);
  });
});

describe('origin grant levels (ADR-0070)', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
  });

  async function answer(
    action: DenialAction,
    origin = ORIGIN,
    command: Parameters<typeof recordDenial>[0]['command'] = 'click',
  ) {
    await recordDenial(clickDenial(origin, command));
    await handleDenialAction(
      action,
      `origin_not_approved|${origin}|${command}`,
    );
    return getPolicyState();
  }

  it('Read · session grants only the read level for this session', async () => {
    const after = await answer('approve-read-session');
    expect(after.origins[ORIGIN]).toEqual({ read: 'session' });
  });

  it('Read · always grants only the read level for good', async () => {
    const after = await answer('approve-read-always');
    expect(after.origins[ORIGIN]).toEqual({ read: 'always' });
  });

  it('Read + write · session grants both levels for this session', async () => {
    const after = await answer('approve-read-write-session');
    expect(after.origins[ORIGIN]).toEqual({
      read: 'session',
      write: 'session',
    });
  });

  it('Read + write · always grants both levels for good', async () => {
    const after = await answer('approve-read-write-always');
    expect(after.origins[ORIGIN]).toEqual({ read: 'always', write: 'always' });
  });

  it('a read-only grant leaves an existing write level untouched', async () => {
    await updatePolicyState((state) => ({
      origins: { ...state.origins, [ORIGIN]: { write: 'always' } },
    }));

    const after = await answer('approve-read-session');
    expect(after.origins[ORIGIN]).toEqual({ read: 'session', write: 'always' });
  });

  it('a read-only grant clears a conflicting denial but leaves a write command stance', async () => {
    await updatePolicyState((state) => ({
      deniedOrigins: { ...state.deniedOrigins, [ORIGIN]: 'always' },
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'click' as const, capability: 'origin' as const },
        ],
      },
    }));

    const after = await answer('approve-read-always');
    expect(after.origins[ORIGIN]).toEqual({ read: 'always' });
    expect(after.deniedOrigins[ORIGIN]).toBeUndefined();
    // A read grant says nothing about a write command, so the click stance
    // is not contradicted and stays.
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });

  it('a read grant clears read-command origin stances but not write ones', async () => {
    await updatePolicyState((state) => ({
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'gettext' as const, capability: 'origin' as const },
          { command: 'click' as const, capability: 'origin' as const },
        ],
      },
    }));

    const after = await answer('approve-read-session');
    expect(after.origins[ORIGIN]).toEqual({ read: 'session' });
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
    ]);
  });

  it('a read+write grant clears both read and write origin stances', async () => {
    await updatePolicyState((state) => ({
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'gettext' as const, capability: 'origin' as const },
          { command: 'click' as const, capability: 'origin' as const },
          { command: 'type' as const, capability: 'origin' as const },
        ],
      },
    }));

    const after = await answer('approve-read-write-always');
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
  });

  it('a grant leaves submit, sensitive-field, screenshot and tab-close stances standing', async () => {
    await updatePolicyState((state) => ({
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'type' as const, capability: 'submit' as const },
          { command: 'type' as const, capability: 'sensitive-field' as const },
          { command: 'screenshot' as const, capability: 'screenshot' as const },
          { command: 'tab:close' as const, capability: 'tab-close' as const },
        ],
      },
    }));

    const after = await answer('approve-read-write-always');
    expect(after.ignoredOrigins[ORIGIN]).toEqual([
      { command: 'type', capability: 'submit' },
      { command: 'type', capability: 'sensitive-field' },
      { command: 'screenshot', capability: 'screenshot' },
      { command: 'tab:close', capability: 'tab-close' },
    ]);
  });

  it('revoking one level leaves the other level in place', async () => {
    await updatePolicyState((state) => ({
      origins: {
        ...state.origins,
        [ORIGIN]: { read: 'always', write: 'session' },
      },
    }));

    await revokeGrantEntry(ORIGIN, 'read');
    expect((await getPolicyState()).origins[ORIGIN]).toEqual({
      write: 'session',
    });

    await revokeGrantEntry(ORIGIN, 'write');
    expect((await getPolicyState()).origins[ORIGIN]).toBeUndefined();
  });

  it('revoking a level that is not granted is a no-op', async () => {
    await updatePolicyState((state) => ({
      origins: { ...state.origins, [ORIGIN]: { read: 'always' } },
    }));
    const before = await getPolicyState();

    await revokeGrantEntry(ORIGIN, 'write');

    const after = await getPolicyState();
    expect(after.origins).toEqual(before.origins);
  });
});

// A grant the human creates by hand in the Origins panel (ADR-0070). In
// standard and relaxed no command raises an origin card, so without this
// entry point an origin can never be granted — and screenshot's silent path,
// which needs a Read grant (ADR-0071), can never be reached at all. A manual
// grant must behave exactly like a card grant.
describe('adding a grant by hand (ADR-0070)', () => {
  const ORIGIN = 'https://a.example';

  beforeEach(() => {
    store.clear();
  });

  it('adds either level at either scope', async () => {
    for (const level of ['read', 'write'] as const) {
      for (const scope of ['session', 'always'] as const) {
        store.clear();
        await addGrantEntry(ORIGIN, level, scope);
        expect((await getPolicyState()).origins[ORIGIN]).toEqual({
          [level]: scope,
        });
      }
    }
  });

  it('leaves the other level untouched', async () => {
    await updatePolicyState((state) => ({
      origins: { ...state.origins, [ORIGIN]: { write: 'always' } },
    }));

    await addGrantEntry(ORIGIN, 'read', 'session');

    expect((await getPolicyState()).origins[ORIGIN]).toEqual({
      read: 'session',
      write: 'always',
    });
  });

  it('clears the origin denial and its dismissed stances, leaving other origins alone', async () => {
    const other = 'https://b.example';
    await updatePolicyState((state) => ({
      deniedOrigins: { ...state.deniedOrigins, [ORIGIN]: 'always' },
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [{ command: 'gettext', capability: 'origin' }],
        [other]: [{ command: 'gettext', capability: 'origin' }],
      },
    }));

    await addGrantEntry(ORIGIN, 'read', 'always');

    const after = await getPolicyState();
    expect(after.origins[ORIGIN]).toEqual({ read: 'always' });
    expect(after.deniedOrigins[ORIGIN]).toBeUndefined();
    expect(after.ignoredOrigins[ORIGIN]).toBeUndefined();
    expect(after.ignoredOrigins[other]).toEqual([
      { command: 'gettext', capability: 'origin' },
    ]);
  });

  it('clears only the origin stances the granted level covers', async () => {
    await updatePolicyState((state) => ({
      ignoredOrigins: {
        ...state.ignoredOrigins,
        [ORIGIN]: [
          { command: 'gettext', capability: 'origin' },
          { command: 'click', capability: 'origin' },
          { command: 'type', capability: 'submit' },
          { command: 'screenshot', capability: 'screenshot' },
          { command: 'tab:close', capability: 'tab-close' },
        ],
      },
    }));

    await addGrantEntry(ORIGIN, 'read', 'always');
    expect((await getPolicyState()).ignoredOrigins[ORIGIN]).toEqual([
      { command: 'click', capability: 'origin' },
      { command: 'type', capability: 'submit' },
      { command: 'screenshot', capability: 'screenshot' },
      { command: 'tab:close', capability: 'tab-close' },
    ]);

    await addGrantEntry(ORIGIN, 'write', 'always');
    expect((await getPolicyState()).ignoredOrigins[ORIGIN]).toEqual([
      { command: 'type', capability: 'submit' },
      { command: 'screenshot', capability: 'screenshot' },
      { command: 'tab:close', capability: 'tab-close' },
    ]);
  });

  it('drops a session-scoped level at the next browser session and keeps an always one', async () => {
    await addGrantEntry('https://session.example', 'read', 'session');
    await addGrantEntry(ORIGIN, 'read', 'session');
    await addGrantEntry(ORIGIN, 'write', 'always');

    await clearSessionScoped();

    expect((await getPolicyState()).origins).toEqual({
      [ORIGIN]: { write: 'always' },
    });
  });

  it('produces the same state as the matching card answer', async () => {
    const cardOrigin = 'https://card.example';
    const manualOrigin = 'https://manual.example';
    for (const origin of [cardOrigin, manualOrigin]) {
      await updatePolicyState((state) => ({
        deniedOrigins: { ...state.deniedOrigins, [origin]: 'always' },
        ignoredOrigins: {
          ...state.ignoredOrigins,
          [origin]: [{ command: 'gettext', capability: 'origin' }],
        },
      }));
    }

    await recordDenial(clickDenial(cardOrigin));
    await handleDenialAction(
      'approve-read-always',
      `origin_not_approved|${cardOrigin}|click`,
    );
    await addGrantEntry(manualOrigin, 'read', 'always');

    const after = await getPolicyState();
    expect(after.origins[manualOrigin]).toEqual(after.origins[cardOrigin]);
    expect(after.deniedOrigins[manualOrigin]).toBeUndefined();
    expect(after.ignoredOrigins[manualOrigin]).toBeUndefined();
    expect(after.deniedOrigins[cardOrigin]).toBeUndefined();
    expect(after.ignoredOrigins[cardOrigin]).toBeUndefined();
  });

  it('normalizes a pasted URL to its origin', async () => {
    await addGrantEntry(`${ORIGIN}/some/page?x=1`, 'read', 'always');
    expect((await getPolicyState()).origins).toEqual({
      [ORIGIN]: { read: 'always' },
    });
  });

  it('rejects an origin that is not http(s), or a level or scope it cannot store', async () => {
    await expect(
      addGrantEntry('example.com', 'read', 'always'),
    ).rejects.toThrow('origin is not a valid http(s) origin');
    await expect(
      addGrantEntry(ORIGIN, 'read', 'forever' as 'always'),
    ).rejects.toThrow('grant scope is not recognized');
    expect((await getPolicyState()).origins).toEqual({});
  });
});
