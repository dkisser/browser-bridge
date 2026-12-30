// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import type { Denial, PermissionMode } from './policy';
import type { SnapshotResult } from './snapshot';

export interface Envelope {
  id: string;
  type: 'command' | 'response' | 'event';
  browserId: string;
  payload: unknown;
  timestamp: number;
}

export type BrowserStatus = 'online' | 'idle_wait' | 'offline';

// Runtime list backing CommandType, in one place. The per-command metadata
// (safety level, executor, batch rules, landing facts) lives beside it in
// commands.json; packages/shared/tests/commands.test.ts pins the two together.
export const COMMAND_TYPES = [
  'navigate',
  'goBack',
  'goForward',
  'refresh',
  'tab:list',
  'tab:new',
  'tab:close',
  'tab:switch',
  'click',
  'type',
  'select',
  'scroll',
  'hover',
  'gettext',
  'gethtml',
  'snapshot',
  'screenshot',
  'pageinfo',
  'policy:status',
  'wait:element',
  'wait:navigation',
  'batch',
] as const;

export type CommandType = (typeof COMMAND_TYPES)[number];

export interface CommandPayload {
  command: CommandType;
  tabId: number;
  params: Record<string, unknown>;
}

// Machine-readable reason for a content-script dispatch failure. Defined
// here (rather than in the extension) so the MCP layer can branch on it
// without importing extension code. Keep in sync with
// `ContentScriptUnavailableReason` in `apps/extension/src/content-bridge.ts`.
export type ContentScriptUnavailableReason =
  | 'tab_not_found'
  | 'restricted_page'
  | 'injection_failed'
  | 'no_listener';

export interface ResponsePayload {
  status: 'ok' | 'error';
  data?: unknown;
  error?: string;
  message?: string;
  // Structured policy denial (ADR-0008). Present alongside status 'error'
  // when the extension's policy gate rejected the command; `error` carries
  // the machine-readable DenyReason for clients that only read strings.
  denied?: Denial;
  // Structured content-script dispatch failure. Set when the SW tried to
  // send a command to a content script and the underlying chrome.tabs API
  // rejected for one of the reasons above. `error` / `message` carry the
  // human-readable text; MCP tools should branch on `reason` for recovery
  // hints (see `withRecoveryHint` in the Go control plane, internal/http).
  reason?: ContentScriptUnavailableReason;
}

// Command result contracts. These are the single source of truth for the
// shape each command's `data` payload: the extension handlers are annotated
// against CommandResultMap, and MCP tools read `data` through these types.
// Keep them in sync with the extension handlers — tsc enforces both sides.
export interface OkResult {
  ok: true;
}

export interface UrlTitleResult {
  url?: string;
  title?: string;
}

export interface GettextResult {
  text: string | null;
}

export interface GethtmlResult {
  html: string;
}

export interface ScreenshotResult {
  dataUrl: string;
}

export interface PageinfoResult {
  id?: number;
  url?: string;
  title?: string;
  active: boolean;
}

// One level of an Origin grant as the read-only policy query reports it
// (ADR-0074): `none` when the origin has no grant for that level, otherwise
// the scope the human granted (ADR-0070). The name says "scope" because
// `level` in the domain vocabulary is read or write, not session/always.
export type GrantScopeReport = 'none' | 'session' | 'always';

// The answer of `policy:status`: the origin's standing grant levels and the
// current Permission mode, read from the extension — the only holder of
// policy state. Read-only: asking this changes no grant and no mode.
export interface PolicyStatusResult {
  origin: string;
  read: GrantScopeReport;
  write: GrantScopeReport;
  permissionMode: PermissionMode;
}

export interface TabListResultItem {
  id?: number;
  url?: string;
  title?: string;
  active: boolean;
  windowId: number;
  // True when the tab sits in the window's "browser-bridge" tab group
  // (ADR-0014). Visual organization only — not a trust signal.
  inAgentGroup: boolean;
}

export interface TabNewResult {
  id?: number;
  url?: string;
}

export interface TabSwitchResult {
  id?: number;
  url?: string;
  title?: string;
}

// What an element-addressing command observed in the page at response time
// (ADR-0067). An observation, not a verdict: navigation commits
// asynchronously, so an unchanged URL does not mean the action failed, and an
// intact target does not mean the result is correct.
export interface PostActionFacts {
  // The URL differed before the action and at response time.
  url_changed: boolean;
  // The target was still in the document with its Target semantics unchanged.
  target_intact: boolean;
}

