// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { commandsAtSafety, commandsWhere } from './commands';
import type { CommandType } from './types';

// The human's three-way supervision switch (ADR-0038). It moves the threshold
// at which commands must clear the Working scope; it never moves the boundary
// — deny, the blocklist, protected origins, unknown commands and Takeover hold
// in every mode.
export type PermissionMode = 'strict' | 'standard' | 'relaxed';

// How long one level of an Origin grant lasts (ADR-0070). Session-scoped
// levels expire at the next browser startup in the extension's storage layer;
// the policy core treats both as granted while they are present.
export type OriginGrantScope = 'session' | 'always';

// An Origin grant: a human's standing permission for one origin, held as two
// independent levels — a Read grant and a Write grant (ADR-0070). A level
// that is absent has not been answered.
export interface OriginGrant {
  read?: OriginGrantScope;
  write?: OriginGrantScope;
}

// Fail-safe default: a caller that does not pass a mode gets today's behavior
// (reads and writes both gated), so omitting it can only hold more back.
const DEFAULT_PERMISSION_MODE: PermissionMode = 'strict';

export type DenyReason =
  | 'human_assist_active'
  | 'origin_not_approved'
  // Legacy: an origin request the human closed under ADR-0040. Kept so cards
  // persisted before ADR-0072 (which unified every dismissal into a stance and
  // stopped raising a card for it) still render and read. The gate no longer
  // produces it.
  | 'origin_ignored'
  // A retry under a Dismissed stance (ADR-0072): the human saw this request
  // on any card and closed it without answering. Distinct from
  // origin_not_approved (no answer yet), origin_ignored (the retired
  // ADR-0040 origin-only reason) and origin_denied (a refusal): it raises no
  // card and lasts for the browser session.
  | 'request_dismissed'
  | 'origin_denied'
  | 'origin_blocked'
  | 'action_out_of_scope'
  | 'approval_required'
  | 'unknown_command';

export type GrantCapability =
  | 'origin'
  | 'submit'
  | 'sensitive-field'
  | 'screenshot'
  | 'tab-close';

export interface Grant {
  capability: GrantCapability;
  origin?: string;
  tabId?: number;
  expiresAt: number;
  singleUse: boolean;
}

/**
 * Whether this reason is a request the human can answer about an origin —
 * the two reasons that offer the origin card's five answers (ADR-0070).
 * Since ADR-0072 every actionable card records a Dismissed stance, not only
 * origin requests, so this no longer gates stance recording; it still names
 * the origin-request answer set and the origin close affordance.
 *
 * One predicate rather than the set spelled out at each of its call sites.
 * The sites are: the close affordance deciding whether to render, the button
 * set deciding which answers to offer, and the denial dedupe deciding what
 * counts as the same outstanding request. They spelled it out separately once,
 * and the first implementation of this feature passed an eleven-test suite
 * while three of them disagreed — a new origin-scoped reason would now have
 * to be added to each and each has its own tests, so a miss stays green.
 * Adding a reason here is the single edit that reaches all of them.
 */
export function isOriginRequestReason(reason: DenyReason): boolean {
  return reason === 'origin_not_approved' || reason === 'origin_ignored';
}

export interface Denial {
  reason: DenyReason;
  command: CommandType;
  origin?: string;
  // The permission mode the decision was made under, resolved to a concrete
  // value. Set by evaluatePolicy for every denial it produces. A dismissal
  // deliberately does not key on it (ADR-0072); the field stays on the wire.
  mode?: PermissionMode;
  capability?: GrantCapability;
  detail?: string;
}

export type PolicyDecision =
  | { allow: true; consume?: Grant[] }
  | { allow: false; denial: Denial };

