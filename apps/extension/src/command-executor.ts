// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Service-worker command executor: tab/navigation commands plus DOM commands
// forwarded to the content script. Split out of background.ts so the batch
// runner and the message handler share exactly one implementation of each
// command's semantics.

import {
  type CommandResultMap,
  type CommandType,
  type Denial,
  evaluatePolicy,
  type Grant,
  originOf,
  type PolicyContext,
  SENSITIVE_FIELD_RECHECK_ERROR,
} from '@browser-bridge/shared';
import { addTabToAgentGroup, queryAgentGroupIds } from './agent-group';
import {
  assertTakeoverUnchanged,
  sendToContentScript,
} from './command-dispatch';
import { PolicyDeniedError } from './command-errors';
import {
  claimGrants,
  decideWithState,
  getPolicyState,
  recordDenial,
  releaseGrants,
  updateBadge,
  updatePolicyState,
} from './policy-state';

// Fallback when the control plane sends no `timeout` for navigate. Only an
// older control plane reaches this path — current ones always send their own
// budget — and the degradation is from "hangs forever" to "bounded", which is
// the point. The value matches the Go router's historical 30s route TTL; that
// is a coincidence of history, not a guarantee, since the router now takes
// the caller's deadline plus its own backstop margin. Set it for what a slow
// page plausibly needs, not to match anything on the other side.
const DEFAULT_NAV_TIMEOUT_MS = 30_000;

// reachedUrl reports whether a tab is now showing `target`.
//
// Compares the whole URL, not just the origin: a same-origin navigation
// (`/old-page` → `/page`) is exactly the case this must not accept, and an
// origin comparison would wave it through.
//
// Comparison goes through the URL parser, which canonicalizes a bare
// `https://example.com` to the `https://example.com/` the browser reports —
// the trailing-slash case is the parser's job, not something to redo by hand
// here. An earlier version normalized both sides manually (forcing an empty
// pathname to `/`, then stripping a trailing slash); every pair that version
// judged equal or unequal, this one judges the same, because both sides went
// through identical normalization either way. Anything the parser rejects
// (data:, about:) falls back to exact equality.
function reachedUrl(actual: string | undefined, target: string): boolean {
  if (actual === undefined) return false;
  const canonical = (raw: string): string | null => {
    try {
      return new URL(raw).href;
    } catch {
      return null;
    }
  };
  const a = canonical(actual);
  const b = canonical(target);
  if (a !== null && b !== null) return a === b;
  return actual === target;
}

// waitForTabComplete resolves once the tab reports status 'complete'.
//
// The listener can only be registered *after* the navigation is kicked off
// (chrome.tabs.update resolves once the navigation is initiated, not once it
// loads), so a page that finishes first loses its event entirely — a lost
// wakeup that left the promise pending forever and the listener leaked. Three
// things prevent that, and all three are needed:
//
//   - the current status is re-checked right after registration, covering the
//     event that already fired;
//   - a timeout bounds the wait, so a navigation that stalls mid-chain
//     (a slow redirect, a download response) fails with a real error instead
//     of pinning the command until the caller's own deadline;
//   - finish() is idempotent and always removes the listener, so no path
//     leaks one.
//
// `expectUrl` constrains only the re-check, and only for callers that know
// where they are going. chrome.tabs.update resolves while the tab may still
// be showing the *previous* page as 'complete', so an unconstrained re-check
// can resolve against the old page and hand the caller its url and title
// while reporting success. Requiring the tab to have actually moved to the
// target removes that. The event path is unaffected — a 'complete' event
// after the update is the new page — so a redirect to a different origin
// still resolves normally through the listener, and only a redirect *and* a
// fast cached load together would fall through to the timeout, which is a
// clear error rather than a confidently wrong answer.
function waitForTabComplete(
  tabId: number,
  timeout: number,
  expectUrl?: string,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    let settled = false;
    let timer: ReturnType<typeof setTimeout>;
    const listener = (
      updatedTabId: number,
      changeInfo: chrome.tabs.TabChangeInfo,
    ) => {
      if (updatedTabId === tabId && changeInfo.status === 'complete') finish();
    };
    function finish(error?: Error): void {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(listener);
      if (error) {
        reject(error);
      } else {
        resolve();
      }
    }
    timer = setTimeout(() => {
      finish(new Error('Navigation timeout'));
    }, timeout);
    chrome.tabs.onUpdated.addListener(listener);
    chrome.tabs
      .get(tabId)
      .then((current) => {
        if (current.status !== 'complete') return;
        if (expectUrl !== undefined && !reachedUrl(current.url, expectUrl)) {
          return;
        }
        finish();
      })
      .catch(() => {
        // Tab lookup failed; rely on the event listener and timeout.
      });
  });
}

