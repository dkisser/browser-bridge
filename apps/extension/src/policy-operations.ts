// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import type {
  CommandType,
  Denial,
  Grant,
  GrantCapability,
  OriginGrant,
  OriginGrantScope,
  PermissionMode,
} from '@browser-bridge/shared';
import {
  commandMeta,
  denialKey,
  isOriginRequestReason,
  originOf,
} from '@browser-bridge/shared';
import type { DismissedStance, PolicyState } from './policy-state';

// Pure policy-state mutations, owned by the service worker.
//
// These used to live in ui/policy-actions.ts as callbacks passed to
// updatePolicyState — and the UI ran them itself. That was the bug: the
// serialization queue in policy-state.ts is a module-level variable, so
// every JS context (service worker, side panel, settings page) has its own
// copy. Two contexts could therefore read the same policy state, compute
// their own patches, and write the whole object back, and the loser's write
// would silently restore fields the winner had already changed — including a
// one-shot grant the service worker had just claimed, turning an approval
// into a reusable one. The user's takeover toggle could vanish the same way.
//
// A callback cannot cross the runtime message boundary, so the fix is to
// invert the shape: the operations are plain data-in/data-out functions that
// the service worker runs inside its own queue, and the UI names the
// operation it wants instead of supplying the code to perform it. The
// service worker is now the only writer, and its queue is the only queue
// that matters.

const GRANT_TTL_MS = 5 * 60 * 1000;

export type DenialAction =
  | 'approve-read-session'
  | 'approve-read-always'
  | 'approve-read-write-session'
  | 'approve-read-write-always'
  | 'deny-origin'
  | 'allow-once'
  | 'dismiss';

export type OriginKind = 'origins' | 'deniedOrigins';
export type OriginLevel = 'read' | 'write';

// The wire shape of a policy operation request from the UI to the service
// worker. Discriminated on `op` so the service worker's handler is exhaustive
// and a new operation cannot be added without handling it.
export type PolicyOp =
  | { op: 'denial_action'; action: DenialAction; targetKey: string }
  | { op: 'remove_origin'; kind: OriginKind; origin: string }
  | { op: 'revoke_grant'; origin: string; level: OriginLevel }
  | {
      op: 'add_grant';
      origin: string;
      level: OriginLevel;
      scope: OriginGrantScope;
    }
  | {
      op: 'revoke_stance';
      origin: string;
      command: CommandType;
      capability: GrantCapability;
    }
  | { op: 'add_block'; entry: string }
  | { op: 'remove_block'; entry: string }
  | { op: 'remove_download'; id: number }
  | { op: 'set_takeover'; desired: boolean }
  | { op: 'set_permission_mode'; mode: PermissionMode }
  | { op: 'set_pairing_token'; token: string };

// denyChanges resolves the target denial by stable key rather than array
// index: the index captured at render time may no longer point at the same
// denial if a new one was prepended between render and click. Keying keeps
// the action bound to the card the user actually saw.
function findDenial(
  state: PolicyState,
  targetKey: string,
): { index: number; denial: Denial; remaining: Denial[] } | null {
  const index = state.recentDenials.findIndex(
    (d) => denialKey(d) === targetKey,
  );
  if (index === -1) return null;
  return {
    index,
    denial: state.recentDenials[index],
    remaining: state.recentDenials.filter((_, i) => i !== index),
  };
}

// withoutOrigin drops one key from a map, leaving it untouched when the key
// is not there. Generic so it works for the origins map (OriginGrant),
// deniedOrigins (a scope) and ignoredOrigins (a stance list) without
// widening any of them.
function withoutOrigin<T>(
  map: Record<string, T>,
  origin: string | undefined,
): Record<string, T> {
  if (origin === undefined || map[origin] === undefined) return map;
  return Object.fromEntries(
    Object.entries(map).filter(([key]) => key !== origin),
  );
}

// withStance adds one (command, capability) stance to an origin, replacing any
// entry for that same pair and leaving the origin's other stances alone. A
// list rather than a single slot: the human who closed `click` and later
// `type` made two decisions, and storing the second must not silently retire
// the first — that would turn a narrow human choice into a wider one than
// they ever made (ADR-0072).
function withStance(
  map: Record<string, DismissedStance[]>,
  origin: string,
  stance: DismissedStance,
): Record<string, DismissedStance[]> {
  const existing = map[origin] ?? [];
  return {
    ...map,
    [origin]: [
      ...existing.filter(
        (held) =>
          held.command !== stance.command ||
          held.capability !== stance.capability,
      ),
      stance,
    ],
  };
}

