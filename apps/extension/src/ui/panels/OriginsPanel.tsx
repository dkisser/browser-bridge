// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import { type KeyboardEvent, useState } from 'react';
import type { PolicyState } from '../../policy-state';
import { EmptyState } from '../components/EmptyState';
import type {
  CommandType,
  GrantCapability,
  OriginGrantScope,
  OriginLevel,
} from '../policy-actions';
import styles from './panels.module.css';

interface OriginsPanelProps {
  origins: PolicyState['origins'];
  deniedOrigins: PolicyState['deniedOrigins'];
  ignoredOrigins: PolicyState['ignoredOrigins'];
  onRevokeGrant: (origin: string, level: OriginLevel) => void;
  onRemoveDenied: (origin: string) => void;
  onRevokeStance: (
    origin: string,
    command: CommandType,
    capability: GrantCapability,
  ) => void;
  onAddGrant: (
    origin: string,
    level: OriginLevel,
    scope: OriginGrantScope,
  ) => void;
}

const LEVELS: OriginLevel[] = ['read', 'write'];

// One row per granted level (ADR-0070): a Read grant and a Write grant are
// revoked independently, so revoking one never touches the other. Denied
// origins stay one row — a refusal is not level-scoped. Dismissed stances
// (ADR-0072) get one row each, keyed on (origin, command, capability), and
// revoking one makes that request ask again.
export function OriginsPanel({
  origins,
  deniedOrigins,
  ignoredOrigins,
  onRevokeGrant,
  onRemoveDenied,
  onRevokeStance,
  onAddGrant,
}: OriginsPanelProps) {
  const [grantOrigin, setGrantOrigin] = useState('');
  // Least-privilege defaults: one click adds read for this session, never a
  // standing write the human did not ask for.
  const [grantLevel, setGrantLevel] = useState<OriginLevel>('read');
  const [grantScope, setGrantScope] = useState<OriginGrantScope>('session');

  const submitGrant = (): void => {
    const origin = grantOrigin.trim();
    if (origin === '') return;
    onAddGrant(origin, grantLevel, grantScope);
  };

  const handleOriginKeyDown = (
    event: KeyboardEvent<HTMLInputElement>,
  ): void => {
    if (event.key === 'Enter') submitGrant();
  };

  const grantRows = Object.entries(origins).flatMap(([origin, grant]) =>
    LEVELS.filter((level) => grant[level] !== undefined).map((level) => ({
      origin,
      level,
      scope: grant[level] as OriginGrantScope,
    })),
  );
  const deniedRows = Object.entries(deniedOrigins).map(([origin, scope]) => ({
    origin,
    scope,
  }));
  const stanceRows = Object.entries(ignoredOrigins).flatMap(
    ([origin, stances]) => stances.map((stance) => ({ origin, ...stance })),
  );

  return (
    <div>
      <h2 className={styles.panelHeading}>Add grant</h2>
      <div className={styles.addRow}>
        <input
          type="text"
          aria-label="Origin to grant"
          placeholder="https://example.com"
          value={grantOrigin}
          onChange={(event) => setGrantOrigin(event.target.value)}
          onKeyDown={handleOriginKeyDown}
        />
      </div>
      <div className={styles.addRow}>
        <select
          aria-label="Grant level"
          value={grantLevel}
          onChange={(event) => setGrantLevel(event.target.value as OriginLevel)}
        >
          <option value="read">Read</option>
          <option value="write">Write</option>
        </select>
        <select
          aria-label="Grant scope"
          value={grantScope}
          onChange={(event) =>
            setGrantScope(event.target.value as OriginGrantScope)
          }
        >
          <option value="session">This session</option>
          <option value="always">Always</option>
        </select>
        <button
          type="button"
          className={styles.addButton}
          onClick={submitGrant}
        >
          Add grant
        </button>
      </div>
      <div className={styles.divider} />
      {grantRows.length === 0 &&
      deniedRows.length === 0 &&
      stanceRows.length === 0 ? (
        <EmptyState text="No origins granted, denied or dismissed yet." />
      ) : (
        <>
          {grantRows.map((entry) => (
            <div
              key={`grant:${entry.origin}:${entry.level}`}
              className={styles.row}
            >
              <div
                className={styles.rowLabel}
                title={`${entry.origin} — ${entry.level} (${entry.scope})`}
              >
                {entry.origin} — {entry.level} ({entry.scope})
              </div>
              <button
                type="button"
                className={styles.rowButton}
                aria-label={`Revoke ${entry.level} grant for ${entry.origin}`}
                onClick={() => onRevokeGrant(entry.origin, entry.level)}
              >
                Revoke
              </button>
            </div>
          ))}
          {deniedRows.map((entry) => (
            <div key={`denied:${entry.origin}`} className={styles.row}>
              <div
                className={styles.rowLabelDenied}
                title={`${entry.origin} (${entry.scope})`}
              >
                {entry.origin} ({entry.scope})
              </div>
              <button
                type="button"
                className={styles.rowButton}
                aria-label={`Remove denial for ${entry.origin}`}
                onClick={() => onRemoveDenied(entry.origin)}
              >
                Remove
              </button>
            </div>
          ))}
          {stanceRows.map((entry) => (
            <div
              key={`stance:${entry.origin}:${entry.command}:${entry.capability}`}
              className={styles.row}
            >
              <div
                className={styles.rowLabel}
                title={`${entry.origin} — ${entry.command} (${entry.capability})`}
              >
                {entry.origin} — {entry.command} ({entry.capability})
              </div>
              <button
                type="button"
                className={styles.rowButton}
                aria-label={`Revoke dismissal for ${entry.origin} ${entry.command} (${entry.capability})`}
                onClick={() =>
                  onRevokeStance(entry.origin, entry.command, entry.capability)
                }
              >
                Revoke
              </button>
            </div>
          ))}
        </>
      )}
    </div>
  );
}
