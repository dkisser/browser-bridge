// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Batch execution (ADR-0045): N ordered commands under one budget, answered
// with one result per command. Split out of background.ts; the policy gate
// and command semantics come from command-dispatch / command-executor so a
// batch member behaves identically to a standalone command.

import {
  type BatchCommand,
  type BatchCommandResult,
  type BatchResult,
  humanDenialMessage,
  isBatchForbidden,
  isDomCommand,
  isNavigationCommand,
  isTargetInParams,
} from '@browser-bridge/shared';
import { applyPolicyGate, assertTakeoverUnchanged } from './command-dispatch';
import { PolicyDeniedError } from './command-errors';
import { executeCommand } from './command-executor';
import { ContentScriptUnavailableError } from './content-bridge';

// ---------------------------------------------------------------------------
// Batch execution (ADR-0045)
// ---------------------------------------------------------------------------

// A batch is one round trip carrying N commands that do not depend on each
// other. The service worker holds the sequential loop, not the content
// script: a batch may mix service-worker commands (navigate, tab:*,
// pageinfo, screenshot, wait:navigation) with DOM commands, and only the
// service worker can run the first kind. Handing the whole array to one
// content script would drop those commands and break the order the caller
// asked for.

// The whole batch gets one budget, 30s by default. Opening a page is slow
// and everything after it is fast, so the budget has to be able to hold one
// page load. It is the caller's wait, not a per-command allowance — which
// is why it does not shrink with the number of commands in the batch.
const DEFAULT_BATCH_BUDGET_MS = 30_000;

// Below this much remaining budget a command is not started at all:
// dispatching it would spend the last of the window before it could report
// anything.
const MIN_BATCH_BUDGET_MS = 100;

// How much of the remaining budget is held back so that a command's own
// timeout fires before the batch gives up on it.
//
// The innermost rejection has to come first, or a command that could have
// explained itself ("Element not found within 3000ms: #submit") is reported
// as a bare timeout and the agent loses the diagnosis. This is the same
// slack the control plane applies to a single command's in-page budget
// (InPageTimeoutSlack): the command's own timeout is clamped to
// `remaining - IN_PAGE_TIMEOUT_SLACK_MS`, so it fires first and the batch
// only reports a timeout for a command that really is still running.
const IN_PAGE_TIMEOUT_SLACK_MS = 500;

// Two timeout messages, because "timed out" means two different things.
//
// A read-only command that timed out changed nothing, so the agent can
// retry it as-is. A command with side effects may already have fired — the
// click may have landed, the text may have been typed — so retrying blind
// can perform an action the user asked for once, twice. The message is the
// only channel carrying that difference apart, so it has to differ.
//
// The timeout travels as an error with this code rather than as a state of
// its own: the control plane branches on `errCode` to count the timed-out
// commands, and it must not have to learn a second vocabulary for them.
//
// English ASCII, like every other string this extension hands to an agent:
// no message the agent reads carries a non-ASCII byte, and the Chinese in
// this file lives in comments, where it belongs.
const BATCH_TIMEOUT_ERROR_CODE = 'batch_timeout';
const BATCH_TIMEOUT_MESSAGE_SAFE =
  'batch timed out; this command did not complete and can be retried';
const BATCH_TIMEOUT_MESSAGE_SIDE_EFFECT =
  'batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying.';

// Commands whose retry is not automatically harmless.
const SIDE_EFFECT_COMMANDS = new Set<string>(['click', 'type']);

// Which commands are forbidden inside a batch, read their target from
// params.tabId, run in the content script, or replace the document is not
// duplicated here: it comes from the single command manifest in
// @browser-bridge/shared (commands.json). The old local sets were five more
// copies of per-command facts to keep in sync with policy.ts.

type BudgetOutcome<T> =
  | { kind: 'settled'; value: T }
  | { kind: 'failed'; error: unknown }
  | { kind: 'timeout' };

/**
 * Races a command against the batch deadline.
 *
 * When the deadline wins, the command keeps running: the extension has no
 * cancel channel into the page, so the only honest thing is to stop waiting
 * and report the timeout. Its late result is dropped — the caller has
 * already been told this command timed out, and a result arriving after
 * that has nowhere left to go.
 *
 * The rejection is caught here rather than at the race, so a command that
 * fails *after* the deadline expired does not surface as an unhandled
 * rejection in the service worker.
 */