// The capability a closed card was asking about. The gate always stamps it on
// an actionable denial; the fallback covers an ADR-0040 origin card stored
// before it did. Cards with no capability at all (origin_denied, blocklist,
// unknown command) are not requests and record no stance.
function stanceCapability(denial: Denial): GrantCapability | undefined {
  if (denial.capability !== undefined) return denial.capability;
  return isOriginRequestReason(denial.reason) ? 'origin' : undefined;
}

// The grant level a stance's command belongs to: the manifest's read and
// write classes are what the two Origin grant levels cover (ADR-0070). An
// observer or sensitive command has no standing level of its own.
function stanceGrantLevel(command: CommandType): OriginLevel | null {
  const safety = commandMeta(command)?.safety;
  if (safety === 'read') return 'read';
  if (safety === 'write') return 'write';
  return null;
}

// A grant retires only the stances it contradicts. An origin stance on a
// command level the granted levels cover is answered by the grant; a submit,
// sensitive-field, screenshot or tab-close stance is a different question the
// grant never answered, and a read grant says nothing about a write command.
function withoutGrantedStances(
  map: Record<string, DismissedStance[]>,
  origin: string,
  granted: readonly OriginLevel[],
): Record<string, DismissedStance[]> {
  const held = map[origin];
  if (held === undefined) return map;
  const remaining = held.filter((stance) => {
    if (stance.capability !== 'origin') return true;
    const level = stanceGrantLevel(stance.command);
    return level === null || !granted.includes(level);
  });
  if (remaining.length === held.length) return map;
  if (remaining.length === 0) return withoutOrigin(map, origin);
  return { ...map, [origin]: remaining };
}

// Merges a grant patch into the origin's entry and retires the origin's
// denial and the stances the granted levels contradict. Shared by the card
// answer and the manual Origins add so the two cannot drift.
function mergeGrant(
  state: PolicyState,
  origin: string,
  patch: Partial<OriginGrant>,
): Pick<PolicyState, 'origins' | 'deniedOrigins' | 'ignoredOrigins'> {
  const granted = (['read', 'write'] as const).filter(
    (level) => patch[level] !== undefined,
  );
  return {
    origins: {
      ...state.origins,
      [origin]: {
        ...(state.origins[origin] ?? {}),
        ...patch,
      },
    },
    deniedOrigins: withoutOrigin(state.deniedOrigins, origin),
    ignoredOrigins: withoutGrantedStances(
      state.ignoredOrigins,
      origin,
      granted,
    ),
  };
}

// The five-answer origin card (ADR-0070): each approval answer names the
// level(s) it grants and their scope. A read-only answer leaves an existing
// write level untouched — it says nothing about writing, not that writing is
// revoked.
function originGrantForAction(
  action: DenialAction,
): Partial<OriginGrant> | null {
  switch (action) {
    case 'approve-read-session':
      return { read: 'session' };
    case 'approve-read-always':
      return { read: 'always' };
    case 'approve-read-write-session':
      return { read: 'session', write: 'session' };
    case 'approve-read-write-always':
      return { read: 'always', write: 'always' };
    default:
      return null;
  }
}

/**
 * Applies a denial-card action. Returns null when the target denial is gone
 * (already resolved by another click) or the action is not applicable, so the
 * service worker leaves the state untouched.
 */
