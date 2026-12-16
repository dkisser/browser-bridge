// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { type Denial, humanDenialMessage } from '@browser-bridge/shared';

// A policy refusal thrown inside the service worker. Carries the structured
// denial so the message handler can send the full `{status:'error', denial}`
// envelope rather than a bare string.
export class PolicyDeniedError extends Error {
  readonly denial: Denial;

  constructor(denial: Denial) {
    super(humanDenialMessage(denial));
    this.name = 'PolicyDeniedError';
    this.denial = denial;
  }
}