// How long a history navigation is given to *start* before the handler accepts
// the tab's current URL as the answer.
//
// A back or forward with no history entry never navigates, so the tab stays
// exactly where it was and no 'loading' event ever arrives. Waiting out the
// full navigation budget for that would turn an ordinary no-op into a stall.
// The distinction is observable in one direction only: seeing the tab go to
// 'loading' proves a navigation is in flight and buys the full budget, while a
// tab still sitting at 'complete' on the URL it started on gets only this
// grace. Getting it wrong in the lenient direction returns the previous URL,
// which is what the handler did before it reported anything at all — never a
// wrong-but-confident answer about a page that moved.
const HISTORY_NAV_GRACE_MS = 300;

/**
 * Settle a history navigation (goBack / goForward), the one landing whose
 * destination the caller cannot name in advance.
 *
 * navigate hands waitForTabComplete the target URL; there is no equivalent
 * here. The extension still has to answer with the URL that resulted, because
 * the control plane files a landing under that URL and keeps the previous
 * site's card armed when the answer names none — so an `{ok: true}` reply left
 * the tab attributed to the site the agent had just left, and the next
 * snapshot recorded a healthy card as stale.
 *
 * The listener is attached *before* `start` issues the history call, which is
 * the only ordering that works. chrome.tabs.goBack resolves as soon as the
 * navigation is initiated, and the 'loading' event for a fast move can fire
 * before the awaiting microtask resumes — so a listener attached afterwards
 * missed it, nothing re-armed the timer, and the grace expired with
 * chrome.tabs.get still returning the URL the tab was on before. The handler
 * then answered with that URL, which the control plane records as a landing on
 * the site the agent just left: the exact back/forward defeat this function was
 * written to fix, from the other side.
 *
 * Resolves rather than rejects when the navigation produces no event in time: a
 * history move that did not happen is a no-op, and the caller reads the tab
 * either way. A rejection from the history call itself still propagates, as it
 * did before — that is a real error, not a quiet no-op.
 */
function settleHistoryNav(
  tabId: number,
  before: string | undefined,
  timeout: number,
  start: () => Promise<unknown>,
): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    let settled = false;
    let timer: ReturnType<typeof setTimeout>;
    const finish = (error?: unknown) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(listener);
      if (error === undefined) {
        resolve();
      } else {
        reject(error);
      }
    };
    const listener = (
      updatedTabId: number,
      changeInfo: chrome.tabs.TabChangeInfo,
    ) => {
      if (updatedTabId !== tabId) return;
      if (changeInfo.status === 'loading') {
        // A navigation is definitely under way; it now gets the real budget.
        clearTimeout(timer);
        timer = setTimeout(() => finish(), timeout);
        return;
      }
      if (changeInfo.status === 'complete') finish();
    };
    chrome.tabs.onUpdated.addListener(listener);
    timer = setTimeout(() => finish(), HISTORY_NAV_GRACE_MS);
    start()
      .then(() => chrome.tabs.get(tabId))
      .then((current) => {
        // The move may already have committed before the listener could see an
        // event, which is the lost-wakeup case this re-check covers.
        if (current.status === 'complete' && current.url !== before) {
          finish();
        }
      })
      .catch((error: unknown) => finish(error));
  });
}

interface ExecuteOptions {
  origin: string | null;
  sensitiveApproved: boolean;
  // The one-shot grants the gate matched for this command (ADR-0073). They
  // are claimed before the command runs and released again if it fails.
  matchedGrants: Grant[];
  // The context the gate decided against, so a command that loses a claim
  // race can re-evaluate against fresh state for the policy's own denial.
  policyContext: PolicyContext;
  // Set when the caller already ensured this tab's content script, so
  // the dispatch does not pay for it again.
  skipEnsure?: boolean;
}

/**
 * Run one command, after its policy gate has passed.
 *
 * Split out of {@link handleCommand} so the batch executor can put a member
 * through exactly the same path a standalone command takes: the same
 * dispatch, the same Takeover re-check at the execution point, the same
 * result shapes. A second copy of this switch would be a second
 * implementation of the command semantics, and the two would drift — which
 * is how a batch ends up behaving differently from the command it wraps.
 *
 * This wrapper owns one-shot grant consumption (ADR-0073): a grant is
 * claimed before the command runs and released again when the command is
 * refused at the execution point or fails, so the human's approval survives
 * for the retry. Only a successful execution leaves the grant consumed.
 */
