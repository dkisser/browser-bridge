// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
export function isLocalhost(host: string): boolean {
  return (
    host === 'localhost' ||
    host === '127.0.0.1' ||
    host === '::1' ||
    host === '[::1]'
  );
}
