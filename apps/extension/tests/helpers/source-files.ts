// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

// Walk a directory for source files.
//
// Shared by the tests that read sources instead of importing them: the
// modules under test register listeners at import time, so importing them
// from more than one test file makes which file wins depend on the order
// Bun runs them in.

import { readdirSync } from 'node:fs';

/**
 * Every .ts/.tsx under `dir`, recursively.
 *
 * The extension test for a URL is not a spot check: a hardcoded list of
 * known call sites is a list that goes stale the moment a fourth one
 * appears.
 */
export function sourceFilesIn(dir: URL): URL[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    // URL resolution treats a base without a trailing slash as a *file* and
    // replaces its last segment, so the entry lands in the parent directory
    // and the walk silently starts reading the test file itself. It failed
    // loudly here only because the test contains the very literal it hunts
    // for; in a file that did not, it would have swept a directory it was
    // never pointed at and reported success.
    const base = dir.pathname.endsWith('/') ? dir : new URL(`${dir}/`);
    const full = new URL(
      `${entry.name}${entry.isDirectory() ? '/' : ''}`,
      base,
    );
    if (entry.isDirectory()) return sourceFilesIn(full);
    return /\.(ts|tsx)$/.test(entry.name) ? [full] : [];
  });
}
