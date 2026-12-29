// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Batch command tests: the execution model a batch promises.
//
// A batch is one round trip carrying N commands that do not depend on each
// other, run in order by the service worker and answered with one result
// per command. What only this file can pin is the parts of that promise
// which are easy to break and hard to notice: the order, the isolation
// between commands, the two ways a command can fail to produce a result
// (the budget ran out before it started, the budget ran out while it was
// running), and the honesty of the timeout message about a command that
// may already have taken effect.
//
// The command-by-command policy gate is covered by background-gate.test.ts;
// what is exercised here is the loop around it.

import { beforeAll, beforeEach, describe, expect, it } from 'bun:test';
import type {
  BatchCommand,
  BatchResult,
  CommandResultMap,
  CommandType,
} from '@browser-bridge/shared';
import type * as background from '../src/background';
import { invalidatePolicyCache } from '../src/policy-state';
import { handleCommand as moduleHandleCommand } from './helpers/background-env';

// In-memory chrome stand-ins. The policy state lives in `store` exactly as
// it does in the extension, so a command inside a batch is gated by the
// same code path a standalone command is.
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
const tabUrls = new Map<number, string>();
// Every command that reached the content script, in the order it reached it.
// This is what the ordering test reads.
const dispatched: { command: string; params: Record<string, unknown> }[] = [];
// How many pings the content script answered — one per ensure, so this is
// what the "ensure once per tab" test reads.
let pingCount = 0;
// Whether the mock has a content-script listener for the tab yet, and how
// many times the script was injected. Non-ping sends fail like Chrome until
// the script is there, so the cold-tab ensure path is exercised rather than
// skipped by the optimistic send.
let scriptInjected = false;
let injectionCount = 0;
const createdTabs: { url?: string; active?: boolean }[] = [];
const removedTabs: number[] = [];
// Every tab that was activated, so a test can see which tab a command
// actually acted on.
const updatedTabs: number[] = [];

type Responder = (
  command: string,
  params: Record<string, unknown>,
) => Promise<unknown>;

// The test-controlled content script. A test overrides it to make one
// command fail or to make it slow, which is how the failure-isolation and
// the timeout paths are driven.
let responder: Responder = async (command, params) =>
  mockResultFor(command, params);

function mockResultFor(
  command: string,
  params: Record<string, unknown>,
): CommandResultMap[CommandType] {
  switch (command) {
    case 'click':
      return {
        clicked: stringParam(params, 'selector'),
        url_changed: false,
        target_intact: true,
      };
    case 'type':
      return {
        typed: stringParam(params, 'text'),
        url_changed: false,
        target_intact: true,
        value_read_back: true,
      };
    case 'gettext':
      return { text: stringParam(params, 'selector') };
    case 'snapshot':
      return {
        snapshot: '',
        documentId: 'test-doc',
        truncated: false,
        nodes_total: 0,
        nodes_emitted: 0,
        tier: 0,
      };
    default:
      return { ok: true };
  }
}