export interface PolicyContext {
  takeover: boolean;
  // Omitted means 'strict' — the mode that gates both reads and writes. The
  // extension always passes a concrete mode; the default exists so an omitted
  // field can never quietly widen what runs silent.
  permissionMode?: PermissionMode;
  // Origin of the target URL (navigate/tab:new) or of the tab the command
  // would act on. null means a protected or non-http(s) context — such
  // commands are hard-denied with 'origin_blocked', no approval path.
  origin: string | null;
  // True for a `tab:new` that carries no url: the command opens a blank tab
  // and there is no navigation target to gate, so the origin_blocked rule
  // below must not apply. This is deliberately distinct from "a url was
  // supplied but parses to a non-http(s) origin" (file://, data:, about:),
  // which stays hard-denied — a caller that named a target still gets the
  // protected-context check.
  blankNewTab?: boolean;
  // An explicit refusal. A standing approval is no longer a single slot — it
  // lives in originGrant as two levels (ADR-0070).
  originState?: 'denied';
  // The origin's standing read/write grant levels (ADR-0070). A granted level
  // runs silent in every Permission mode; the mode decides only whether an
  // unanswered level asks.
  originGrant?: OriginGrant;
  // The capabilities of this origin+command that carry a Dismissed stance
  // (ADR-0072). Whether one exists is the caller's to look up: it owns the
  // stored key `(origin, command, capability)` and is the only context that
  // can read it. The core takes the matched capabilities so the rule for what
  // a dismissal *means* stays here, and each gate branch checks only its own
  // capability — closing a submit card says nothing about a password field.
  dismissedCapabilities?: GrantCapability[];
  blocklistHit?: boolean;
  // Whether the target tab was opened by the agent itself (ADR-0071 for
  // screenshot, and the tab:close binding).
  isAgentTab?: boolean;
  sensitiveField?: boolean;
  submit?: boolean;
  tabId?: number;
  grants?: Grant[];
  now?: number;
}

// Per-command classification comes from the single manifest in commands.ts
// (backed by commands.json, which the Go contract test also reads). The old
// hand-maintained arrays here and in the extension drifted by construction;
// this keeps one owner while preserving the same named sets below.

// Browser-level reads; these need no origin lookup before evaluation. Derived
// into isReadOnlyCommand below.
const READONLY_COMMANDS_ARR = commandsWhere((meta) => meta.readonly);

// Commands that act on or read page content; denied outright in protected
// contexts and on blocklist hits, before any other rule, in every mode.
const PAGE_CONTEXT_COMMANDS_ARR = commandsWhere((meta) => meta.pageContext);

// Safety levels (ADR-0038). The Permission mode decides which of these must
// clear the Working scope before running silent; it does not decide whether
// they are safe. packages/shared/tests/commands.test.ts pins that every
// CommandType is classified exactly once in the manifest.

// Browser state and passive waits. Never gated in any mode: they reveal
// nothing the human has not already put on screen, and holding them would
// mean the agent cannot even read the tab list while a gate is pending.
//
// wait:element is here by decision (ADR-0038), and the argument for it is
// narrower than "it returns a boolean, never content" — that claim does not
// hold, because the selector is agent-chosen and found/not-found discloses
// content one bit at a time. What it actually gets is that it is a *passive
// wait*, needed to drive the reads that do ask: gating it would mean a read
// command had to be approved twice before it could even see the page. The
// cost is that an approved-origin gate no longer applies to an existence
// probe, so it is called out in the CHANGELOG rather than left implicit.
const OBSERVER_COMMANDS_ARR = commandsAtSafety('observer');

// Reaching a new origin or carrying page content out of one. `tab:new` with a
// url classifies here rather than as observer: renaming `navigate` must not
// walk around the gate. (A url-less `tab:new` is an observer in effect — see
// the blankNewTab branch, which allows it before this classification is read.)
const READ_COMMANDS_ARR = commandsAtSafety('read');

// Acting on page elements. Changes what the page holds but is confined to it.
const WRITE_COMMANDS_ARR = commandsAtSafety('write');

// Sensitive commands (manifest safety: "sensitive") are safe or dangerous by
// context rather than by label (ADR-0007's evidence): whose tab, whose origin,
// whether the keystroke submits. They keep their own binding rules in every
// mode, and `type` reaches that level through its submit / sensitive-field
// flags rather than by sitting in an array — which is why this level has no
// Set here: no decision below consults one.