async function raceAgainstDeadline<T>(
  work: Promise<T>,
  deadline: number,
): Promise<BudgetOutcome<T>> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const expiry = new Promise<{ kind: 'timeout' }>((resolve) => {
    timer = setTimeout(
      () => resolve({ kind: 'timeout' }),
      Math.max(0, deadline - Date.now()),
    );
  });
  const settled = work.then(
    (value) => ({ kind: 'settled', value }) as const,
    (error: unknown) => ({ kind: 'failed', error }) as const,
  );
  try {
    return await Promise.race([settled, expiry]);
  } finally {
    if (timer !== undefined) clearTimeout(timer);
  }
}

/**
 * The machine-readable code for a command that failed inside a batch.
 *
 * The policy reason and the content-script reason are the codes that
 * already travel on the wire for a single command, so a batch reports them
 * under the same names — a consumer branching on `errCode` does not have to
 * learn a second vocabulary. Everything else is a plain failure of the
 * command itself.
 */
function batchErrorCode(error: unknown): string {
  if (error instanceof PolicyDeniedError) return error.denial.reason;
  if (error instanceof ContentScriptUnavailableError) return error.reason;
  return 'command_failed';
}

function batchErrorMessage(error: unknown): string {
  if (error instanceof PolicyDeniedError) {
    return humanDenialMessage(error.denial);
  }
  if (error instanceof ContentScriptUnavailableError) return error.message;
  if (error instanceof Error) return error.message;
  return String(error);
}

function forbiddenInBatchMessage(command: string): string {
  switch (command) {
    case 'tab:new':
      return "tab:new is not allowed inside a batch: the new tab's id is only known after it is created, so later commands in the batch cannot address it";
    case 'tab:close':
      return 'tab:close is not allowed inside a batch: Chrome reuses tab ids, so later commands in the batch may hit a different tab';
    default:
      return 'a batch cannot be nested inside another batch';
  }
}

/**
 * Run a batch: N commands, in order, under one budget, answered with one
 * result per command.
 *
 * The results array is parallel to the request's `commands` array — same
 * length, same order, `index` matching position — because an agent that
 * cannot line a result up with its command has to guess which command
 * produced which answer.
 */