export function applyDenialAction(
  state: PolicyState,
  action: DenialAction,
  targetKey: string,
): Partial<PolicyState> | null {
  const found = findDenial(state, targetKey);
  if (!found) return null;
  const { denial, remaining } = found;

  if (action === 'dismiss') {
    // Closing any actionable card — an origin request or a one-shot action
    // card — records a Dismissed stance (ADR-0072). Keyed on (origin,
    // command, capability), never on the Permission mode: switching mode must
    // not ask again about something the human already closed.
    const capability = stanceCapability(denial);
    if (denial.origin === undefined || capability === undefined) {
      return { recentDenials: remaining };
    }
    return {
      recentDenials: remaining,
      ignoredOrigins: withStance(state.ignoredOrigins, denial.origin, {
        command: denial.command,
        capability,
      }),
    };
  }

  const grantPatch = originGrantForAction(action);
  if (grantPatch !== null) {
    if (denial.origin === undefined) {
      // The button set never offers these for origin-less denials, but a
      // stale UI could still invoke them. Refuse rather than write a grant
      // with no origin.
      throw new Error('approve requires a denial with an origin');
    }
    return {
      ...mergeGrant(state, denial.origin, grantPatch),
      recentDenials: remaining,
    };
  }

  // The maps must stay mutually exclusive — OriginsPanel renders them
  // together and would otherwise show the same origin twice.
  const clearedOrigins = withoutOrigin(state.origins, denial.origin);
  const clearedDeniedOrigins = withoutOrigin(
    state.deniedOrigins,
    denial.origin,
  );

  switch (action) {
    case 'deny-origin': {
      if (denial.origin === undefined) {
        throw new Error('deny-origin requires a denial with an origin');
      }
      return {
        origins: clearedOrigins,
        deniedOrigins: {
          ...clearedDeniedOrigins,
          [denial.origin]: 'always',
        },
        // A denial outranks every stance of the origin, whatever its
        // capability or level.
        ignoredOrigins: withoutOrigin(state.ignoredOrigins, denial.origin),
        recentDenials: remaining,
      };
    }
    case 'allow-once': {
      const grant: Grant = {
        capability: denial.capability ?? 'submit',
        ...(denial.origin !== undefined ? { origin: denial.origin } : {}),
        expiresAt: Date.now() + GRANT_TTL_MS,
      };
      // Deliberately no ignoredOrigins here, and deliberately not the
      // "answers retire the stance" rule above either. Allow-once is scoped to
      // a capability for this one attempt; it says nothing about the origin,
      // so it cannot answer a dismissal of some other command there. An
      // earlier version cleared them, which meant allowing a single screenshot
      // silently un-ignored a `click` the human had closed.
      return { grants: [...state.grants, grant], recentDenials: remaining };
    }
    default:
      return null;
  }
}

export function applyRemoveOrigin(
  state: PolicyState,
  kind: OriginKind,
  origin: string,
): Partial<PolicyState> {
  if (kind === 'origins') {
    return { origins: withoutOrigin(state.origins, origin) };
  }
  return { deniedOrigins: withoutOrigin(state.deniedOrigins, origin) };
}

// Revoking one level leaves the other in place (ADR-0070); the origin entry
// disappears only once neither level is granted.
export function applyRevokeGrant(
  state: PolicyState,
  origin: string,
  level: OriginLevel,
): Partial<PolicyState> | null {
  const current = state.origins[origin];
  if (current === undefined || current[level] === undefined) return null;
  const remaining: OriginGrant = { ...current };
  delete remaining[level];
  const origins = { ...state.origins };
  if (remaining.read === undefined && remaining.write === undefined) {
    delete origins[origin];
  } else {
    origins[origin] = remaining;
  }
  return { origins };
}

// Adding one level by hand from the Origins panel is the same answer a card
// gives (ADR-0070): it sets that level at the chosen scope, leaves the other
// level alone, and retires a conflicting denial and the stances that level
// contradicts. Needed because in standard and relaxed no command raises an
// origin card, so otherwise an origin could never be granted there.
export function applyAddGrant(
  state: PolicyState,
  origin: string,
  level: OriginLevel,
  scope: OriginGrantScope,
): Partial<PolicyState> {
  // Normalize through the same parser the gate uses to derive an origin, so a
  // pasted URL with a path still keys the grant the gate will look up.
  const normalized = originOf(origin);
  if (normalized === null) {
    throw new Error(`origin is not a valid http(s) origin: ${origin}`);
  }
  // The op crosses a process boundary as an unchecked assertion, so re-check
  // the level and scope rather than storing an unrecognized value.
  if (level !== 'read' && level !== 'write') {
    throw new Error(`grant level is not recognized: ${String(level)}`);
  }
  if (scope !== 'session' && scope !== 'always') {
    throw new Error(`grant scope is not recognized: ${String(scope)}`);
  }
  return mergeGrant(state, normalized, { [level]: scope });
}

// Revoking one stance drops only that (origin, command, capability) entry, so
// the human can undo "stop asking about that" without touching grants,
// denials, or another request they also closed (ADR-0072).
export function applyRevokeStance(
  state: PolicyState,
  origin: string,
  command: CommandType,
  capability: GrantCapability,
): Partial<PolicyState> | null {
  const held = state.ignoredOrigins[origin];
  if (held === undefined) return null;
  const remaining = held.filter(
    (stance) => stance.command !== command || stance.capability !== capability,
  );
  if (remaining.length === held.length) return null;
  const ignoredOrigins = { ...state.ignoredOrigins };
  if (remaining.length === 0) delete ignoredOrigins[origin];
  else ignoredOrigins[origin] = remaining;
  return { ignoredOrigins };
}

