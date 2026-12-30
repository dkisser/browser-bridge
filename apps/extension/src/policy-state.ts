// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Policy state: the extension's persisted policy data (ADR-0006..0009).
// Single chrome.storage.local key, deep-merged over defaults so older or
// partial stored objects still yield a complete PolicyState.

import type {
  CommandType,
  Denial,
  Grant,
  GrantCapability,
  OriginGrant,
  OriginGrantScope,
  PermissionMode,
  PolicyDecision,
} from '@browser-bridge/shared';
import { denialKey, isOriginRequestReason } from '@browser-bridge/shared';

export interface PendingDownload {
  id: number;
  filename: string;
  url: string;
}

// What one Dismissed stance covers (ADR-0072): the command whose card was
// closed and the capability it was asking about. Stored under the origin, so
// the key is (origin, command, capability) — deliberately no Permission mode:
// "not right now" is not a statement about a threshold. Closing the submit
// card on `type` is not a statement about a password field on the same
// command, hence the capability.
export interface DismissedStance {
  command: CommandType;
  capability: GrantCapability;
}

export interface PolicyState {
  // Origins the human approved for the agent, held as a Read grant and a
  // Write grant with independent session/always scopes (ADR-0070), and ones
  // they denied (one refusal slot, not level-scoped).
  origins: Record<string, OriginGrant>;
  deniedOrigins: Record<string, 'always' | 'session'>;
  // Dismissed stances (ADR-0072): the human closed an approval card without
  // answering it. Keyed by origin, holding one entry per (command,
  // capability) the human has closed there — a list, not a slot, because the
  // human closes `click` and later `type` and neither decision retires the
  // other. No Permission mode in the entry: a retry under a stance is denied
  // without raising a card in any mode, and a new browser session ends them
  // all. Not a denial: the origin stays grantable.
  //
  // The field name predates ADR-0072 (ADR-0040 called these ignored origin
  // requests); it is kept so stored profiles migrate in place. No cap, unlike
  // recentDenials, and deliberately: that list is a UI feed, where this one
  // only grows when a human acts, and everything is cleared at the next
  // startup.
  ignoredOrigins: Record<string, DismissedStance[]>;
  // One-shot approvals granted from the side panel (expiring).
  grants: Grant[];
  // Human assist: while true, the browser is under user control and all
  // commands are rejected.
  takeover: boolean;
  // Tabs created by the agent via tab:new — closable without approval.
  agentTabs: number[];
  // Pairing token for the bridge WebSocket upgrade.
  pairingToken: string | null;
  // Recent denials, surfaced as approval cards in the side panel.
  recentDenials: Denial[];
  // User blocklist entries on top of the built-in list.
  blockedOrigins: string[];
  // Downloads paused by the policy gate, awaiting human resume/cancel.
  pendingDownloads: PendingDownload[];
  // Whether `chrome.tabGroups` is callable right now (ADR-0014). Chrome
  // revokes the permission silently on extension update if the user
  // declines the new prompt — the API then rejects every call. Defaults to
  // true; flipped to false on the first rejection and restored on the
  // next success. updateBadge() reads this to render a '!' indicator so
  // the user has a visible signal that grouping is disabled, instead of
  // having to open the service-worker DevTools console.
  agentGroupAvailable: boolean;
  // The human's Permission mode (ADR-0038): 'strict' | 'standard' | 'relaxed'.
  // Moves the threshold at which a command must clear the Working scope
  // before running silent; it never moves the boundary.
  permissionMode: PermissionMode;
}

const STORAGE_KEY = 'policyState';
const MAX_RECENT_DENIALS = 20;

// Default resolution when the stored state carries no mode yet (ADR-0038).
// An upgrade lands on 'standard' — the mode closest to what the user
// already had, minus the read prompts: content reads go silent, writes keep
// asking. A fresh install gets 'strict', which reproduces the pre-ADR-0038
// behavior exactly (reads and writes both origin-gated), so a first run is
// never the run where something new is already relaxed. The resolved value
// is persisted (see persistPermissionModeOnce) so neither default is a
// moving target once a profile has one.
const FRESH_INSTALL_PERMISSION_MODE: PermissionMode = 'strict';
const UPGRADE_PERMISSION_MODE: PermissionMode = 'standard';

function isPermissionMode(value: unknown): value is PermissionMode {
  return value === 'strict' || value === 'standard' || value === 'relaxed';
}

