// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import type { PolicyState } from '../../policy-state';
import { EmptyState } from '../components/EmptyState';
import type { OriginLevel } from '../policy-actions';
import styles from './panels.module.css';

interface OriginsPanelProps {
  origins: PolicyState['origins'];
  deniedOrigins: PolicyState['deniedOrigins'];
  onRevokeGrant: (origin: string, level: OriginLevel) => void;
  onRemoveDenied: (origin: string) => void;
}

const LEVELS: OriginLevel[] = ['read', 'write'];

// One row per granted level (ADR-0070): a Read grant and a Write grant are
// revoked independently, so revoking one never touches the other. Denied
// origins stay one row — a refusal is not level-scoped.
export function OriginsPanel({
  origins,
  deniedOrigins,
  onRevokeGrant,
  onRemoveDenied,
}: OriginsPanelProps) {
  const grantRows = Object.entries(origins).flatMap(([origin, grant]) =>
    LEVELS.filter((level) => grant[level] !== undefined).map((level) => ({
      origin,
      level,
      scope: grant[level] as 'always' | 'session',
    })),
  );
  const deniedRows = Object.entries(deniedOrigins).map(([origin, scope]) => ({
    origin,
    scope,
  }));

  return (
    <div>
      {grantRows.length === 0 && deniedRows.length === 0 ? (
        <EmptyState text="No origins approved or denied yet." />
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
        </>
      )}
    </div>
  );
}
