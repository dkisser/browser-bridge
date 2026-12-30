// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { describe, expect, it } from 'bun:test';
import {
  COMMAND_MANIFEST,
  commandsAtSafety,
  isBatchForbidden,
  isDomCommand,
  isNavigationCommand,
  isTargetInParams,
} from '../src/commands';
import { COMMAND_TYPES } from '../src/types';

describe('command manifest', () => {
  it('classifies every CommandType exactly once', () => {
    const names = COMMAND_MANIFEST.map((entry) => entry.name);
    expect([...names].sort()).toEqual([...COMMAND_TYPES].sort());
    expect(new Set(names).size).toBe(names.length);
  });

  it('assigns every command exactly one safety level', () => {
    const classified = [
      ...commandsAtSafety('observer'),
      ...commandsAtSafety('read'),
      ...commandsAtSafety('write'),
      ...commandsAtSafety('sensitive'),
    ];
    expect(classified.sort()).toEqual([...COMMAND_TYPES].sort());
  });

  it('declares tabScoped as a boolean on every entry', () => {
    for (const entry of COMMAND_MANIFEST) {
      expect(typeof entry.tabScoped).toBe('boolean');
    }
  });

  it('keeps the execution and batch facts the extension relies on', () => {
    expect(isDomCommand('snapshot')).toBe(true);
    expect(isDomCommand('navigate')).toBe(false);
    expect(isNavigationCommand('navigate')).toBe(true);
    expect(isNavigationCommand('snapshot')).toBe(false);
    expect(isBatchForbidden('tab:new')).toBe(true);
    expect(isBatchForbidden('gettext')).toBe(false);
    expect(isTargetInParams('tab:close')).toBe(true);
    expect(isTargetInParams('click')).toBe(false);
    // Unknown wire commands fail closed rather than throwing.
    expect(isDomCommand('not-a-command')).toBe(false);
  });
});