export async function executeBatch(
  params: Record<string, unknown>,
): Promise<BatchResult> {
  const rawCommands = params.commands;
  if (!Array.isArray(rawCommands)) {
    throw new Error('Batch requires a commands array');
  }
  const commands = rawCommands as BatchCommand[];
  const budgetMs =
    typeof params.budgetMs === 'number' &&
    Number.isFinite(params.budgetMs) &&
    params.budgetMs > 0
      ? params.budgetMs
      : DEFAULT_BATCH_BUDGET_MS;
  const deadline = Date.now() + budgetMs;
  const results: BatchCommandResult[] = [];

  // Tabs whose content script this batch has already ensured. A second DOM
  // command on the same tab would otherwise pay a tabs.get plus a ping
  // round trip again, and the ping runs on the page's main thread — the one
  // place a busy page makes the wait long.
  const ensuredTabs = new Set<number>();

  for (let index = 0; index < commands.length; index += 1) {
    const raw = commands[index] as unknown;
    // A malformed entry is that entry's problem, not the batch's: the
    // router validates the wire data, but a null here would otherwise take
    // the whole batch down with it instead of answering for one command.
    const cmd = (
      typeof raw === 'object' && raw !== null ? raw : {}
    ) as BatchCommand;
    const command = typeof cmd.command === 'string' ? cmd.command : '';
    const tabId = typeof cmd.tabId === 'number' ? cmd.tabId : undefined;
    const identity = {
      index,
      command,
      ...(tabId !== undefined ? { tabId } : {}),
    };

    // A forbidden command is reported wherever it sits, before the budget is
    // consulted: the answer does not depend on how much time was left, and
    // an agent told only "not started" learns nothing about the command it
    // has to take out of the batch.
    if (isBatchForbidden(command)) {
      results.push({
        ...identity,
        state: 'error',
        errCode: 'forbidden_in_batch',
        message: forbiddenInBatchMessage(command),
      });
      continue;
    }

    const remaining = deadline - Date.now();
    if (remaining < MIN_BATCH_BUDGET_MS) {
      results.push({ ...identity, state: 'not_started' });
      continue;
    }

    const runCommand = async (): Promise<unknown> => {
      // Every command inside a batch is gated on its own, exactly as it
      // would be if it had arrived on its own. The batch container was
      // gated by the caller; this is the member's own gate.
      const memberParams = { ...(cmd.params ?? {}) };
      if (
        isTargetInParams(command) &&
        memberParams.tabId === undefined &&
        tabId !== undefined
      ) {
        memberParams.tabId = tabId;
      }
      const gate = await applyPolicyGate(cmd.command, tabId, memberParams);

      // Takeover re-check at the execution point, per command — not once
      // for the batch. The user can reach for the kill switch between two
      // commands of the same batch, and the second one has to see it.
      await assertTakeoverUnchanged(cmd.command, gate.origin);

      // The command's own budget, clamped into what is left of the
      // batch's. Clamping is what makes the innermost rejection land
      // before the outer give-up.
      //
      // Only a budget the command already carries is clamped. A command
      // that declares none keeps its own default — wait:element waits ten
      // seconds for an element whether it is alone or in a batch, and
      // handing it the batch's whole remaining window would make the same
      // command behave differently in the two places. A command that runs
      // past the batch's window is reported as a timeout, which is what
      // "the budget ran out while the command was still running" means.
      const left = deadline - Date.now();
      const ownTimeout =
        typeof memberParams.timeout === 'number'
          ? memberParams.timeout
          : undefined;
      if (ownTimeout !== undefined) {
        // Never zero. A zero timeout is falsy downstream, so the
        // command would fall back to its own default — ten seconds for
        // wait:element, thirty for navigate — and keep running long
        // after the batch gave up, which is the opposite of what the
        // clamp is for: the innermost rejection has to land before the
        // outer give-up.
        memberParams.timeout = Math.min(
          ownTimeout,
          Math.max(1, left - IN_PAGE_TIMEOUT_SLACK_MS),
        );
      }

      return await executeCommand(cmd.command, tabId, memberParams, {
        origin: gate.origin,
        sensitiveApproved: gate.sensitiveApproved,
        matchedGrants: gate.matchedGrants,
        policyContext: gate.policyContext,
        skipEnsure: tabId !== undefined && ensuredTabs.has(tabId),
      });
    };

    const outcome = await raceAgainstDeadline(runCommand(), deadline);

    if (outcome.kind === 'timeout') {
      // A timeout is a reason the command failed, not a state of its own:
      // the consumer branches on `errCode`, and the message says whether
      // retrying is safe.
      results.push({
        ...identity,
        state: 'error',
        errCode: BATCH_TIMEOUT_ERROR_CODE,
        message: SIDE_EFFECT_COMMANDS.has(command)
          ? BATCH_TIMEOUT_MESSAGE_SIDE_EFFECT
          : BATCH_TIMEOUT_MESSAGE_SAFE,
      });
      // Everything after this never started. Marked rather than dropped:
      // the results array is parallel to the request, and an agent that
      // cannot tell which commands ran is left guessing.
      for (let rest = index + 1; rest < commands.length; rest += 1) {
        const restRaw = commands[rest] as unknown;
        const restCmd = (
          typeof restRaw === 'object' && restRaw !== null ? restRaw : {}
        ) as BatchCommand;
        const restTabId =
          typeof restCmd.tabId === 'number' ? restCmd.tabId : undefined;
        results.push({
          index: rest,
          command: typeof restCmd.command === 'string' ? restCmd.command : '',
          ...(restTabId !== undefined ? { tabId: restTabId } : {}),
          state: 'not_started',
        });
      }
      break;
    }

    if (outcome.kind === 'failed') {
      results.push({
        ...identity,
        state: 'error',
        errCode: batchErrorCode(outcome.error),
        message: batchErrorMessage(outcome.error),
      });
      // A failed command may have left the tab without a listener (a
      // navigation that tore the page down mid-command), so the next
      // command on that tab ensures again rather than trusting the cache.
      if (tabId !== undefined) ensuredTabs.delete(tabId);
      continue;
    }

    results.push({ ...identity, state: 'ok', data: outcome.value });

    if (tabId !== undefined) {
      if (isDomCommand(command)) {
        ensuredTabs.add(tabId);
      }
      if (isNavigationCommand(command)) {
        // A navigation replaces the document, and with it the content
        // script that was ensured for the previous one.
        ensuredTabs.delete(tabId);
      }
    }
  }

  return { results };
}
