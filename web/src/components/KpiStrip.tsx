import { Card, Skeleton, Tag, Typography } from 'antd';
import type { WindowKPI } from '../api/types';
import { translate as t } from '../i18n';
import { formatDurationMs, formatTokenRate } from '../time';
import { useIsMobile } from './useIsMobile';

export interface KpiStripProps {
  kpi?: WindowKPI;
  previous?: WindowKPI;
  loading?: boolean;
  failed?: boolean;
  onPivotErrors?: () => void;
  onPivotTruncated?: () => void;
  onPivotEarlyFinish?: () => void;
}

function formatCompact(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

function formatPct(rate: number): string {
  return `${(rate * 100).toFixed(1)}%`;
}

function renderDelta(
  current: number | undefined,
  prev: number | undefined,
  higherIsBetter: boolean,
  unit: 'pct' | 'pp' = 'pct',
) {
  if (current == null || prev == null) return null;
  if (unit === 'pp') {
    const diff = (current - prev) * 100;
    if (Math.abs(diff) < 0.05) return null;
    const good = higherIsBetter ? diff > 0 : diff < 0;
    return (
      <Tag color={good ? 'green' : 'red'} style={{ marginInlineEnd: 0, fontSize: 11 }}>
        {`${diff > 0 ? '+' : ''}${diff.toFixed(1)}pp`}
      </Tag>
    );
  }
  if (prev === 0) return null;
  const pct = ((current - prev) / prev) * 100;
  if (Math.abs(pct) < 0.5) return null;
  const good = higherIsBetter ? pct > 0 : pct < 0;
  return (
    <Tag color={good ? 'green' : 'red'} style={{ marginInlineEnd: 0, fontSize: 11 }}>
      {`${pct > 0 ? '+' : ''}${pct.toFixed(0)}%`}
    </Tag>
  );
}

export function KpiStrip({
  kpi,
  previous,
  loading,
  failed,
  onPivotErrors,
  onPivotTruncated,
  onPivotEarlyFinish,
}: KpiStripProps) {
  const isMobile = useIsMobile();

  if (failed) {
    return (
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {t('指标概览加载失败')}
      </Typography.Text>
    );
  }

  if (loading && !kpi) {
    return (
      <div
        style={{
          display: 'grid',
          gridTemplateColumns: isMobile ? 'repeat(2, minmax(0, 1fr))' : 'repeat(4, minmax(0, 1fr))',
          gap: 12,
        }}
      >
        {[0, 1, 2, 3].map((i) => (
          <Card key={i} size="small">
            <Skeleton active paragraph={{ rows: 1 }} title={{ width: '50%' }} />
          </Card>
        ))}
      </div>
    );
  }

  if (!kpi) return null;

  const totalTokens = kpi.inputTokens + kpi.outputTokens;
  const amp = kpi.requests > 0 ? kpi.totalAttempts / kpi.requests : 1;

  return (
    <div
      data-role="kpi-strip"
      style={{
        display: 'grid',
        gridTemplateColumns: isMobile ? 'repeat(2, minmax(0, 1fr))' : 'repeat(4, minmax(0, 1fr))',
        gap: 12,
      }}
    >
      <Card size="small" styles={{ body: { padding: '10px 12px' } }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('请求与错误率')}
          </Typography.Text>
          {renderDelta(
            kpi.requests > 0 ? kpi.errorRate : undefined,
            previous && previous.requests > 0 ? previous.errorRate : undefined,
            false,
            'pp',
          )}
        </div>
        <div style={{ fontSize: 20, fontWeight: 600, lineHeight: 1.25 }}>
          {formatCompact(kpi.requests)}
          <Typography.Text
            type={kpi.errors > 0 ? 'danger' : 'secondary'}
            style={{ fontSize: 13, fontWeight: 500, marginLeft: 8 }}
          >
            {formatPct(kpi.errorRate)}
          </Typography.Text>
        </div>
        <div style={{ marginTop: 4, fontSize: 12 }}>
          <Typography.Link
            data-pivot="errors"
            onClick={onPivotErrors}
            disabled={!onPivotErrors || kpi.errors === 0}
          >
            {t('{count} 错误', { count: kpi.errors })}
          </Typography.Link>
        </div>
      </Card>

      <Card size="small" styles={{ body: { padding: '10px 12px' } }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('TTFT P95 / 吞吐')}
          </Typography.Text>
          {renderDelta(kpi.ttftP95Ms, previous?.ttftP95Ms, false, 'pct')}
        </div>
        <div style={{ fontSize: 20, fontWeight: 600, lineHeight: 1.25 }}>
          {kpi.ttftP95Ms != null ? formatDurationMs(kpi.ttftP95Ms) : '—'}
        </div>
        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
          {`P50 ${kpi.ttftP50Ms != null ? formatDurationMs(kpi.ttftP50Ms) : '—'} · ${kpi.tps != null ? formatTokenRate(kpi.tps) : '—'}`}
        </Typography.Text>
      </Card>

      <Card size="small" styles={{ body: { padding: '10px 12px' } }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('Token 与缓存命中')}
          </Typography.Text>
          {renderDelta(
            kpi.inputTokens > 0 ? kpi.cacheHitRate : undefined,
            previous && previous.inputTokens > 0 ? previous.cacheHitRate : undefined,
            true,
            'pp',
          )}
        </div>
        <div style={{ fontSize: 20, fontWeight: 600, lineHeight: 1.25 }}>
          {formatCompact(totalTokens)}
          <Typography.Text type="secondary" style={{ fontSize: 13, fontWeight: 500, marginLeft: 8 }}>
            {kpi.inputTokens > 0 ? formatPct(kpi.cacheHitRate) : '—'}
          </Typography.Text>
        </div>
        <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 4 }}>
          {`In ${formatCompact(kpi.inputTokens)} · Out ${formatCompact(kpi.outputTokens)}`}
        </Typography.Text>
      </Card>

      <Card size="small" styles={{ body: { padding: '10px 12px' } }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 4 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('重试与质量异常')}
          </Typography.Text>
        </div>
        <div style={{ fontSize: 20, fontWeight: 600, lineHeight: 1.25 }}>
          {`${amp.toFixed(2)}×`}
          <Typography.Text type="secondary" style={{ fontSize: 12, fontWeight: 400, marginLeft: 8 }}>
            {t('{count} 重试', { count: kpi.retriedRequests })}
          </Typography.Text>
        </div>
        <div style={{ marginTop: 4, fontSize: 12, display: 'flex', gap: 10 }}>
          <Typography.Link
            data-pivot="truncated"
            onClick={onPivotTruncated}
            disabled={!onPivotTruncated || kpi.truncated === 0}
          >
            {t('{count} 截断', { count: kpi.truncated })}
          </Typography.Link>
          <Typography.Link
            data-pivot="early"
            onClick={onPivotEarlyFinish}
            disabled={!onPivotEarlyFinish || kpi.earlyFinish === 0}
          >
            {t('{count} 早停', { count: kpi.earlyFinish })}
          </Typography.Link>
        </div>
      </Card>
    </div>
  );
}
