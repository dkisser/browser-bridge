// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import type { PolicyState } from '../../policy-state';
import { EmptyState } from '../components/EmptyState';
import type {
  CommandType,
  GrantCapability,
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
  const stanceRows = Object.entries(ignoredOrigins).flatMap(
    ([origin, stances]) => stances.map((stance) => ({ origin, ...stance })),
  );

  return (
    <div>
      {grantRows.length === 0 &&
      deniedRows.length === 0 &&
      stanceRows.length === 0 ? (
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