export function applyAddBlock(
  state: PolicyState,
  entry: string,
): Partial<PolicyState> | null {
  if (state.blockedOrigins.includes(entry)) return null;
  return { blockedOrigins: [...state.blockedOrigins, entry] };
}

export function applyRemoveBlock(
  state: PolicyState,
  entry: string,
): Partial<PolicyState> {
  return {
    blockedOrigins: state.blockedOrigins.filter((item) => item !== entry),
  };
}

export function applyRemoveDownload(
  state: PolicyState,
  id: number,
): Partial<PolicyState> {
  return {
    pendingDownloads: state.pendingDownloads.filter((d) => d.id !== id),
  };
}

// Releasing Takeover also drops the denials the takeover itself produced.
//
// recordDenial no longer writes them, but state written before that still
// carries them, and there is no other path that would ever remove one. Left
// alone, a user who had takeover engaged once comes back to an Approvals
// panel full of refusals worded as though the human were still in control —
// the panel contradicting the switch they just turned off. Only a release
// clears them: while takeover is on they would be suppressed anyway, and
// dropping them on engage would hide a list the user has not asked about.
export function applySetTakeover(
  state: PolicyState,
  desired: boolean,
): Partial<PolicyState> {
  if (desired) {
    return { takeover: true };
  }
  return {
    takeover: false,
    recentDenials: state.recentDenials.filter(
      (d) => d.reason !== 'human_assist_active',
    ),
  };
}

// The Permission mode (ADR-0038). Human-only by construction: the operation
// exists on the side-panel → service-worker channel, which is gated on the
// sender being an extension page, and no MCP tool or command can name it.
//
// A no-op patch when the mode is already what is stored keeps the write off
// storage entirely, so clicking the selected option does not churn the
// policy state (and with it every chrome.storage.onChanged listener).
//
// The mode is re-checked here rather than trusted from the message body: the
// op arrives as `request.op as PolicyOp`, an unchecked assertion on data that
// crossed a process boundary, and isPermissionMode is the same guard the read
// path applies. Both directions fail the same way now — the write rejects,
// the read resolves an unrecognized value to strict — so an unknown mode can
// never widen what runs silent, which is exactly what policy.ts's own comment
// says an omitted field must never do.
export function applySetPermissionMode(
  state: PolicyState,
  mode: PermissionMode,
): Partial<PolicyState> | null {
  if (mode !== 'strict' && mode !== 'standard' && mode !== 'relaxed') {
    throw new Error(`permission mode is not recognized: ${String(mode)}`);
  }
  if (state.permissionMode === mode) return null;
  return { permissionMode: mode };
}

export function applySetPairingToken(
  _state: PolicyState,
  token: string,
): Partial<PolicyState> {
  return { pairingToken: token };
}

/**
 * The single reducer the service worker applies for every `policy_op`
 * message. Exhaustive over PolicyOp, so adding an operation without
 * implementing it is a compile error rather than a silently ignored click.
 */
export function applyPolicyOp(
  state: PolicyState,
  request: PolicyOp,
): Partial<PolicyState> | null {
  switch (request.op) {
    case 'denial_action':
      return applyDenialAction(state, request.action, request.targetKey);
    case 'remove_origin':
      return applyRemoveOrigin(state, request.kind, request.origin);
    case 'revoke_grant':
      return applyRevokeGrant(state, request.origin, request.level);
    case 'add_grant':
      return applyAddGrant(state, request.origin, request.level, request.scope);
    case 'revoke_stance':
      return applyRevokeStance(
        state,
        request.origin,
        request.command,
        request.capability,
      );
    case 'add_block':
      return applyAddBlock(state, request.entry);
    case 'remove_block':
      return applyRemoveBlock(state, request.entry);
    case 'remove_download':
      return applyRemoveDownload(state, request.id);
    case 'set_takeover':
      return applySetTakeover(state, request.desired);
    case 'set_permission_mode':
      return applySetPermissionMode(state, request.mode);
    case 'set_pairing_token':
      return applySetPairingToken(state, request.token);
  }
}