const READONLY_COMMANDS = new Set<CommandType>(READONLY_COMMANDS_ARR);
const PAGE_CONTEXT_COMMANDS = new Set<CommandType>(PAGE_CONTEXT_COMMANDS_ARR);
const OBSERVER_COMMANDS = new Set<CommandType>(OBSERVER_COMMANDS_ARR);
const READ_COMMANDS = new Set<CommandType>(READ_COMMANDS_ARR);
const WRITE_COMMANDS = new Set<CommandType>(WRITE_COMMANDS_ARR);

// An explicit human denial is a boundary, not a threshold, so it holds in
// every mode. wait:element is in this rail despite being an observer: a denied
// origin must not become reachable just because the mode stopped asking.
// screenshot joins it too (ADR-0071): a denial must not be bypassed through a
// one-shot approval.
const DENIED_ORIGIN_RAIL = new Set<CommandType>([
  ...READ_COMMANDS_ARR,
  ...WRITE_COMMANDS_ARR,
  'wait:element',
  'screenshot',
]);

// Which levels the current mode holds for an origin approval. Reads and writes
// move independently; observer never gates and sensitive never does here (its
// branches ask on their own terms).
function originApprovalGated(
  command: CommandType,
  mode: PermissionMode,
): boolean {
  if (READ_COMMANDS.has(command)) return mode === 'strict';
  if (WRITE_COMMANDS.has(command)) return mode !== 'relaxed';
  return false;
}

// The grant level a command belongs to (ADR-0070): the read level is the
// manifest's *read* safety class, the write level its *write* class. Anything
// else (observer, sensitive) has no standing level of its own.
function originGrantLevel(command: CommandType): 'read' | 'write' | null {
  if (READ_COMMANDS.has(command)) return 'read';
  if (WRITE_COMMANDS.has(command)) return 'write';
  return null;
}

function originLevelGranted(
  ctx: PolicyContext,
  level: 'read' | 'write',
): boolean {
  return ctx.originGrant?.[level] !== undefined;
}

function dismissed(ctx: PolicyContext, capability: GrantCapability): boolean {
  return ctx.dismissedCapabilities?.includes(capability) === true;
}

/**
 * Reports a command that needs no origin lookup before it can be evaluated —
 * it reads browser-level state rather than acting on a page.
 *
 * The extension uses this only to skip the chrome.tabs lookups, never to skip
 * evaluatePolicy: every command still passes through the policy core so the
 * takeover gate applies. It used to keep its own copy of the list, and that
 * second list — not the policy — decided which commands bypassed the gate
 * entirely, which is how Takeover ended up bypassed for tab:list / pageinfo.
 * Deriving it from READONLY_COMMANDS_ARR keeps the two from diverging.
 */
export function isReadOnlyCommand(command: CommandType): boolean {
  return READONLY_COMMANDS.has(command);
}

function denial(
  command: CommandType,
  reason: DenyReason,
  ctx: Pick<PolicyContext, 'origin' | 'permissionMode'>,
  capability?: GrantCapability,
  detail?: string,
): PolicyDecision {
  return {
    allow: false,
    denial: {
      reason,
      command,
      // The mode this decision was made under (ADR-0040). A dismissal is keyed
      // on the mode it was made in, and the human may change mode between the
      // request being raised and the card being closed — so the stance has to
      // carry the mode the *request* was made under, which is not knowable
      // later. Optional only so hand-built denials stay convenient; every one
      // produced by evaluatePolicy carries it.
      mode: ctx.permissionMode ?? DEFAULT_PERMISSION_MODE,
      ...(ctx.origin !== null ? { origin: ctx.origin } : {}),
      ...(capability !== undefined ? { capability } : {}),
      ...(detail !== undefined ? { detail } : {}),
    },
  };
}