// A stored value wins outright. Absent it, `undefined` is a fresh install
// and an object without the key is a profile that predates the mode — the
// upgrade case. A key holding an unrecognized value (or a stored value that
// is not an object at all) is corruption: fail safe to strict rather than
// widening what runs silent.
function resolvePermissionMode(stored: unknown): PermissionMode {
  if (isPlainObject(stored)) {
    if (isPermissionMode(stored.permissionMode)) {
      return stored.permissionMode;
    }
    return 'permissionMode' in stored
      ? FRESH_INSTALL_PERMISSION_MODE
      : UPGRADE_PERMISSION_MODE;
  }
  return FRESH_INSTALL_PERMISSION_MODE;
}

const DEFAULT_STATE: PolicyState = {
  origins: {},
  deniedOrigins: {},
  ignoredOrigins: {},
  grants: [],
  takeover: false,
  agentTabs: [],
  pairingToken: null,
  recentDenials: [],
  blockedOrigins: [],
  pendingDownloads: [],
  agentGroupAvailable: true,
  permissionMode: FRESH_INSTALL_PERMISSION_MODE,
};

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function mergeDeep<T>(defaults: T, stored: unknown): T {
  if (isPlainObject(defaults) && isPlainObject(stored)) {
    const merged: Record<string, unknown> = { ...defaults };
    for (const [key, value] of Object.entries(stored)) {
      merged[key] = key in defaults ? mergeDeep(defaults[key], value) : value;
    }
    return merged as T;
  }
  return (stored === undefined ? defaults : stored) as T;
}

function isScope(value: unknown): value is OriginGrantScope {
  return value === 'always' || value === 'session';
}

const GRANT_CAPABILITIES: readonly GrantCapability[] = [
  'origin',
  'submit',
  'sensitive-field',
  'screenshot',
  'tab-close',
];

function isGrantCapability(value: unknown): value is GrantCapability {
  return (GRANT_CAPABILITIES as readonly unknown[]).includes(value);
}

// A stored stance must carry a command and a capability. An ADR-0040 profile
// stored `{ command, mode }` with no capability: the old code only recorded a
// stance for origin requests, so capability 'origin' is the faithful migration
// and the mode is simply dropped (ADR-0072 no longer keys on it). Duplicates
// collapse to one entry — the key is now (origin, command, capability).
function normalizeStances(value: unknown): DismissedStance[] {
  if (!Array.isArray(value)) return [];
  const seen = new Set<string>();
  const stances: DismissedStance[] = [];
  for (const entry of value) {
    if (!isPlainObject(entry) || typeof entry.command !== 'string') continue;
    const capability = isGrantCapability(entry.capability)
      ? entry.capability
      : 'origin';
    const command = entry.command as CommandType;
    const key = `${command}|${capability}`;
    if (seen.has(key)) continue;
    seen.add(key);
    stances.push({ command, capability });
  }
  return stances;
}

// A pre-ADR-0070 entry was one slot ('always' | 'session'); it migrates to
// read+write at the same scope so an upgrade neither revokes nor widens any
// approval the human already gave. A two-level entry is kept as stored, with
// unrecognized values dropped rather than trusted.
function normalizeOriginGrant(value: unknown): OriginGrant | null {
  if (isScope(value)) {
    return { read: value, write: value };
  }
  if (!isPlainObject(value)) return null;
  const grant: OriginGrant = {};
  if (isScope(value.read)) grant.read = value.read;
  if (isScope(value.write)) grant.write = value.write;
  return grant.read !== undefined || grant.write !== undefined ? grant : null;
}

