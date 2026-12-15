// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
import styles from './GlassSwitch.module.css';

interface GlassSwitchProps {
  checked: boolean;
  onChange: (desired: boolean) => void;
  label: string;
  ariaLabel?: string;
  title?: string;
  engaged?: boolean;
  disabled?: boolean;
  className?: string;
}

// Tactile pill switch. `engaged` adds the design.md takeover glow: a
// red/amber breathing border highlight instead of the reference HTML's
// emerald glow (design.md wins on conflict).
export function GlassSwitch({
  checked,
  onChange,
  label,
  ariaLabel,
  title,
  engaged = false,
  disabled = false,
  className,
}: GlassSwitchProps) {
  return (
    <label
      className={className ? `${styles.switch} ${className}` : styles.switch}
      title={title}
    >
      <span className={styles.label}>{label}</span>
      <input
        type="checkbox"
        className={styles.input}
        checked={checked}
        disabled={disabled}
        aria-label={ariaLabel ?? label}
        onChange={(event) => onChange(event.target.checked)}
      />
      <span
        // The "on" visual state is driven by the sibling selector
        // `.input:checked + .track` in GlassSwitch.module.css, so no class
        // is added here. The optional `engaged` class adds the takeover
        // breathing glow on top of the on-state color.
        className={`${styles.track}${
          engaged && checked ? ` ${styles.engaged}` : ''
        }`}
        aria-hidden="true"
      >
        <span className={styles.thumb} />
      </span>
    </label>
  );
}
