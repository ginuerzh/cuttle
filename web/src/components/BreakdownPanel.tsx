import { Button, Card, Segmented, Select, Tag, Typography } from 'antd';
import { useState } from 'react';
import type { BreakdownDimension, BreakdownResponse } from '../api/types';
import { translate as t } from '../i18n';
import { formatDurationMs } from '../time';
import { useIsMobile } from './useIsMobile';

export interface BreakdownPanelProps {
  groupBy: BreakdownDimension;
  onGroupByChange: (dim: BreakdownDimension) => void;
  data?: BreakdownResponse;
  loading?: boolean;
  failed?: boolean;
  activeKey?: string;
  onSelectKey: (dim: BreakdownDimension, key: string) => void;
}

const DIMENSIONS: Array<{ value: BreakdownDimension; label: string }> = [
  { value: 'node', label: '节点' },
  { value: 'provider', label: '提供商' },
  { value: 'route', label: '路由' },
  { value: 'client_model', label: '请求模型' },
  { value: 'gateway_key', label: '访问密钥' },
  { value: 'finish_reason', label: '结束原因' },
  { value: 'error_class', label: '错误分类' },
];

export function BreakdownPanel({
  groupBy,
  onGroupByChange,
  data,
  loading,
  failed,
  activeKey,
  onSelectKey,
}: BreakdownPanelProps) {
  const isMobile = useIsMobile();
  const [collapsed, setCollapsed] = useState(false);

  const dimOptions = DIMENSIONS.map((d) => ({ value: d.value, label: t(d.label) }));
  const items = data?.items ?? [];
  const total = Math.max(1, data?.kpi.requests ?? items.reduce((s, i) => s + i.requests, 0));

  return (
    <Card
      size="small"
      data-role="breakdown-panel"
      title={
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, flexWrap: 'wrap' }}>
          <span>{t('维度分布')}</span>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            {!collapsed ? (
              isMobile ? (
                <Select
                  size="small"
                  value={groupBy}
                  options={dimOptions}
                  onChange={(v) => onGroupByChange(v as BreakdownDimension)}
                  style={{ minWidth: 112 }}
                />
              ) : (
                <Segmented
                  size="small"
                  value={groupBy}
                  options={dimOptions}
                  onChange={(v) => onGroupByChange(v as BreakdownDimension)}
                />
              )
            ) : null}
            <Button type="link" size="small" onClick={() => setCollapsed((v) => !v)} style={{ paddingInline: 4 }}>
              {collapsed ? t('展开') : t('收起')}
            </Button>
          </div>
        </div>
      }
      styles={{ body: collapsed ? { display: 'none' } : { padding: '8px 12px' } }}
    >
      {failed ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('维度分布加载失败')}
        </Typography.Text>
      ) : loading && items.length === 0 ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('加载中…')}
        </Typography.Text>
      ) : items.length === 0 ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('当前筛选下无分组数据')}
        </Typography.Text>
      ) : (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          {items.map((item) => {
            const pct = Math.min(100, (item.requests / total) * 100);
            const clickable = item.key !== '';
            const isActive = clickable && activeKey != null && activeKey !== '' && activeKey === item.key;
            const displayLabel = item.label || item.key || '—';
            const rowStyle = {
              position: 'relative' as const,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 8,
              width: '100%',
              padding: '6px 10px',
              borderRadius: 6,
              border: isActive ? '1px solid #0ea5e9' : '1px solid #e2e8f0',
              background: isActive ? 'rgba(14,165,233,0.08)' : 'transparent',
              cursor: clickable ? 'pointer' : 'default',
              textAlign: 'left' as const,
              overflow: 'hidden',
            };
            const rowContent = (
              <>
                <span
                  aria-hidden="true"
                  style={{
                    position: 'absolute',
                    inset: 0,
                    width: `${pct}%`,
                    background: isActive ? 'rgba(14,165,233,0.16)' : 'rgba(148,163,184,0.14)',
                    pointerEvents: 'none',
                  }}
                />
                <span
                  style={{
                    position: 'relative',
                    fontSize: 12,
                    fontWeight: isActive ? 600 : 500,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {displayLabel}
                </span>
                <span style={{ position: 'relative', display: 'flex', alignItems: 'center', gap: 8, flexShrink: 0, fontSize: 12 }}>
                  <span>{`${item.requests} (${pct.toFixed(0)}%)`}</span>
                  {item.errors > 0 ? (
                    <Tag color="red" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                      {t('{count} 错误', { count: item.errors })}
                    </Tag>
                  ) : null}
                  {item.avgTtftMs != null ? (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {`TTFT ${formatDurationMs(item.avgTtftMs)}`}
                    </Typography.Text>
                  ) : null}
                </span>
              </>
            );
            return clickable ? (
              <button
                key={item.key}
                type="button"
                data-breakdown-key={item.key}
                data-active={isActive ? '1' : '0'}
                onClick={() => onSelectKey(groupBy, item.key)}
                style={rowStyle}
              >
                {rowContent}
              </button>
            ) : (
              <div
                key="__empty__"
                data-breakdown-key=""
                data-active="0"
                style={rowStyle}
              >
                {rowContent}
              </div>
            );
          })}
          {data?.others ? (
            <div
              data-breakdown-others="1"
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                padding: '4px 10px',
                fontSize: 12,
                color: '#64748b',
              }}
            >
              <span>{t('其他')}</span>
              <span>
                {`${data.others.requests} (${Math.min(100, (data.others.requests / total) * 100).toFixed(0)}%)`}
                {data.others.avgTtftMs != null ? ` · TTFT ${formatDurationMs(data.others.avgTtftMs)}` : ''}
              </span>
            </div>
          ) : null}
        </div>
      )}
    </Card>
  );
}