// Public form of mergeDeep over the policy-state defaults. Lets the
// chrome.storage listener use the new value it already received instead
// of issuing a redundant chrome.storage.local.get + merge.
//
// The mode is resolved from the raw stored value rather than taken from the
// merged result: mergeDeep can only supply the single default in
// DEFAULT_STATE, and the two cases it has to cover (fresh install → strict,
// upgrade → standard) are not the same answer.
//
// Anything that is not a plain object — `null` above all — is normalized to
// the defaults rather than spread. mergeDeep returns a non-object stored
// value unchanged, so spreading one yields an object whose every other field
// is `undefined` while still looking like a complete PolicyState; the first
// property access (applyPolicyGate reads `deniedOrigins[origin]`) then throws
// a TypeError instead of applying the defaults the caller expects. A missing
// key and a null value both mean "no state yet".
export function normalizePolicyState(stored: unknown): PolicyState {
  const merged = isPlainObject(stored)
    ? mergeDeep(DEFAULT_STATE, stored)
    : DEFAULT_STATE;
  const origins: Record<string, OriginGrant> = {};
  const storedOrigins = isPlainObject(merged.origins) ? merged.origins : {};
  for (const [origin, value] of Object.entries(storedOrigins)) {
    const grant = normalizeOriginGrant(value);
    if (grant !== null) origins[origin] = grant;
  }
  const ignoredOrigins: Record<string, DismissedStance[]> = {};
  const storedStances = isPlainObject(merged.ignoredOrigins)
    ? merged.ignoredOrigins
    : {};
  for (const [origin, value] of Object.entries(storedStances)) {
    const stances = normalizeStances(value);
    if (stances.length > 0) ignoredOrigins[origin] = stances;
  }
  return {
    ...merged,
    origins,
    ignoredOrigins,
    permissionMode: resolvePermissionMode(stored),
  };
}

// In-memory mirror of the single chrome.storage.local policy key. The service
// worker is the only writer (policy_op routes every UI mutation through its
// queue), so the cached value is authoritative inside this context; an
// external change (storage.onChanged) invalidates it. Without this every
// command paid a chrome.storage.local.get in the policy gate — and each batch
// member paid another.
let cachedPolicyState: PolicyState | null = null;

// invalidatePolicyCache drops the mirror so the next read comes from storage.
// Called by the SW's storage.onChanged listener (another context may have
// cleared or changed the key) and by tests that mutate their storage stub.
export function invalidatePolicyCache(): void {
  cachedPolicyState = null;
}

// Every context that imports this module has its own cached copy (the side
// panel calls updateBadge → getPolicyState too), so the invalidation has to
// live here rather than in the service worker: chrome.storage.onChanged fires
// in every extension context whenever the policy key changes, including the
// one that wrote it.
const storageOnChanged = (globalThis as { chrome?: typeof chrome }).chrome
  ?.storage?.onChanged;
if (storageOnChanged !== undefined) {
  storageOnChanged.addListener((changes, area) => {
    if (area === 'local' && changes.policyState !== undefined) {
      invalidatePolicyCache();
    }
  });
}

export async function getPolicyState(): Promise<PolicyState> {
  if (cachedPolicyState !== null) return cachedPolicyState;
  const result = await chrome.storage.local.get(STORAGE_KEY);
  const state = normalizePolicyState(result[STORAGE_KEY]);
  cachedPolicyState = state;
  return state;
}

// Writes the resolved mode back once, so a profile's answer stops depending
// on whether some later write happens to carry the whole state object.
//
// The early read is only a fast path: it skips the write entirely once a
// mode is stored, which is every startup after the first. The write itself
// goes through updatePolicyState and takes its value from the state read
// inside that queue, so a mode another writer stored in the meantime is the
// one that survives rather than a default computed from a stale read.
export async function persistPermissionModeOnce(): Promise<void> {
  const result = await chrome.storage.local.get(STORAGE_KEY);
  if (
    isPlainObject(result[STORAGE_KEY]) &&
    isPermissionMode(result[STORAGE_KEY].permissionMode)
  ) {
    return;
  }
  await updatePolicyState((state) => ({
    permissionMode: state.permissionMode,
  }));
}

// chrome.storage has no transactions, so read-modify-write cycles (grant
// claims, denial recording, agent-tab bookkeeping) are serialized here.
// Without this, two commands processed concurrently could both pass the
// policy check against the same grants and overwrite each other's fields.
// claimGrants below is what makes two concurrent matches of one grant safe:
// only the command that removes it proceeds.
let writeQueue: Promise<unknown> = Promise.resolve();

function enqueue<T>(task: () => Promise<T>): Promise<T> {
  const run = writeQueue.then(task, task);
  writeQueue = run.catch(() => {
    // Keep the queue alive even when a task rejects.
  });
  return run;
}

export async function setPolicyState(
  patch: Partial<PolicyState>,
): Promise<void> {
  await updatePolicyState(() => patch);
}