function stringParam(params: Record<string, unknown>, key: string): string {
  return typeof params[key] === 'string' ? (params[key] as string) : '';
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

// Whether a string is pure ASCII. Every message the extension hands to an
// agent is English ASCII — nothing else it emits carries a non-ASCII byte,
// and one that did would be a defect a consumer cannot see. A missing
// message is not ASCII either: the check is about the text being there and
// being plain.
function isAscii(text: string | undefined): boolean {
  if (text === undefined) return false;
  for (let i = 0; i < text.length; i += 1) {
    if (text.charCodeAt(i) > 0x7f) return false;
  }
  return true;
}

let handleCommand: typeof background.handleCommand;

function makeBatchMessage(
  commands: BatchCommand[],
  budgetMs?: number,
): Parameters<typeof background.handleCommand>[0] {
  return {
    id: 'test-batch',
    type: 'command',
    browserId: 'test-browser',
    payload: {
      command: 'batch',
      tabId: 0,
      params: {
        ...(budgetMs !== undefined ? { budgetMs } : {}),
        commands,
      },
    },
    timestamp: Date.now(),
  };
}

async function runBatch(
  commands: BatchCommand[],
  budgetMs?: number,
): Promise<BatchResult> {
  const result = await handleCommand(makeBatchMessage(commands, budgetMs));
  return result as BatchResult;
}

beforeAll(async () => {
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
      onChanged: { addListener: () => {} },
    },
    runtime: {
      onMessage: { addListener: () => {} },
      onInstalled: { addListener: () => {} },
      onStartup: { addListener: () => {} },
      getContexts: async () => [],
      id: 'test',
      getURL: (path: string) => `chrome-extension://test/${path}`,
      sendMessage: async () => ({ connected: false }),
      ContextType: { OFFSCREEN_DOCUMENT: 'OFFSCREEN_DOCUMENT' },
    },
    offscreen: {
      createDocument: async () => {},
      Reason: { WEB_RTC: 'WEB_RTC' },
    },
    tabs: {
      get: async (tabId: number) => ({
        id: tabId,
        url: tabUrls.get(tabId) ?? 'about:blank',
        windowId: 1,
        active: true,
        status: 'complete',
      }),
      update: async (tabId: number) => {
        updatedTabs.push(tabId);
        return {
          id: tabId,
          url: tabUrls.get(tabId),
          windowId: 1,
        };
      },
      query: async () => [],
      create: async (props: { url?: string; active?: boolean }) => {
        createdTabs.push(props);
        return { id: 99, url: props.url, windowId: 1, active: false };
      },
      remove: async (tabId: number) => {
        removedTabs.push(tabId);
      },
      sendMessage: async (_tabId: number, message: Record<string, unknown>) => {
        if (message.type === 'ping') {
          pingCount += 1;
          if (!scriptInjected) {
            throw new Error(
              'Could not establish connection. Receiving end does not exist.',
            );
          }
          return { type: 'pong' };
        }
        if (!scriptInjected) {
          throw new Error(
            'Could not establish connection. Receiving end does not exist.',
          );
        }
        if (message.type === 'preflight') {
          return { status: 'ok', data: { sensitive: false } };
        }
        const payload = message.payload as {
          command: string;
          params: Record<string, unknown>;
        };
        dispatched.push({ command: payload.command, params: payload.params });
        try {
          const data = await responder(payload.command, payload.params);
          return { status: 'ok', data };
        } catch (err) {
          // Mirrors the content script's own failure envelope, so the
          // extension sees the same error shape a real page produces.
          return {
            status: 'error',
            error: err instanceof Error ? err.message : String(err),
          };
        }
      },
      group: async (opts: { createProperties?: unknown; groupId?: number }) =>
        opts.groupId ?? 7,
      onUpdated: { addListener: () => {}, removeListener: () => {} },
      onRemoved: { addListener: () => {} },
    },
    scripting: {
      executeScript: async () => {
        scriptInjected = true;
        injectionCount += 1;
        return [];
      },
    },
    tabGroups: {
      query: async () => [],
      update: async () => ({}),
    },
    action: {
      setBadgeText: async () => {},
      setBadgeBackgroundColor: async () => {},
      setTitle: async () => {},
    },
    downloads: { onCreated: { addListener: () => {} } },
    windows: { onRemoved: { addListener: () => {} } },
    sidePanel: { setPanelBehavior: async () => {} },
  };

  // background.ts is loaded by helpers/background-env.ts — the module
  // registers listeners and calls connectOffscreen at load time, and Bun
  // evaluates it once per test run, so exactly one place may import it.
  handleCommand = moduleHandleCommand;
});

beforeEach(() => {
  store.clear();
  store.set('policyState', {
    // The origin the batch's commands act on. Without an approval the gate
    // would deny every write in 'standard' mode, and the test would be
    // measuring the policy rather than the batch.
    origins: { 'https://example.com': 'always' },
    permissionMode: 'standard',
  });
  tabUrls.clear();
  tabUrls.set(1, 'https://example.com/page');
  dispatched.length = 0;
  pingCount = 0;
  scriptInjected = false;
  injectionCount = 0;
  createdTabs.length = 0;
  removedTabs.length = 0;
  updatedTabs.length = 0;
  responder = async (command, params) => mockResultFor(command, params);
});

