// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Service-worker dispatch and policy-gate helpers: the bound content-script
// dispatcher, the per-command policy gate, and the execution-point Takeover
// re-check. Split out of background.ts so the executor and batch modules share
// one implementation without importing the listener/lifecycle module.

import {
  blocklistHit,
  type CommandType,
  evaluatePolicy,
  type Grant,
  isReadOnlyCommand,
  originOf,
  type PolicyContext,
  takeoverDenied,
} from '@browser-bridge/shared';
import { PolicyDeniedError } from './command-errors';
import {
  type ChromeLike,
  dispatchToContentScript as dispatchToContentScriptRaw,
} from './content-bridge';
import {
  decideWithState,
  type PolicyState,
  recordDenial,
  updateBadge,
} from './policy-state';

// Bind the testable dispatch helper to the live chrome global once so the
// service-worker hot path doesn't pay the lookup on every command.
const dispatchToContentScript = (
  tabId: number,
  message: Record<string, unknown>,
  beforeSend?: () => void | Promise<void>,
  options?: { skipEnsure?: boolean },
): Promise<unknown> =>
  dispatchToContentScriptRaw(
    globalThis.chrome as unknown as ChromeLike,
    tabId,
    message,
    beforeSend,
    options,
  );

// assertTakeoverUnchanged re-reads policy state and refuses to proceed if
// Takeover was engaged after applyPolicyGate allowed the command.
//
// The verdict comes from the shared policy core's takeoverDenied rather than
// from reading `state.takeover` here, so this cannot drift from the rule the
// gate applied. See the call site for why only the DOM commands need it.
//
// Exported for its own test. Nothing observable happens between the gate's
// decision and the read below — no event, no await — so a test cannot drive
// this function through handleCommand and then prove *this* was the denial
// rather than the gate's, which throws the same error with the same reason.
// Testing it directly is the only way to pin what it does, and leaving the
// integration test to imply otherwise is how it came to be over-claimed.
export async function assertTakeoverUnchanged(
  command: CommandType,
  origin: string | null,
): Promise<void> {
  const { decision } = await decideWithState(
    (fresh) =>
      takeoverDenied(command, fresh.takeover, {
        origin,
        // The profile's own mode, not an omitted field. Left out it falls back
        // to DEFAULT_PERMISSION_MODE, so a relaxed profile's Takeover refusal
        // would report 'strict' to every consumer of the denial.
        permissionMode: fresh.permissionMode,
      }) ?? { allow: true },
  );
  if (decision.allow || !decision.denial) return;

  // Withdrawn silently, and that is deliberate rather than an oversight.
  // takeoverDenied only ever produces human_assist_active, and recordDenial
  // drops exactly that reason — so recording it here would be a call that
  // cannot write anything, and refreshing the badge after it would recompute
  // a count that did not move. This comment previously claimed the user would
  // see the denial in the badge and the Approvals panel, which the very rule
  // that makes the re-check possible makes false: a takeover refusal is the
  // user's own kill switch firing, not a request for a decision. What they do
  // get is the standing Takeover indicator in the side panel, and the agent
  // still gets the full denial text.
  throw new PolicyDeniedError(decision.denial);
}