function findGrant(
  ctx: PolicyContext,
  now: number,
  capability: GrantCapability,
): Grant | undefined {
  return ctx.grants?.find(
    (grant) =>
      grant.capability === capability &&
      grant.expiresAt > now &&
      (grant.origin === undefined || grant.origin === ctx.origin) &&
      (grant.tabId === undefined || grant.tabId === ctx.tabId),
  );
}

export function originOf(url: string | null | undefined): string | null {
  if (!url) return null;
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'https:' || parsed.protocol === 'http:'
      ? parsed.origin
      : null;
  } catch {
    return null;
  }
}

// takeoverDenied is the denial Takeover produces, or null when it is off.
//
// Split out of evaluatePolicy so a caller re-checking Takeover at an execution
// point asks the gate's own question instead of reading `state.takeover` and
// hand-rolling a second verdict next to it. A re-check that reimplemented the
// rule would be free to drift from it, and the drift would be a security
// control quietly disagreeing with itself.
//
// Note what this deliberately does not do: it takes the state read from
// whatever queue the caller is in. Reading fresh state is the caller's half —
// this is only the rule.
export function takeoverDenied(
  command: CommandType,
  takeover: boolean,
  // permissionMode is in the Pick for the mode stamped on the denial (F5):
  // omitting it type-checks because the field is optional, and then every
  // Takeover refusal falls back to DEFAULT_PERMISSION_MODE — so a profile in
  // relaxed reported 'strict' on the wire, which is the one value the new
  // field is guaranteed to get wrong.
  ctx: Pick<PolicyContext, 'origin' | 'permissionMode'>,
): PolicyDecision | null {
  if (!takeover) return null;
  return denial(command, 'human_assist_active', ctx);
}