// type and select also report whether the value they wrote read back from
// the control at response time: a masked or rejecting control can hold
// something other than the value that was written.
export interface ValueReadbackFact {
  value_read_back: boolean;
}

export interface ClickResult extends PostActionFacts {
  clicked: string;
}

export interface TypeResult extends PostActionFacts, ValueReadbackFact {
  typed: string;
}

export interface SelectResult extends PostActionFacts, ValueReadbackFact {
  selected: string;
}

export interface ScrollResult {
  scrolled: true;
}

export interface HoverResult {
  hovered: string;
}

export interface WaitElementResult {
  found: true;
  selector: string;
}

// A batch is one round trip carrying N commands that do not depend on each
// other (ADR-0045). The extension runs them in order and answers with one
// result per command, so the results array is parallel to the request's
// `commands` array: same length, same order, `index` matching position.
//
// `command` excludes 'batch' so a batch cannot nest. The router rejects
// nesting before the request ever reaches the extension, and the type keeps
// the extension from being asked to run one.
export interface BatchCommand {
  command: Exclude<CommandType, 'batch'>;
  tabId?: number;
  params?: Record<string, unknown>;
}

export interface BatchParams {
  budgetMs?: number;
  commands: BatchCommand[];
}

// The three states a command inside a batch can end in. They exist because
// "no result" is not one thing: a command that ran and failed, and a command
// that never started, are different facts, and an agent retrying needs to
// tell them apart.
//
// A command that was still running when the budget ran out is an `error`
// with `errCode: 'batch_timeout'`, not a state of its own — the timeout is
// a reason the command failed, and the reason is what a consumer branches
// on.
//
// The `stored` state (the result was too large to return and was written to
// a file) is added by the control plane, which is the side that decides
// what to store; the extension never produces it, but a consumer of the
// answer has to be able to read it.
export interface BatchCommandResult {
  index: number;
  command: string;
  tabId?: number;
  state: 'ok' | 'error' | 'not_started' | 'stored';
  data?: unknown;
  errCode?: string;
  message?: string;
  // file and sizeChars are set instead of data when the result was too
  // large to return and was written to a file.
  file?: string;
  sizeChars?: number;
}

// What the extension answers with: one result per member.
//
// The control plane adds its own counts to the answer on the way back to the
// caller (how many succeeded, how many timed out, how many were stored in a
// file because they were too large to return). The extension has no way to
// compute them, so they are optional here — but a consumer of the answer
// reads them, and `bridge batch --json` prints them, so the shape has to
// declare them.
export interface BatchResult {
  results: BatchCommandResult[];
  completed?: number;
  errored?: number;
  timedOut?: number;
  notStarted?: number;
  stored?: number;
}

export interface CommandResultMap {
  batch: BatchResult;
  navigate: UrlTitleResult;
  // Landing commands answer with the URL that resulted, not a bare ok. The
  // control plane records a tab's site from these, and keeps the previous
  // site's card armed when a landing names no site — so `{ok: true}` left a
  // tab attributed to the site the agent had just left, and the next snapshot
  // reported that card as stale. Matches navigate and wait:navigation.
  goBack: UrlTitleResult;
  goForward: UrlTitleResult;
  refresh: UrlTitleResult;
  'tab:list': TabListResultItem[];
  'tab:new': TabNewResult;
  'tab:close': OkResult;
  'tab:switch': TabSwitchResult;
  click: ClickResult;
  type: TypeResult;
  select: SelectResult;
  scroll: ScrollResult;
  hover: HoverResult;
  gettext: GettextResult;
  gethtml: GethtmlResult;
  // A snapshot is observation only: the context shape ADR-0061 produced is
  // gone, and the union no longer offers a mode the extension cannot send.
  snapshot: SnapshotResult & { documentId: string };
  screenshot: ScreenshotResult;
  pageinfo: PageinfoResult;
  'policy:status': PolicyStatusResult;
  'wait:element': WaitElementResult;
  'wait:navigation': UrlTitleResult;
}

export type DomCommandType =
  | 'click'
  | 'type'
  | 'select'
  | 'scroll'
  | 'hover'
  | 'gettext'
  | 'gethtml'
  | 'snapshot'
  | 'wait:element';

export type DomCommandResult = CommandResultMap[DomCommandType];

export interface BrowserConnection {
  browserId: string;
  userId: string;
  status: BrowserStatus;
  lastSeen: number;
}
