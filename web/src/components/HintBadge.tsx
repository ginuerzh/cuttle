import { Tooltip } from 'antd';
import { ScissorOutlined } from '@ant-design/icons';
import type { ReactNode } from 'react';
import { translate as t } from '../i18n';

/** A single-meaning status hint drawn as a glyph, so its width never depends on the locale. */
export function HintBadge({ label, icon }: { label: string; icon: ReactNode }) {
  return (
    <Tooltip title={label}>
      <span
        role="img"
        aria-label={label}
        tabIndex={0}
        style={{ display: 'inline-flex', alignItems: 'center', color: 'var(--gw-warning)' }}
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
