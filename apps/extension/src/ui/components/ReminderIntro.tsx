// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import styles from '../panels/panels.module.css';

interface ReminderIntroProps {
  pinned: boolean;
  onEnable: () => void;
  onDismiss: () => void;
}

export function ReminderIntro({
  pinned,
  onEnable,
  onDismiss,
}: ReminderIntroProps) {
  return (
    <aside className={styles.card} aria-labelledby="reminder-intro">
      <div className={styles.cardTitle} id="reminder-intro">
        Get notified about approvals
      </div>
      <div className={styles.cardMsg}>
        Get a desktop notification when an agent needs your permission.
        {!pinned &&
          ' Pin Browser Bridge in Chrome’s Extensions menu to see the badge in your toolbar.'}
      </div>
      <div className={styles.cardActions}>
        <button
          type="button"
          className={styles.enableNotifications}
          onClick={onEnable}
        >
          Enable notifications
        </button>
        <button
          type="button"
          className={styles.actionNeutral}
          onClick={onDismiss}
        >
          Not now
        </button>
      </div>
    </aside>
  );
}
