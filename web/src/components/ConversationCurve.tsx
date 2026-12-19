import { Alert, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import type { ConversationTurn } from '../api/types';
import { buildTurnBars, turnAxisTicks } from '../charts/conversationCurve';
import { formatCount } from '../format';
import { translate as t } from '../i18n';
import { formatClock, formatDurationMs } from '../time';

const CHART_HEIGHT = 96;
const TOP_PAD = 18;
const AXIS_HEIGHT = 18;
const MAX_SLOT_WIDTH = 22;
const MIN_SLOT_WIDTH = 4;

/**
 * Pure inline SVG per-turn context growth curve (T1..Tn) with stacked
 * cached/fresh-input/output bars, compaction badges, out-of-window dimming,
 * fixed-height readout bar (zero layout shift on hover), and click-through.
 */
export function ConversationCurve({
  turns,
  truncatedTurns,
  selectedRequestId,
  onSelectTurn,
}: {
  turns: ConversationTurn[];
  truncatedTurns?: boolean;
  selectedRequestId?: string;
  onSelectTurn: (requestId: string) => void;
}) {
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const [containerWidth, setContainerWidth] = useState(0);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const update = () => setContainerWidth(el.clientWidth || 0);
    update();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    if (el.scrollWidth > el.clientWidth) {
      el.scrollLeft = el.scrollWidth;
    }
  }, [turns.length, containerWidth]);

  useEffect(() => {
    setHoverIdx(null);
  }, [turns]);

  if (turns.length === 0) {
    return <Typography.Text type="secondary">{t('暂无轮次数据')}</Typography.Text>;
  }

  const bars = buildTurnBars(turns);
  const maxTotal = Math.max(1, ...bars.map((b) => b.total));
  const plotHeight = CHART_HEIGHT - TOP_PAD;
  const targetWidth = containerWidth > 0 ? containerWidth : 340;
  const fitSlot = targetWidth / Math.max(1, bars.length);
  const SLOT_WIDTH = Math.min(MAX_SLOT_WIDTH, Math.max(MIN_SLOT_WIDTH, fitSlot));
  const BAR_GAP = SLOT_WIDTH >= 10 ? 3 : SLOT_WIDTH >= 6 ? 1.5 : 0.6;
  const svgWidth = Math.max(targetWidth, bars.length * SLOT_WIDTH);
  const barWidth = Math.max(2, SLOT_WIDTH - BAR_GAP);
  const ticks = new Set(turnAxisTicks(bars.length));
  const selectedIdx = selectedRequestId ? bars.findIndex((b) => b.requestId === selectedRequestId) : -1;
  const safeHoverIdx = hoverIdx != null && hoverIdx < bars.length ? hoverIdx : null;
  const activeBar =
    (safeHoverIdx != null ? bars[safeHoverIdx] : undefined) ??
    (selectedIdx >= 0 ? bars[selectedIdx] : bars[bars.length - 1]);

  return (
    <div
      style={{
        position: 'relative',
        border: '1px solid var(--gw-border)',
        borderRadius: 10,
        background: 'var(--gw-surface)',
        padding: 12,
      }}
    >
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          marginBottom: 8,
          gap: 8,
          flexWrap: 'wrap',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
          <Typography.Text strong style={{ fontSize: 13 }}>
            {t('上下文增长曲线')}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('点击柱条查看详情')}
          </Typography.Text>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, flexWrap: 'wrap', fontSize: 11, color: 'var(--gw-text-muted)' }}>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, whiteSpace: 'nowrap' }}>
            <span style={{ width: 8, height: 8, borderRadius: 2, background: '#13c2c2', display: 'inline-block' }} />
            {t('缓存')}
          </span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, whiteSpace: 'nowrap' }}>
            <span style={{ width: 8, height: 8, borderRadius: 2, background: '#1677ff', display: 'inline-block' }} />
            {t('输入')}
          </span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, whiteSpace: 'nowrap' }}>
            <span style={{ width: 8, height: 8, borderRadius: 2, background: '#fa8c16', display: 'inline-block' }} />
            {t('输出')}
          </span>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 4, whiteSpace: 'nowrap' }}>
            <span style={{ width: 8, height: 8, borderRadius: 2, background: '#722ed1', display: 'inline-block' }} />
            {t('子代理')}
          </span>
        </div>
      </div>

      {truncatedTurns ? (
        <Alert
          type="info"
          showIcon
          banner
          style={{ marginBottom: 8 }}
          message={t('该对话超过 1000 轮，仅展示前 1000 轮')}
        />
      ) : null}

      <div ref={scrollRef} style={{ position: 'relative', overflowX: 'auto' }}>
        <svg
          viewBox={`0 0 ${svgWidth} ${CHART_HEIGHT + AXIS_HEIGHT}`}
          width={svgWidth}
          height={CHART_HEIGHT + AXIS_HEIGHT}
          role="img"
          aria-label={t('上下文增长曲线')}
          style={{ display: 'block', cursor: 'pointer' }}
          onMouseLeave={() => setHoverIdx(null)}
        >
          <line
            x1={0}
            y1={CHART_HEIGHT}
            x2={svgWidth}
            y2={CHART_HEIGHT}
            stroke="var(--gw-border, #e5e7eb)"
            strokeWidth={1}
          />
          {bars.map((bar, idx) => {
            const x = idx * SLOT_WIDTH + BAR_GAP / 2;
            const opacity = bar.inWindow ? 1 : 0.35;
            const isSelected = selectedRequestId === bar.requestId;
            let cursorY = CHART_HEIGHT;
            return (
              <g
                key={bar.requestId || `t-${bar.turn}`}
                data-testid={`turn-bar-${bar.turn}`}
                data-in-window={bar.inWindow ? 'true' : 'false'}
                opacity={opacity}
                onMouseEnter={() => setHoverIdx(idx)}
                onClick={() => onSelectTurn(bar.requestId)}
                style={{ cursor: 'pointer' }}
              >
                <rect
                  x={idx * SLOT_WIDTH}
                  y={0}
                  width={SLOT_WIDTH}
                  height={CHART_HEIGHT}
                  fill={isSelected ? 'rgba(22, 119, 255, 0.12)' : 'transparent'}
                />
                {bar.segments.map((seg) => {
                  if (seg.value <= 0) return null;
                  const h = Math.max(1, (seg.value / maxTotal) * plotHeight);
                  cursorY -= h;
                  return (
                    <rect
                      key={seg.key}
                      x={x}
                      y={cursorY}
                      width={barWidth}
                      height={h}
                      rx={1.5}
                      fill={seg.color}
                    />
                  );
                })}
                {bar.total === 0 ? (
                  <rect
                    x={x}
                    y={CHART_HEIGHT - 2}
                    width={barWidth}
                    height={2}
                    fill={bar.isError ? '#ff4d4f' : '#d9d9d9'}
                  />
                ) : null}
                {bar.isError ? (
                  <circle cx={x + barWidth / 2} cy={Math.max(4, cursorY - 4)} r={2.5} fill="#ff4d4f" />
                ) : null}
                {bar.compactionDrop && SLOT_WIDTH >= 10 ? (
                  <text
                    x={x + barWidth / 2}
                    y={12}
                    textAnchor="middle"
                    fontSize={9}
                    fontWeight={600}
                    fill="#d46b08"
                  >
                    {t('压缩')}
                  </text>
                ) : null}
                {ticks.has(idx) ? (
                  <text
                    x={x + barWidth / 2}
                    y={CHART_HEIGHT + 13}
                    textAnchor="middle"
                    fontSize={10}
                    fill="var(--gw-text-muted, #8c8c8c)"
                  >
                    {`T${bar.turn}`}
                  </text>
                ) : null}
              </g>
            );
          })}
        </svg>
      </div>

      <div
        role="tooltip"
        style={{
          marginTop: 8,
          padding: '5px 10px',
          borderRadius: 6,
          fontSize: 12,
          lineHeight: '18px',
          background: 'var(--gw-bg, #f8fafc)',
          border: '1px solid var(--gw-border, #e5e7eb)',
          display: 'flex',
          flexDirection: 'column',
          justifyContent: 'center',
          gap: 2,
          overflow: 'hidden',
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            height: 18,
            minWidth: 0,
            overflowX: 'auto',
            overflowY: 'hidden',
            whiteSpace: 'nowrap',
          }}
        >
          <strong style={{ fontFamily: 'monospace' }}>{`T${activeBar.turn}`}</strong>
          <span style={{ color: 'var(--gw-text-muted)', fontFamily: 'monospace' }}>
            {formatClock(new Date(activeBar.ts).getTime())}
          </span>
          {activeBar.subagent ? <span style={{ color: '#722ed1' }}>{t('子代理')}</span> : null}
          {activeBar.compactionDrop ? <span style={{ color: '#d46b08' }}>{t('上下文压缩')}</span> : null}
          {!activeBar.inWindow ? <span style={{ color: 'var(--gw-text-muted)' }}>{t('窗口外')}</span> : null}
        </div>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 10,
            height: 18,
            minWidth: 0,
            overflowX: 'auto',
            overflowY: 'hidden',
            whiteSpace: 'nowrap',
            fontFamily: 'monospace',
            fontSize: 11.5,
          }}
        >
          <span>{`${t('输入')} ${formatCount(activeBar.raw.inputTokens)}`}</span>
          <span style={{ color: '#0891b2' }}>{`${t('缓存')} ${formatCount(activeBar.cached)}`}</span>
          <span style={{ color: '#ea580c' }}>{`${t('输出')} ${formatCount(activeBar.output)}`}</span>
          <span style={{ color: 'var(--gw-text-muted)' }}>{formatDurationMs(activeBar.raw.durationMs)}</span>
          {activeBar.raw.nodeName || activeBar.raw.node ? (
            <span style={{ color: 'var(--gw-text-muted)' }}>{activeBar.raw.nodeName || activeBar.raw.node}</span>
          ) : null}
        </div>
      </div>
    </div>
  );
}
