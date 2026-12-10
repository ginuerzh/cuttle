import { Tooltip } from 'antd';
import { ScissorOutlined } from '@ant-design/icons';
import type { CSSProperties, ReactNode } from 'react';
import { translate as t } from '../i18n';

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
}: {
  label: string;
  icon: ReactNode;
  tone?: HintTone;
  style?: CSSProperties;
}) {
  return (
    <Tooltip title={label}>
      <span
        role="img"
        aria-label={label}
        tabIndex={0}
        style={{ display: 'inline-flex', alignItems: 'center', color: TONE_COLOR[tone], ...style }}
      >
        <span aria-hidden="true" style={{ display: 'inline-flex', alignItems: 'center' }}>
          {icon}
        </span>
      </span>
    </Tooltip>
  );
}

/** The `已截断` hint; the glyph is shared so every call site looks the same. */
export function TruncatedHint() {
  return <HintBadge label={t('已截断')} icon={<ScissorOutlined />} />;
}
