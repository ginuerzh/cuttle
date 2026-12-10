import { Tooltip } from 'antd';
import type { CSSProperties, ReactNode } from 'react';

export type HintTone = 'warning' | 'danger' | 'info' | 'success' | 'muted';

const TONE_COLOR: Record<HintTone, string> = {
  warning: 'var(--gw-warning)',
  danger: 'var(--gw-danger)',
  info: 'var(--gw-info)',
  success: 'var(--gw-success)',
  muted: 'var(--gw-text-muted)',
};

/** A single-meaning status hint drawn as a glyph, so its width never depends on the locale. */
export function HintBadge({
  label,
  icon,
  tone = 'warning',
  style,
  focusable = false,
}: {
  label: string;
  icon: ReactNode;
  tone?: HintTone;
  style?: CSSProperties;
  focusable?: boolean;
}) {
  return (
    <Tooltip title={label}>
      <span
        role="img"
        aria-label={label}
        tabIndex={focusable ? 0 : undefined}
        style={{ display: 'inline-flex', alignItems: 'center', color: TONE_COLOR[tone], ...style }}
      >
        <span aria-hidden="true" style={{ display: 'inline-flex', alignItems: 'center' }}>
          {icon}
        </span>
      </span>
    </Tooltip>
  );
}