export async function executeCommand(
  command: Exclude<CommandType, 'batch'>,
  tabId: number | undefined,
  params: Record<string, unknown>,
  opts: ExecuteOptions,
): Promise<CommandResultMap[Exclude<CommandType, 'batch'>]> {
  const claimed = await claimMatchedGrants(command, opts);
  if (claimed.denial !== null) {
    await recordDenial(claimed.denial);
    await updateBadge();
    throw new PolicyDeniedError(claimed.denial);
  }
  try {
    return await executeCommandBody(command, tabId, params, opts);
  } catch (err) {
    await releaseGrants(claimed.grants);
    throw err;
  }
}

// Claim the grants the gate matched before the command runs. Two concurrent
// commands can both pass the gate on the same grant; the claim is atomic in
// the policy-state queue, so only the one that actually executes wins. The
// loser re-evaluates the gate against fresh state to get the denial the
// policy would now give it — the grant is gone, so it is the reason a late
// command would see.
async function claimMatchedGrants(
  command: Exclude<CommandType, 'batch'>,
  opts: ExecuteOptions,
): Promise<{ grants: Grant[]; denial: Denial | null }> {
  let matched = opts.matchedGrants;
  for (let attempt = 0; attempt < 8; attempt += 1) {
    if (matched.length === 0) return { grants: [], denial: null };
    if (await claimGrants(matched)) return { grants: matched, denial: null };
    const { decision } = await decideWithState((fresh) =>
      evaluatePolicy(command, {
        ...opts.policyContext,
        takeover: fresh.takeover,
        grants: fresh.grants,
      }),
    );
    if (!decision.allow) return { grants: [], denial: decision.denial };
    matched = decision.matchedGrants ?? [];
  }
  // Every attempt lost a race; fail closed rather than spin. Evaluate with
  // no grants to produce the denial the gate would now give.
  const { decision } = await decideWithState((fresh) =>
    evaluatePolicy(command, {
      ...opts.policyContext,
      takeover: fresh.takeover,
      grants: [],
    }),
  );
  if (!decision.allow) return { grants: [], denial: decision.denial };
  return { grants: [], denial: null };
}

