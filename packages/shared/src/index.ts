// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
export type { AuthProvider, AuthResult, AuthToken } from './auth';
export { ApiKeyAuthProvider, NoopAuthProvider } from './auth';
export {
  BUILT_IN_BLOCKED_ENTRIES,
  blocklistHit,
} from './blocklist';
export {
  COMMAND_MANIFEST,
  type CommandMeta,
  commandMeta,
  commandsAtSafety,
  commandsWhere,
  isBatchForbidden,
  isDomCommand,
  isNavigationCommand,
  isTargetInParams,
  type SafetyLevel,
} from './commands';
export {
  LOCAL_HOST,
  LOCAL_WS_PORT,
  MAX_READ_RESULT_CHARS,
  SENSITIVE_FIELD_RECHECK_ERROR,
  WEBSOCKET_PORT,
} from './constants';
export {
  selectorMatchedButEmptyMessage,
  selectorNotFoundMessage,
  textContainerCandidatesHint,
} from './messages';
export type {
  Denial,
  DenyReason,
  Grant,
  GrantCapability,
  OriginGrant,
  OriginGrantScope,
  PermissionMode,
  PolicyContext,
  PolicyDecision,
} from './policy';
export {
  denialKey,
  evaluatePolicy,
  humanDenialMessage,
  isOriginRequestReason,
  isReadOnlyCommand,
  originOf,
  takeoverDenied,
} from './policy';
export type {
  SnapshotFilter,
  SnapshotMeta,
  SnapshotNode,
  SnapshotResult,
  SnapshotRole,
  SnapshotTier,
} from './snapshot';
export {
  DEFAULT_INTERACTIVE_MAX_CHARS,
  DEFAULT_SNAPSHOT_MAX_CHARS,
  defaultMaxCharsForFilter,
  renderSnapshotTree,
} from './snapshot';
export type {
  BatchCommand,
  BatchCommandResult,
  BatchParams,
  BatchResult,
  BrowserConnection,
  BrowserStatus,
  ClickResult,
  CommandPayload,
  CommandResultMap,
  CommandType,
  ContentScriptUnavailableReason,
  DomCommandResult,
  DomCommandType,
  Envelope,
  GethtmlResult,
  GettextResult,
  GrantScopeReport,
  HoverResult,
  OkResult,
  PageinfoResult,
  PolicyStatusResult,
  PostActionFacts,
  ResponsePayload,
  ScreenshotResult,
  ScrollResult,
  SelectResult,
  TabListResultItem,
  TabNewResult,
  TabSwitchResult,
  TypeResult,
  UrlTitleResult,
  ValueReadbackFact,
  WaitElementResult,
} from './types';
export { COMMAND_TYPES } from './types';
export { isLocalhost } from './utils';