// Read-modify-write with fresh state: `update` sees the latest stored state
// and its patch is merged and persisted in the same serialized step.
export async function updatePolicyState(
  update: (state: PolicyState) => Partial<PolicyState> | null,
): Promise<PolicyState> {
  return enqueue(async () => {
    const current = await getPolicyState();
    const patch = update(current);
    if (patch === null) return current;
    const next = { ...current, ...patch };
    await chrome.storage.local.set({ [STORAGE_KEY]: next });
    cachedPolicyState = next;
    return next;
  });
}

// The policy decision is evaluated against fresh state inside the serialized
// queue. It no longer consumes anything: consumption moved to the command's
// success path (ADR-0073), where a grant matched by two concurrent commands
// is claimed by the one that actually executes.
export async function decideWithState(
  evaluate: (state: PolicyState) => PolicyDecision,
): Promise<{ decision: PolicyDecision; state: PolicyState }> {
  return enqueue(async () => {
    const state = await getPolicyState();
    return { decision: evaluate(state), state };
  });
}

// Claim matched one-shot grants before the command runs, atomically through
// the write queue. Two concurrent commands can match the same grant at the
// gate now that the gate does not consume it; only the one that removes it
// here proceeds. The caller puts the grants back with releaseGrants when the
// command is refused at the execution point or fails on its own, so the
// human's approval survives for the retry until it succeeds or expires.
export async function claimGrants(toClaim: Grant[]): Promise<boolean> {
  if (toClaim.length === 0) return true;
  let claimed = false;
  await updatePolicyState((state) => {
    const now = Date.now();
    const remaining = [...state.grants];
    for (const target of toClaim) {
      const index = remaining.findIndex(
        (held) =>
          held.capability === target.capability &&
          held.origin === target.origin &&
          held.tabId === target.tabId &&
          held.expiresAt === target.expiresAt &&
          held.expiresAt > now,
      );
      if (index === -1) return null;
      remaining.splice(index, 1);
    }
    claimed = true;
    return { grants: remaining };
  });
  return claimed;
}

// Restore the grants a failed command claimed. Only still-valid ones come
// back: a grant that expired while the command ran has stopped being an
// approval. Appending keeps duplicate approvals distinct.
export async function releaseGrants(grants: Grant[]): Promise<void> {
  const live = grants.filter((grant) => grant.expiresAt > Date.now());
  if (live.length === 0) return;
  await updatePolicyState((state) => ({
    grants: [...state.grants, ...live],
  }));
}

// Stable per-denial key. Canonical implementation lives in
// @browser-bridge/shared (re-exported below for backward compatibility);
// the local definition was removed when the helper moved out of the
// storage layer.
export { denialKey };

// Denials that are the user's own kill switch firing are not recorded.
//
// A recentDenials entry is an approval request: the side panel renders it as
// a card with action buttons, and the badge counts it as something waiting on
// the user. A `human_assist_active` denial is none of that — the user
// deliberately took the browser, and every command the agent then tried was
// refused exactly as intended. Recording them meant the agent's retries
// walked the list up to its cap while the user did nothing and had nothing to
// dismiss, and then, once they released the browser, the panel and the badge
// went on reporting refusals in terms that still said the human was in
// control. Nothing ever cleared them: recordDenial only ever prepends.
//
// The refusal itself is unchanged and still reaches the caller as a
// human_assist_active denial — the agent is told to stop, in as much detail
// as before. What is dropped is the claim that the user has a decision to
// make about it.
export async function recordDenial(denial: Denial): Promise<void> {
  if (denial.reason === 'human_assist_active') return;
  // A retry under a Dismissed stance raises no card (ADR-0072), the same
  // treatment human_assist_active gets and for the same reason: there is no
  // decision waiting on the human. Dropping it here also keeps the badge
  // honest — updateBadge counts recentDenials, so nothing is added.
  if (denial.reason === 'request_dismissed') return;
  // A legacy ADR-0040 dismissed-origin card (origin_ignored) and the
  // origin_not_approved card for the same request are one outstanding request
  // for one (origin, command); denialKey includes the reason, so keying on it
  // alone would stack two cards. The newest wins either way.
  const sameRequest = (other: Denial): boolean =>
    denialKey(other) === denialKey(denial) ||
    (other.origin !== undefined &&
      other.origin === denial.origin &&
      other.command === denial.command &&
      isOriginRequestReason(other.reason) &&
      isOriginRequestReason(denial.reason));
  await updatePolicyState((state) => ({
    recentDenials: [
      denial,
      ...state.recentDenials.filter((d) => !sameRequest(d)),
    ].slice(0, MAX_RECENT_DENIALS),
  }));
}