// Policy enforcement point (ADR-0006..0009): every command is evaluated
// against the shared policy core before it executes. Throws PolicyDeniedError
// when the decision is a denial; returns the policy state the decision was
// made against so handlers can reuse it.
export async function applyPolicyGate(
  command: CommandType,
  tabId: number | undefined,
  params: Record<string, unknown>,
): Promise<{
  state: PolicyState;
  origin: string | null;
  sensitiveApproved: boolean;
  matchedGrants: Grant[];
  policyContext: PolicyContext;
}> {
  // Read-only commands read browser state rather than acting on a page, so
  // they skip the origin lookups below — but they still run through
  // evaluatePolicy, because the Takeover gate has to apply to them too.
  // They used to return early here, before evaluatePolicy was ever reached,
  // which let `bridge` read every open tab's URL and title while the user
  // believed the human had the browser.
  const readOnly = isReadOnlyCommand(command);
  // A `tab:new` with no url opens a blank tab: no navigation target exists to
  // gate. The policy core handles that case explicitly (blankNewTab) so the
  // shortcut lives there, behind the takeover check, instead of here in front
  // of it.
  const blankNewTab = command === 'tab:new' && !params.url;

  let origin: string | null = null;

  if (!readOnly && (command === 'navigate' || command === 'tab:new')) {
    origin = originOf(params.url as string | undefined);
  } else if (!readOnly && command !== 'batch' && typeof tabId === 'number') {
    // A batch is skipped on purpose: it has no single target. Every command
    // inside it carries its own tab and runs its own origin lookup below,
    // and the batch's own tabId is a placeholder (the wire contract sends
    // 0), so asking Chrome about it would fail the whole batch over a tab
    // id that means nothing in this command.
    const tab = await chrome.tabs.get(tabId);
    origin = originOf(tab.url);
  }

  let sensitiveField: boolean | undefined;
  if (command === 'type' && origin !== null) {
    // Protected contexts deny `type` below regardless of the field kind, and
    // content scripts cannot be injected there — skip the preflight.
    const preflight = await preflightSelector(tabId, params);
    sensitiveField = preflight.sensitive;
  }

  // Decide against fresh state inside the serialized queue. The gate only
  // matches one-shot grants; consumption is the executor's on success
  // (ADR-0073), so two concurrent commands can both match the same grant and
  // the one that claims it at execution consumes it.
  let policyContext!: PolicyContext;
  const { decision, state } = await decideWithState((fresh) => {
    const ctx: PolicyContext = {
      takeover: fresh.takeover,
      // ADR-0038: the extension always passes a concrete mode. The shared
      // policy core treats an omitted field as 'strict', which is the
      // fail-safe direction but not what this profile chose — a second
      // fallback here would only ever be a silent disagreement with the
      // value the user set in the State bar.
      permissionMode: fresh.permissionMode,
      origin,
      blocklistHit: blocklistHit(origin, fresh.blockedOrigins),
      grants: fresh.grants,
      ...(blankNewTab ? { blankNewTab: true } : {}),
      ...(typeof tabId === 'number' ? { tabId } : {}),
      ...(sensitiveField !== undefined ? { sensitiveField } : {}),
      ...(params.submit === true ? { submit: true } : {}),
    };
    if (origin !== null) {
      // A denial outranks everything. Otherwise pass the standing grant
      // levels (ADR-0070) and the capabilities dismissed for this command
      // (ADR-0072): the policy core lets a granted level run silent and
      // consults a stance only for a capability that is not answered. The
      // stance is keyed on (origin, command, capability) — no mode — so
      // switching Permission mode never brings the card back.
      if (fresh.deniedOrigins[origin] !== undefined) {
        ctx.originState = 'denied';
      } else {
        const grant = fresh.origins[origin];
        if (grant !== undefined) ctx.originGrant = grant;
        const held = fresh.ignoredOrigins[origin] ?? [];
        const dismissed = held
          .filter((stance) => stance.command === command)
          .map((stance) => stance.capability);
        if (dismissed.length > 0) ctx.dismissedCapabilities = dismissed;
      }
    }
    if (command === 'screenshot' || command === 'tab:close') {
      // ADR-0071: screenshot is silent only on an Agent tab whose origin has
      // a Read grant; the tab:close binding uses the same ownership test.
      const targetTabId =
        command === 'tab:close' ? (params.tabId as number) : tabId;
      ctx.isAgentTab =
        typeof targetTabId === 'number' &&
        fresh.agentTabs.includes(targetTabId);
    }
    policyContext = ctx;
    return evaluatePolicy(command, ctx);
  });

  if (!decision.allow) {
    await recordDenial(decision.denial);
    await updateBadge();
    throw new PolicyDeniedError(decision.denial);
  }
  const matchedGrants = decision.matchedGrants ?? [];
  const sensitiveApproved = matchedGrants.some(
    (grant) => grant.capability === 'sensitive-field',
  );
  return { state, origin, sensitiveApproved, matchedGrants, policyContext };
}

export async function sendToContentScript(
  tabId: number | undefined,
  payload: Record<string, unknown>,
  beforeSend?: () => void | Promise<void>,
  options?: { skipEnsure?: boolean },
): Promise<unknown> {
  if (typeof tabId !== 'number') {
    throw new Error('Missing required tabId');
  }
  return await dispatchToContentScript(
    tabId,
    { type: 'command', payload },
    beforeSend,
    options,
  );
}

// Policy preflight for `type`: asks the content script to classify the
// target element (password / credit-card) before the policy decision.
async function preflightSelector(
  tabId: number | undefined,
  params: Record<string, unknown>,
): Promise<{ sensitive: boolean }> {
  if (typeof tabId !== 'number') {
    throw new Error('Missing required tabId');
  }
  const data = await dispatchToContentScript(tabId, {
    type: 'preflight',
    selector: params.selector,
    documentId: params.documentId,
    expected: params.expected,
  });
  return data as { sensitive: boolean };
}