describe('batch command', () => {
  it('runs the commands in the order they were given', async () => {
    const results = await runBatch([
      { command: 'gettext', tabId: 1, params: { selector: '#a' } },
      { command: 'gettext', tabId: 1, params: { selector: '#b' } },
      { command: 'click', tabId: 1, params: { selector: '#c' } },
    ]);

    expect(dispatched.map((d) => d.command)).toEqual([
      'gettext',
      'gettext',
      'click',
    ]);
    expect(dispatched.map((d) => d.params.selector)).toEqual([
      '#a',
      '#b',
      '#c',
    ]);
    expect(results.results.map((r) => r.state)).toEqual(['ok', 'ok', 'ok']);
    expect(results.results.map((r) => r.index)).toEqual([0, 1, 2]);
  });

  it("answers with one result per command, carrying that command's own result", async () => {
    const results = await runBatch([
      { command: 'gettext', tabId: 1, params: { selector: '#a' } },
      { command: 'click', tabId: 1, params: { selector: '#b' } },
    ]);

    expect(results.results).toHaveLength(2);
    expect(results.results[0]).toMatchObject({
      index: 0,
      command: 'gettext',
      tabId: 1,
      state: 'ok',
      data: { text: '#a' },
    });
    expect(results.results[1]).toMatchObject({
      index: 1,
      command: 'click',
      tabId: 1,
      state: 'ok',
      data: { clicked: '#b' },
    });
  });

  it("keeps one command's failure from touching the others", async () => {
    responder = async (command, params) => {
      if (params.selector === '#missing') {
        throw new Error('Element not found: #missing');
      }
      return mockResultFor(command, params);
    };

    const results = await runBatch([
      { command: 'gettext', tabId: 1, params: { selector: '#a' } },
      { command: 'gettext', tabId: 1, params: { selector: '#missing' } },
      { command: 'gettext', tabId: 1, params: { selector: '#c' } },
    ]);

    expect(results.results.map((r) => r.state)).toEqual(['ok', 'error', 'ok']);
    expect(results.results[1].errCode).toBe('command_failed');
    expect(results.results[1].message).toContain('Element not found');
    // The command after the failure still ran.
    expect(dispatched.map((d) => d.params.selector)).toEqual([
      '#a',
      '#missing',
      '#c',
    ]);
  });

  it('marks the commands it never started as not_started and keeps the results aligned', async () => {
    const results = await runBatch(
      [
        { command: 'gettext', tabId: 1, params: { selector: '#a' } },
        { command: 'gettext', tabId: 1, params: { selector: '#b' } },
        { command: 'gettext', tabId: 1, params: { selector: '#c' } },
      ],
      // A budget this small is over before the first command is dispatched.
      1,
    );

    expect(results.results).toHaveLength(3);
    expect(results.results.every((r) => r.state === 'not_started')).toBe(true);
    expect(dispatched).toHaveLength(0);
  });

  it('reports the command that was still running when the budget ran out as a timeout error', async () => {
    responder = async (command, params) => {
      await sleep(300);
      return mockResultFor(command, params);
    };

    const results = await runBatch(
      [
        { command: 'gettext', tabId: 1, params: { selector: '#a' } },
        { command: 'gettext', tabId: 1, params: { selector: '#b' } },
        { command: 'gettext', tabId: 1, params: { selector: '#c' } },
      ],
      150,
    );

    expect(results.results).toHaveLength(3);
    // A timeout is an error with a dedicated code, not a state of its own:
    // the control plane counts the timed-out commands off `errCode`.
    expect(results.results[0].state).toBe('error');
    expect(results.results[0].errCode).toBe('batch_timeout');
    expect(results.results[1].state).toBe('not_started');
    expect(results.results[2].state).toBe('not_started');
  });

  it('tells the agent when a timed-out command may already have taken effect', async () => {
    responder = async (command, params) => {
      await sleep(300);
      return mockResultFor(command, params);
    };

    const safe = await runBatch(
      [{ command: 'gettext', tabId: 1, params: { selector: '#a' } }],
      150,
    );
    const clicked = await runBatch(
      [{ command: 'click', tabId: 1, params: { selector: '#a' } }],
      150,
    );
    const typed = await runBatch(
      [{ command: 'type', tabId: 1, params: { selector: '#a', text: 'hi' } }],
      150,
    );

    expect(safe.results[0].errCode).toBe('batch_timeout');
    expect(safe.results[0].message).toBe(
      'batch timed out; this command did not complete and can be retried',
    );
    expect(clicked.results[0].errCode).toBe('batch_timeout');
    expect(clicked.results[0].message).toBe(
      'batch timed out; this command may already have taken effect (the click may have gone through, a type may have been entered). Confirm the page state before retrying.',
    );
    expect(typed.results[0].message).toBe(clicked.results[0].message);

    // Every message the extension hands to an agent is English ASCII —
    // nothing else this extension emits carries a non-ASCII byte, and one
    // that did would be a defect a consumer cannot see.
    for (const message of [
      safe.results[0].message,
      clicked.results[0].message,
      typed.results[0].message,
    ]) {
      expect(isAscii(message)).toBe(true);
    }
  });

  it('refuses tab:new, tab:close and a nested batch without running them', async () => {
    const results = await runBatch([
      { command: 'tab:new', tabId: 1, params: { url: 'https://example.com/' } },
      { command: 'tab:close', tabId: 1, params: { tabId: 1 } },
      // Nesting is rejected by the router before the extension ever sees it;
      // the type forbids it, so the test has to cast past the type to reach
      // the runtime check.
      { command: 'batch' } as unknown as BatchCommand,
    ]);

    expect(results.results).toHaveLength(3);
    for (const result of results.results) {
      expect(result.state).toBe('error');
      expect(result.errCode).toBe('forbidden_in_batch');
      // Same rule as the timeout message: agent-facing text is ASCII.
      expect(isAscii(result.message)).toBe(true);
    }
    // None of them ran: no tab was opened, none was closed.
    expect(createdTabs).toHaveLength(0);
    expect(removedTabs).toHaveLength(0);
  });

  it('switches to the tab the member named, not to whichever one was active', async () => {
    // tab:switch reads its target from params.tabId (the shape the CLI and
    // the MCP layer send), while a batch member names its target in the
    // member's tabId. Without the bridge between the two, the command would
    // read an absent target and act on the active tab — silently, and
    // reporting success for a tab it never touched.
    const results = await runBatch([{ command: 'tab:switch', tabId: 7 }]);

    expect(results.results[0]).toMatchObject({ state: 'ok', tabId: 7 });
    expect(updatedTabs).toEqual([7]);
  });

  it('lets a member that names the tab in params win over the member tabId', async () => {
    const results = await runBatch([
      { command: 'tab:switch', tabId: 7, params: { tabId: 9 } },
    ]);

    expect(results.results[0]).toMatchObject({ state: 'ok', tabId: 7 });
    expect(updatedTabs).toEqual([9]);
  });

  it('gives each state only the fields it is allowed to carry', async () => {
    responder = async (command, params) => {
      if (params.selector === '#missing') {
        throw new Error('Element not found: #missing');
      }
      if (params.selector === '#slow') {
        await sleep(300);
      }
      return mockResultFor(command, params);
    };

    const results = await runBatch(
      [
        { command: 'gettext', tabId: 1, params: { selector: '#a' } },
        { command: 'gettext', tabId: 1, params: { selector: '#missing' } },
        { command: 'gettext', tabId: 1, params: { selector: '#slow' } },
        { command: 'gettext', tabId: 1, params: { selector: '#never' } },
      ],
      150,
    );

    // ok: the command's own result, and nothing else.
    expect(results.results[0]).toEqual({
      index: 0,
      command: 'gettext',
      tabId: 1,
      state: 'ok',
      data: { text: '#a' },
    });

    // error: a code and a message, and no data — there is no result to
    // report for a command that failed.
    expect(results.results[1]).toEqual({
      index: 1,
      command: 'gettext',
      tabId: 1,
      state: 'error',
      errCode: 'command_failed',
      message: 'Element not found: #missing',
    });

    // error: the timeout code, so the control plane can count it.
    expect(results.results[2]).toEqual({
      index: 2,
      command: 'gettext',
      tabId: 1,
      state: 'error',
      errCode: 'batch_timeout',
      message:
        'batch timed out; this command did not complete and can be retried',
    });

    // not_started: nothing but the identity and the state. The command
    // never ran, so it has no result and no diagnosis.
    expect(results.results[3]).toEqual({
      index: 3,
      command: 'gettext',
      tabId: 1,
      state: 'not_started',
    });
  });

  it('clamps a declared timeout into what is left of the budget', async () => {
    responder = async (command, params) => mockResultFor(command, params);

    await runBatch(
      [
        {
          command: 'gettext',
          tabId: 1,
          params: { selector: '#a', timeout: 5000 },
        },
      ],
      5000,
    );

    // The batch's own budget is 5s, the command asked for 5s, and the
    // in-page slack is 500ms — so the command gets what is left after the
    // slack, not the whole 5s.
    //
    // "What is left" also subtracts the time the batch already spent, so
    // the exact millisecond moves with the machine. An exact assertion
    // would fail whenever the test host is one millisecond slow, which is
    // a flaky test rather than a signal; the window below pins the value
    // to what it actually means — clamped, and clamped to the slack.
    const clamped = dispatched[0]?.params.timeout as number;
    expect(clamped).toBeLessThanOrEqual(4500);
    expect(clamped).toBeGreaterThan(4000);
  });

  it('never clamps a declared timeout to zero', async () => {
    responder = async (command, params) => mockResultFor(command, params);

    // The budget is shorter than the in-page slack, so the clamp has
    // nothing left to give. Zero would be read downstream as "no timeout
    // declared": the command would fall back to its own default — ten
    // seconds for wait:element, thirty for navigate — and keep running
    // long after the batch gave up, which is the opposite of what the
    // clamp is for.
    await runBatch(
      [
        {
          command: 'gettext',
          tabId: 1,
          params: { selector: '#a', timeout: 5000 },
        },
      ],
      400,
    );

    const timeout = dispatched[0]?.params.timeout;
    expect(typeof timeout).toBe('number');
    expect(timeout as number).toBeGreaterThan(0);
  });

  it('ensures the content script once per tab for a cold tab', async () => {
    await runBatch([
      { command: 'gettext', tabId: 1, params: { selector: '#a' } },
      { command: 'gettext', tabId: 1, params: { selector: '#b' } },
      { command: 'gettext', tabId: 1, params: { selector: '#c' } },
    ]);

    // The first command's optimistic send finds no receiver, injects once,
    // and retries; the second and third commands reuse the same script with
    // no ensure round trip at all.
    expect(injectionCount).toBe(1);
    expect(pingCount).toBe(2);
    expect(dispatched).toHaveLength(3);
  });
});