// Session-scoped approvals expire with the browser session: drop every
// 'session'-valued origin entry plus all one-shot grants, agent tabs, and
// paused downloads.
//
// Dismissed stances (ADR-0072) go too, and unlike the maps above they are not
// filtered by a scope value — every stance is session-scoped by definition,
// because "not right now" is anchored to this session and carrying one across
// a restart would harden it into a standing refusal that no card is showing.
export async function clearSessionScoped(): Promise<void> {
  await updatePolicyState((state) => {
    const keepAlways = (
      map: Record<string, 'always' | 'session'>,
    ): Record<string, 'always' | 'session'> =>
      Object.fromEntries(
        Object.entries(map).filter(([, scope]) => scope !== 'session'),
      );
    const keepAlwaysGrants = (
      map: Record<string, OriginGrant>,
    ): Record<string, OriginGrant> => {
      const kept: Record<string, OriginGrant> = {};
      for (const [origin, grant] of Object.entries(map)) {
        const next: OriginGrant = {};
        if (grant.read === 'always') next.read = 'always';
        if (grant.write === 'always') next.write = 'always';
        if (next.read !== undefined || next.write !== undefined) {
          kept[origin] = next;
        }
      }
      return kept;
    };
    return {
      origins: keepAlwaysGrants(state.origins),
      deniedOrigins: keepAlways(state.deniedOrigins),
      // A dismissal is "not right now" (ADR-0072), and "now" is the browser
      // session — carrying it across a restart would quietly harden it into
      // a standing refusal that no card is showing any more.
      ignoredOrigins: {},
      grants: [],
      agentTabs: [],
      pendingDownloads: [],
    };
  });
}

export async function updateBadge(): Promise<void> {
  const state = await getPolicyState();
  const count = state.recentDenials.length + state.pendingDownloads.length;
  if (!state.agentGroupAvailable) {
    // Permissions revoked (typically Chrome's post-update prompt the user
    // dismissed). Prefix the denial count with '!' and tint the badge red
    // so the disabled-feature signal survives on top of any denial counts;
    // setBadgeBackgroundColor is sticky, so we also have to restore the
    // default blue when grouping comes back.
    await chrome.action.setBadgeBackgroundColor({ color: '#d93025' });
    await chrome.action.setBadgeText({
      text: count > 0 ? `!${String(count)}` : '!',
    });
    await chrome.action.setTitle({
      title:
        'Browser Bridge — agent tab group permission denied (grouping disabled; see chrome://extensions)',
    });
  } else {
    await chrome.action.setBadgeBackgroundColor({ color: '#1a73e8' });
    await chrome.action.setBadgeText({
      text: count > 0 ? String(count) : '',
    });
    await chrome.action.setTitle({ title: 'Browser Bridge' });
  }
}

// Module-local mirror of PolicyState.agentGroupAvailable, populated lazily
// from chrome.storage on first use and refreshed whenever the persisted
// value differs from a setter call. Without this mirror,
// setAgentGroupAvailability(true) on every successful chrome.tabGroups.query
// would pay a chrome.storage.local.get + equality check on the hot path.
// First call after SW start reads from storage (so SW restarts pick up a
// previously-recorded permission denial); subsequent calls resolve purely
// from memory until the value actually changes.
let agentGroupAvailableCache: boolean | null = null;

async function loadAgentGroupAvailableCache(): Promise<boolean> {
  if (agentGroupAvailableCache !== null) return agentGroupAvailableCache;
  const state = await getPolicyState();
  agentGroupAvailableCache = state.agentGroupAvailable;
  return agentGroupAvailableCache;
}

// Flip the agentGroupAvailable bit and refresh the badge. No-ops when the
// value is already in the desired state — avoids a write+badge churn on
// every chrome.tabGroups.query call when the permission is healthy.
export async function setAgentGroupAvailability(
  available: boolean,
  error?: unknown,
): Promise<void> {
  if (!available && error !== undefined) {
    console.error(
      'browser-bridge: chrome.tabGroups unavailable (agent grouping disabled)',
      error,
    );
  }
  const cached = await loadAgentGroupAvailableCache();
  if (cached === available) return;
  agentGroupAvailableCache = available;
  await updatePolicyState((fresh) => ({
    ...fresh,
    agentGroupAvailable: available,
  }));
  await updateBadge();
}