async function executeCommandBody(
  command: Exclude<CommandType, 'batch'>,
  tabId: number | undefined,
  params: Record<string, unknown>,
  opts: ExecuteOptions,
): Promise<CommandResultMap[Exclude<CommandType, 'batch'>]> {
  const { origin, sensitiveApproved, skipEnsure } = opts;
  // The payload this command forwards, rebuilt from the arguments rather
  // than taken from the inbound message: inside a batch the inbound message
  // belongs to the batch, and forwarding that would tell the content
  // script to run the batch.
  const payload = { command, tabId, params };

  switch (command) {
    case 'navigate': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      const target = params.url as string;
      await chrome.tabs.update(tab, { url: target });
      // The wait is bounded and cannot lose its completion event; passing the
      // target keeps the re-check from accepting the page we are leaving.
      // See waitForTabComplete.
      await waitForTabComplete(
        tab,
        (params.timeout as number) || DEFAULT_NAV_TIMEOUT_MS,
        target,
      );
      const updatedTab = await chrome.tabs.get(tab);
      return { url: updatedTab.url, title: updatedTab.title };
    }

    // goBack, goForward and refresh are landing commands: the control plane
    // records the site a tab is on from what these answer with, and keeps the
    // previous site's card armed when the answer names no site. They used to
    // answer `{ok: true}`, so a back out of one site into another re-armed the
    // card for the site the agent had left, discarded its digest, and the next
    // snapshot reported that healthy card as stale. Answering with the URL
    // that resulted is the same contract navigate and wait:navigation keep.
    case 'goBack': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      const before = (await chrome.tabs.get(tab)).url;
      await settleHistoryNav(
        tab,
        before,
        (params.timeout as number) || DEFAULT_NAV_TIMEOUT_MS,
        () => chrome.tabs.goBack(tab),
      );
      const t = await chrome.tabs.get(tab);
      return { url: t.url, title: t.title };
    }

    case 'goForward': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      const before = (await chrome.tabs.get(tab)).url;
      await settleHistoryNav(
        tab,
        before,
        (params.timeout as number) || DEFAULT_NAV_TIMEOUT_MS,
        () => chrome.tabs.goForward(tab),
      );
      const t = await chrome.tabs.get(tab);
      return { url: t.url, title: t.title };
    }

    case 'refresh': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      await chrome.tabs.reload(tab);
      // No settle here: a reload does not change the URL, so there is no
      // destination to wait for — only the page behind it, which the control
      // plane learns from the next snapshot rather than from this answer.
      const t = await chrome.tabs.get(tab);
      return { url: t.url, title: t.title };
    }

    case 'tab:list': {
      const [tabs, agentGroupIds] = await Promise.all([
        chrome.tabs.query({}),
        // Querying the agent group requires the `tabGroups` permission,
        // which Chrome may prompt for (and the user may deny) on extension
        // update. A rejection here would otherwise fail the whole command,
        // so we degrade to an empty set and log — tab:list still returns
        // tabs, just without the inAgentGroup mark.
        queryAgentGroupIds().catch((error) => {
          console.error(
            'browser-bridge: failed to query agent groups (degrading tab:list)',
            error,
          );
          return new Set<number>();
        }),
      ]);
      return tabs.map((t) => ({
        id: t.id,
        url: t.url,
        title: t.title,
        active: t.active,
        windowId: t.windowId,
        inAgentGroup: agentGroupIds.has(t.groupId),
      }));
    }

    case 'tab:new': {
      const active = params.active === true;
      const newTab = await chrome.tabs.create({
        url: params.url as string | undefined,
        active,
      });
      if (newTab.id !== undefined) {
        await updatePolicyState((fresh) => ({
          agentTabs: [...fresh.agentTabs, newTab.id as number],
        }));
        // Visual grouping (ADR-0014). Awaited (not fire-and-forget) so that
        // an immediate follow-up tab:list sees the freshly-created tab in
        // the agent group — otherwise the tab is returned with
        // inAgentGroup=false until the chrome.tabs.group IPC round-trip
        // completes, and any agent that gates behavior on inAgentGroup
        // makes the wrong decision. addTabToAgentGroup still swallows its
        // own errors so a failed group never fails tab:new.
        await addTabToAgentGroup(newTab.id, newTab.windowId);
      }
      return { id: newTab.id, url: newTab.url };
    }

    case 'tab:close': {
      await chrome.tabs.remove(params.tabId as number);
      await updatePolicyState((fresh) => ({
        agentTabs: fresh.agentTabs.filter((id) => id !== params.tabId),
      }));
      return { ok: true };
    }

    case 'tab:switch': {
      const targetTabId = params.tabId as number;
      const tab = await chrome.tabs.update(targetTabId, { active: true });
      return { id: tab.id, url: tab.url, title: tab.title };
    }

    case 'pageinfo': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      const t = await chrome.tabs.get(tab);
      return { id: t.id, url: t.url, title: t.title, active: t.active };
    }

    case 'policy:status': {
      // Read-only query (ADR-0074). The extension is the only holder of
      // policy state, so the answer comes from the same state the side panel
      // renders, and nothing is written back.
      const requested = params.origin;
      if (typeof requested !== 'string' || requested === '') {
        throw new Error('policy:status requires an origin');
      }
      // Reject anything that is not an http(s) origin instead of echoing it
      // back: a guessed value can never match a stored key, and the result
      // would answer for an origin the policy can never hold (ADR-0074).
      const origin = originOf(requested);
      if (origin === null) {
        throw new Error(
          `policy:status requires an http(s) origin: ${requested}`,
        );
      }
      const state = await getPolicyState();
      const grant = state.origins[origin];
      return {
        origin,
        read: grant?.read ?? 'none',
        write: grant?.write ?? 'none',
        permissionMode: state.permissionMode,
      };
    }

    case 'screenshot': {
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      // captureVisibleTab photographs the window's selected tab, not the one
      // the command names (ADR-0071). Select the target first and leave it
      // selected: that is what makes the picture the named tab, and restoring
      // the previous tab would make consecutive captures flicker.
      const selected = await chrome.tabs.update(tab, { active: true });
      const dataUrl = await chrome.tabs.captureVisibleTab(selected.windowId, {
        format: 'png',
      });
      if (!dataUrl) {
        throw new Error(
          'Unable to capture screenshot: tab must be active in a visible window',
        );
      }
      return { dataUrl };
    }

    case 'wait:navigation': {
      const timeout = (params.timeout as number) || 10000;
      if (typeof tabId !== 'number') {
        throw new Error('Missing required tabId');
      }
      const tab = tabId;
      await waitForTabComplete(tab, timeout);
      const t = await chrome.tabs.get(tab);
      return { url: t.url, title: t.title };
    }

    // DOM commands — forward to content script
    case 'click':
    case 'type':
    case 'select':
    case 'scroll':
    case 'hover':
    case 'gettext':
    case 'gethtml':
    case 'snapshot':
    case 'wait:element': {
      // Takeover re-check at the execution point.
      //
      // The gate above read `takeover` inside the write queue, and a
      // takeover flip is applied in that same queue, so a command that was
      // still queued when the user hit the switch does see it. What the
      // gate cannot cover is the stretch between its decision and the DOM
      // actually changing — and that stretch is not short. Before the
      // message goes out, sendToContentScript calls ensureContentScript,
      // which on a cold tab does a tabs.get, a ping, an executeScript, and
      // a listener wait of up to two seconds. A user reaching for the kill
      // switch during that is looking at a page that clicks itself
      // afterwards.
      //
      // So the check is passed down as `beforeSend` and runs *inside*
      // dispatchToContentScript, between ensureContentScript and
      // tabs.sendMessage. It used to run here, before that whole block —
      // which meant it covered a window that had already closed by the time
      // the command was delivered. The comment above used to claim
      // otherwise; the test that now keys on the injection boundary is what
      // makes the difference observable.
      //
      // This is the only command group that needs it, and saying so
      // matters more than the check itself. Every other branch's remaining
      // window is far narrower than this one: `screenshot` awaits
      // `chrome.tabs.update` to select the named tab and then captures it —
      // an IPC round trip to the browser process which a busy or wedged
      // browser can delay arbitrarily. What keeps it out of scope is that its
      // payoff is bounded: the capture reads the tab the command named, never
      // a mutation the user did not authorize (ADR-0071). That is a narrower
      // exposure than an agent clicking a page they just took back, and
      // paying for it with a second queue round trip on every screenshot is
      // the worse trade. The commands that genuinely do wait for a long time,
      // navigate and wait:navigation, spend it *after* their effect has
      // already happened, where no re-check could undo anything. wait:element
      // rides along only because it shares this dispatch path; its own wait
      // happens in the page, after this check has already run.
      //
      // What this cannot do: recall a mutation that already reached the
      // page. It closes the window, it does not make the control absolute.
      //
      // And a command withdrawn here keeps its grant (ADR-0073). The claim
      // made by the wrapper above is released when this throw leaves it, so
      // a `type` the re-check refuses does not burn a one-shot sensitive-field
      // approval: the human's click is not spent on the agent's own failure.
      // The exposure is the trade the ADR accepts — one approval can drive
      // repeated attempts at the same action until one succeeds or the TTL
      // ends.
      //
      // A sensitive-field grant matched at the gate authorizes this one type
      // command; the content script re-verifies the field at execution time.
      const forwarded =
        command === 'type' && sensitiveApproved
          ? {
              ...payload,
              params: { ...payload.params, sensitiveApproved: true },
            }
          : payload;
      try {
        return (await sendToContentScript(
          tabId,
          forwarded,
          () => assertTakeoverUnchanged(command, origin),
          { skipEnsure },
        )) as CommandResultMap[typeof command];
      } catch (err) {
        // Execution-point recheck: the field became sensitive between the
        // preflight and the write. Surface it as a policy denial so the agent
        // asks for approval instead of retrying blindly.
        if (
          err instanceof Error &&
          err.message === SENSITIVE_FIELD_RECHECK_ERROR
        ) {
          const denial: Denial = {
            reason: 'approval_required',
            command,
            ...(origin !== null ? { origin } : {}),
            capability: 'sensitive-field',
            detail:
              'target field was classified sensitive at execution time — obtain approval and retry',
          };
          await recordDenial(denial);
          await updateBadge();
          throw new PolicyDeniedError(denial);
        }
        throw err;
      }
    }

    default: {
      // Unreachable for a well-formed command, but the wire is not the
      // type system: a command the extension does not know must fail with
      // its own name rather than silently do nothing.
      const unknownCommand: string = command;
      throw new Error(`Unknown command: ${unknownCommand}`);
    }
  }
}