export function evaluatePolicy(
  command: CommandType,
  ctx: PolicyContext,
): PolicyDecision {
  const takeover = takeoverDenied(command, ctx.takeover, ctx);
  if (takeover) {
    return takeover;
  }

  // A url-less `tab:new` opens a blank tab: there is no navigation target, so
  // the protected-origin rule below has nothing to test. This branch must sit
  // *after* the takeover check — it is the reason the extension used to skip
  // evaluatePolicy entirely for this command, which left Takeover (the
  // human's kill switch) bypassed: a blank tab would keep appearing while the
  // user believed the agent was locked out.
  if (command === 'tab:new' && ctx.blankNewTab === true) {
    return { allow: true };
  }

  if (
    PAGE_CONTEXT_COMMANDS.has(command) &&
    (ctx.origin === null || ctx.blocklistHit === true)
  ) {
    return denial(
      command,
      'origin_blocked',
      ctx,
      undefined,
      ctx.blocklistHit === true
        ? 'origin is on the blocklist'
        : 'protected or non-http(s) URL',
    );
  }

  if (READONLY_COMMANDS.has(command)) {
    return { allow: true };
  }

  const now = ctx.now ?? Date.now();
  const mode = ctx.permissionMode ?? DEFAULT_PERMISSION_MODE;

  // An explicit denial outlives the mode: the switch moves which commands ask,
  // not which origins the human has closed off.
  if (ctx.originState === 'denied' && DENIED_ORIGIN_RAIL.has(command)) {
    return denial(command, 'origin_denied', ctx);
  }

  // Read and write commands other than `type`: a granted level runs silent in
  // every mode (ADR-0070); an unanswered-about level is gated only when the
  // current mode holds its safety level. A one-shot origin grant is the
  // fallback while it still exists (ADR-0073 removes it). `type` is excluded
  // — its origin gate is folded into its own branch so an origin grant cannot
  // short-circuit the submit / sensitive-field checks.
  if (
    command !== 'type' &&
    (READ_COMMANDS.has(command) || WRITE_COMMANDS.has(command))
  ) {
    const level = originGrantLevel(command);
    if (level !== null && originLevelGranted(ctx, level)) {
      return { allow: true };
    }
    if (originApprovalGated(command, mode)) {
      // Inside the gate, not before it: a mode that does not gate this
      // command has no request to have been declined, and reaching here in
      // relaxed would hold back a command the mode released.
      if (dismissed(ctx, 'origin')) {
        return denial(command, 'request_dismissed', ctx, 'origin');
      }
      const grant = findGrant(ctx, now, 'origin');
      if (grant) return { allow: true, consume: [grant] };
      return denial(command, 'origin_not_approved', ctx, 'origin');
    }
    return { allow: true };
  }

  if (command === 'type') {
    const consume: Grant[] = [];
    if (
      originApprovalGated(command, mode) &&
      !originLevelGranted(ctx, 'write')
    ) {
      // Same position as the read/write branch above, and for the same
      // reason: the origin comes first, so a dismissal is the answer the
      // agent gets before submit and sensitive-field ever come into it.
      if (dismissed(ctx, 'origin')) {
        return denial(command, 'request_dismissed', ctx, 'origin');
      }
      const originGrant = findGrant(ctx, now, 'origin');
      if (!originGrant) {
        return denial(command, 'origin_not_approved', ctx, 'origin');
      }
      consume.push(originGrant);
    }
    if (ctx.submit === true) {
      if (dismissed(ctx, 'submit')) {
        return denial(
          command,
          'request_dismissed',
          ctx,
          'submit',
          'form submission always requires approval',
        );
      }
      const grant = findGrant(ctx, now, 'submit');
      if (!grant) {
        return denial(
          command,
          'approval_required',
          ctx,
          'submit',
          'form submission always requires approval',
        );
      }
      consume.push(grant);
    }
    if (ctx.sensitiveField === true) {
      if (dismissed(ctx, 'sensitive-field')) {
        return denial(
          command,
          'request_dismissed',
          ctx,
          'sensitive-field',
          'password or credit-card fields always require approval',
        );
      }
      const grant = findGrant(ctx, now, 'sensitive-field');
      if (!grant) {
        return denial(
          command,
          'approval_required',
          ctx,
          'sensitive-field',
          'password or credit-card fields always require approval',
        );
      }
      consume.push(grant);
    }
    return { allow: true, ...(consume.length > 0 ? { consume } : {}) };
  }

  if (command === 'screenshot') {
    // ADR-0071: silent only when the target is an Agent tab and that tab's
    // origin carries a Read grant. Both conditions are required — a human tab
    // asks even on a read-granted origin, and an Agent tab on an origin with
    // no Read grant asks too. The extension selects the target before
    // capturing, so what is photographed is always the named tab.
    if (ctx.isAgentTab === true && originLevelGranted(ctx, 'read')) {
      return { allow: true };
    }
    if (dismissed(ctx, 'screenshot')) {
      return denial(
        command,
        'request_dismissed',
        ctx,
        'screenshot',
        'target tab is not an Agent tab or its origin has no Read grant',
      );
    }
    const grant = findGrant(ctx, now, 'screenshot');
    if (grant) return { allow: true, consume: [grant] };
    return denial(
      command,
      'action_out_of_scope',
      ctx,
      'screenshot',
      'target tab is not an Agent tab or its origin has no Read grant',
    );
  }

  if (command === 'tab:close') {
    if (ctx.isAgentTab === true) {
      return { allow: true };
    }
    if (dismissed(ctx, 'tab-close')) {
      return denial(
        command,
        'request_dismissed',
        ctx,
        'tab-close',
        'tab was not opened by the agent',
      );
    }
    const grant = findGrant(ctx, now, 'tab-close');
    if (grant) return { allow: true, consume: [grant] };
    return denial(
      command,
      'action_out_of_scope',
      ctx,
      'tab-close',
      'tab was not opened by the agent',
    );
  }

  // Observer commands are allowed on any http(s) origin once takeover and the
  // protected / blocklist checks above are cleared, in every mode.
  if (OBSERVER_COMMANDS.has(command)) {
    return { allow: true };
  }

  // Fail closed: anything that reached this point is not recognized by the
  // policy (a command from a newer client, or malformed wire data) — deny it
  // rather than letting it through by default.
  return denial(
    command,
    'unknown_command',
    ctx,
    undefined,
    'command is not recognized by the policy',
  );
}

