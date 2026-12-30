// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
// Single owner of per-command metadata: safety level, DOM vs service-worker
// executor, page-context classification, landing facts and batch rules.
// commands.json is also read by the Go contract test so the two languages
// validate against the same list instead of hand-syncing separate arrays.

import manifest from './commands.json';
import type { CommandType } from './types';

export type SafetyLevel = 'observer' | 'read' | 'write' | 'sensitive';

export interface CommandMeta {
  name: string;
  safety: SafetyLevel;
  pageContext: boolean;
  readonly: boolean;
  executor: 'dom' | 'service-worker';
  navigation: boolean;
  landing: boolean;
  hostReporting: boolean;
  batchForbidden: boolean;
  targetInParams: boolean;
  // Whether the command is batchable and acts on a tab, so a batch member
  // needs tab_id. tab:new and tab:close act on a tab too but a batch forbids
  // them, so they are false. The Go batch tool's table is checked against
  // this set (ADR-0075).
  tabScoped: boolean;
}

export const COMMAND_MANIFEST: readonly CommandMeta[] =
  manifest.commands as CommandMeta[];

const BY_NAME = new Map<string, CommandMeta>(
  COMMAND_MANIFEST.map((meta) => [meta.name, meta]),
);

export function commandMeta(name: string): CommandMeta | undefined {
  return BY_NAME.get(name);
}

export function commandsWhere(
  predicate: (meta: CommandMeta) => boolean,
): CommandType[] {
  return COMMAND_MANIFEST.filter(predicate).map(
    (meta) => meta.name as CommandType,
  );
}

export function commandsAtSafety(safety: SafetyLevel): CommandType[] {
  return commandsWhere((meta) => meta.safety === safety);
}

export function isDomCommand(name: string): boolean {
  return BY_NAME.get(name)?.executor === 'dom';
}

export function isNavigationCommand(name: string): boolean {
  return BY_NAME.get(name)?.navigation === true;
}

export function isBatchForbidden(name: string): boolean {
  return BY_NAME.get(name)?.batchForbidden === true;
}

export function isTargetInParams(name: string): boolean {
  return BY_NAME.get(name)?.targetInParams === true;
}
