import {
  BranchesOutlined,
  ClockCircleOutlined,
  LoadingOutlined,
  MinusCircleOutlined,
  MinusOutlined,
  PauseCircleOutlined,
  QuestionCircleOutlined,
  ScissorOutlined,
  StopOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { CSSProperties, ReactNode } from 'react';
import { translate as t } from '../i18n';
import { HintBadge, type HintTone } from './HintBadge';

interface StatusEntry {
  icon: ReactNode;
  tone: HintTone;
  key: string;
}

export const STATUS = {
  truncated: { icon: <ScissorOutlined />, tone: 'warning', key: '已截断' },
  disabled: { icon: <StopOutlined />, tone: 'muted', key: '已禁用' },
  deleted: { icon: <MinusCircleOutlined />, tone: 'danger', key: '已删除' },
  cached: { icon: <ThunderboltOutlined />, tone: 'info', key: '缓存' },
  stale: { icon: <ClockCircleOutlined />, tone: 'warning', key: '旧数据' },
  noTraffic: { icon: <MinusOutlined />, tone: 'muted', key: '无流量' },
  noMarker: { icon: <QuestionCircleOutlined />, tone: 'warning', key: '未见到标记' },
  subagent: { icon: <BranchesOutlined />, tone: 'info', key: '子代理' },
  editing: { icon: <PauseCircleOutlined />, tone: 'warning', key: '编辑模式 · 统计已暂停' },
  applying: { icon: <LoadingOutlined spin />, tone: 'info', key: '应用中…' },
} as const satisfies Record<string, StatusEntry>;

export type StatusName = keyof typeof STATUS;

export function StatusHint({
  name,
  style,
  focusable,
}: {
  name: StatusName;
  style?: CSSProperties;
  focusable?: boolean;
}) {
  const entry = STATUS[name];
  return (
    <HintBadge
      label={t(entry.key)}
      icon={entry.icon}
      tone={entry.tone}
      style={style}
      focusable={focusable}
    />
  );
}

/** The `已截断` hint, kept as a named export for the sites that already use it. */
export function TruncatedHint() {
  return <StatusHint name="truncated" />;
}
