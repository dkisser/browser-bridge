// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT

import { useEffect, useState } from 'react';
import { clearReminder, REMINDER_PERMISSION } from '../../approval-reminders';
import { toErrorMessage } from '../format';

const INTRO_SHOWN = 'approvalReminderIntroShown';

export function useApprovalReminders(
  paired: boolean,
  onError: (message: string) => void,
) {
  // The optional permission is the switch. Keep all open panels in sync,
  // including when Chrome revokes it outside the extension.
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [busy, setBusy] = useState(false);
  const [showIntro, setShowIntro] = useState(false);
  const [pinned, setPinned] = useState(true);

  useEffect(() => {
    let disposed = false;
    const refresh = () => {
      void chrome.permissions
        .contains(REMINDER_PERMISSION)
        .then((granted) => {
          if (disposed) return;
          setEnabled(granted);
          if (granted) setShowIntro(false);
        })
        .catch((error: unknown) => onError(toErrorMessage(error)));
    };
    // @types/chrome 0.0.268 only declares addListener for these two events.
    const events = [
      chrome.permissions.onAdded,
      chrome.permissions.onRemoved,
    ] as chrome.events.Event<
      (permissions: chrome.permissions.Permissions) => void
    >[];
    for (const event of events) event.addListener(refresh);
    refresh();
    return () => {
      disposed = true;
      for (const event of events) event.removeListener(refresh);
    };
  }, [onError]);

  useEffect(() => {
    if (!paired || enabled !== false) return;
    let disposed = false;
    void chrome.storage.local
      .get(INTRO_SHOWN)
      .then(async (stored) => {
        if (stored[INTRO_SHOWN]) return;
        const settings = await chrome.action.getUserSettings();
        if (disposed) return;
        setPinned(settings.isOnToolbar);
        setShowIntro(true);
        await chrome.storage.local.set({ [INTRO_SHOWN]: true });
      })
      .catch((error: unknown) => onError(toErrorMessage(error)));
    return () => {
      disposed = true;
    };
  }, [paired, enabled, onError]);

  const change = async (desired: boolean) => {
    if (busy || enabled === null) return;
    setBusy(true);
    setShowIntro(false);
    try {
      if (desired) {
        // Request directly from the button gesture, before any other await.
        setEnabled(await chrome.permissions.request(REMINDER_PERMISSION));
      } else {
        // clear() is inaccessible once the permission has gone.
        await clearReminder().catch(console.warn);
        await chrome.permissions.remove(REMINDER_PERMISSION);
        setEnabled(await chrome.permissions.contains(REMINDER_PERMISSION));
      }
    } catch (error) {
      onError(toErrorMessage(error));
    } finally {
      setBusy(false);
    }
  };

  return {
    enabled: enabled === true,
    disabled: busy || enabled === null,
    showIntro: paired && showIntro,
    pinned,
    dismissIntro: () => setShowIntro(false),
    change,
  };
}