export function humanDenialMessage(d: Denial): string {
  switch (d.reason) {
    case 'human_assist_active':
      return 'Human assist is active: the browser is under user control. Commands are rejected until takeover is released.';
    case 'origin_not_approved':
      return (
        `Origin not approved: ${d.origin ?? 'unknown'}. ` +
        'A human must approve this origin in the Browser Bridge side panel ' +
        '(click the Browser Bridge icon in the browser toolbar to open the panel; ' +
        'grant read or read+write access for this session or always), ' +
        'then the command can be retried. ' +
        'Do not bypass the gate with WebFetch or other tools — accessing this origin requires approval.'
      );
    case 'request_dismissed':
      // A dismissal, not a refusal: the human saw the request on any card and
      // closed it without answering. It is keyed on (origin, command,
      // capability) with no mode and lasts for the browser session. So the
      // text tells the agent to stop, and — because "not right now" is not
      // "never" — hands the decision back to the human instead of quietly
      // retiring the origin. The "go get it approved, then retry" half of the
      // unapproved text above would instruct the agent to do precisely what
      // the human closed.
      return (
        `Request dismissed for this session: ${d.command} on ${d.origin ?? 'unknown'}` +
        `${d.capability !== undefined ? ` (${d.capability})` : ''}. ` +
        'The human saw this request in the Browser Bridge side panel and did not approve it. ' +
        'Do not repeat this operation this session. ' +
        'If it blocks your task, say so and let the human decide — they can revoke the dismissal there. ' +
        'Do not bypass the gate with WebFetch or other tools — this origin still requires the human.'
      );
    case 'origin_ignored':
      // Legacy ADR-0040 text, kept for cards stored before ADR-0072.
      return (
        `Origin ignored by the human: ${d.origin ?? 'unknown'}. ` +
        'A human saw this request in the Browser Bridge side panel and closed it without answering. ' +
        'That means "not right now", not a refusal: the origin can still be approved there, and the ' +
        'dismissal ends with the browser session. ' +
        'Do not retry this command on this origin. If it blocks your task, say so and let the human decide. ' +
        'Do not bypass the gate with WebFetch or other tools — this origin still requires the human.'
      );
    case 'origin_denied':
      return (
        `Origin was denied by the user: ${d.origin ?? 'unknown'}. ` +
        'Only the user can reverse this: open the Browser Bridge side panel ' +
        '(click the Browser Bridge icon in the browser toolbar) and remove the denial, ' +
        'then retry. Do not bypass the gate with WebFetch or other tools.'
      );
    case 'origin_blocked':
      return `Blocked: ${d.origin ?? 'this target'} must not be accessed by the agent (${d.detail ?? 'blocked'}).`;
    case 'action_out_of_scope':
      return (
        `Out of the agent's working scope (${d.detail ?? d.capability ?? 'restricted action'}). ` +
        'A human must approve this action once in the Browser Bridge side panel ' +
        '(click the Browser Bridge icon in the browser toolbar), then the command can be retried.'
      );
    case 'approval_required':
      return (
        `Approval required: ${d.detail ?? 'this action always needs a one-time approval'}. ` +
        'A human must approve it once in the Browser Bridge side panel ' +
        '(click the Browser Bridge icon in the browser toolbar), then the command can be retried.'
      );
    case 'unknown_command':
      return `Command "${d.command}" is not recognized by the installed Browser Bridge policy. Update the extension and the local proxy to matching versions, then retry.`;
  }
}

// Stable per-denial key (reason|origin|command). Lives in the shared
// package so both the extension (React keys in ApprovalsPanel, target
// resolution in handleDenialAction) and any other consumer can reuse the
// same definition without each one inventing its own.
export function denialKey(denial: Denial): string {
  return `${denial.reason}|${denial.origin ?? ''}|${denial.command}`;
}
