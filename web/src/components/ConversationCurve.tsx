import { Alert, Typography } from 'antd';
import { useState } from 'react';
import type { ConversationTurn } from '../api/types';
import { buildTurnBars, turnAxisTicks } from '../charts/conversationCurve';
import { formatCount } from '../format';
import { translate as t } from '../i18n';
import { formatClock, formatDurationMs } from '../time';

const CHART_HEIGHT = 96;
const TOP_PAD = 18;
const AXIS_HEIGHT = 18;
const SLOT_WIDTH = 22;
const BAR_GAP = 4;

/**
 * Pure inline SVG per-turn context growth curve (T1..Tn) with stacked
 * cached/fresh-input/output bars, compaction badges, out-of-window dimming,
 * and click-through to a turn's request detail.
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

  if (turns.length === 0) {
    return <Typography.Text type="secondary">{t('暂无轮次数据')}</Typography.Text>;
  }

  const bars = buildTurnBars(turns);
  const maxTotal = Math.max(1, ...bars.map((b) => b.total));
  const plotHeight = CHART_HEIGHT - TOP_PAD;
  const svgWidth = Math.max(240, bars.length * SLOT_WIDTH);
  const barWidth = Math.max(4, SLOT_WIDTH - BAR_GAP);
  const ticks = new Set(turnAxisTicks(bars.length));
  const hovered = hoverIdx != null ? bars[hoverIdx] : null;

  return (
    <div style={{ position: 'relative' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6, gap: 8, flexWrap: 'wrap' }}>
        <Typography.Text strong style={{ fontSize: 13 }}>
          {t('上下文增长曲线')}
        </Typography.Text>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('主对话（青缓存 / 蓝输入 / 橙输出）· 子代理（紫）· 点击柱条查看详情')}
        </Typography.Text>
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

      <div style={{ position: 'relative', overflowX: 'auto' }}>
        <svg
          viewBox={`0 0 ${svgWidth} ${CHART_HEIGHT + AXIS_HEIGHT}`}
          width="100%"
          height={CHART_HEIGHT + AXIS_HEIGHT}
          preserveAspectRatio="none"
          role="img"
          aria-label={t('上下文增长曲线')}
          style={{ display: 'block', minWidth: Math.min(svgWidth, 640), cursor: 'pointer' }}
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
                  fill={isSelected ? 'rgba(22, 119, 255, 0.10)' : 'transparent'}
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
                      rx={1}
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
                {bar.compactionDrop ? (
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

        {hovered ? (
          <div
            role="tooltip"
            style={{
              marginTop: 6,
              padding: '6px 10px',
              borderRadius: 6,
              fontSize: 12,
              background: 'var(--gw-surface, #fafafa)',
              border: '1px solid var(--gw-border, #e5e7eb)',
              display: 'flex',
              flexWrap: 'wrap',
              gap: '4px 12px',
              alignItems: 'center',
            }}
          >
            <strong>{`T${hovered.turn}`}</strong>
            <span>{formatClock(new Date(hovered.ts).getTime())}</span>
            {hovered.subagent ? <span>{t('子代理')}</span> : null}
            {hovered.compactionDrop ? <span style={{ color: '#d46b08' }}>{t('上下文压缩')}</span> : null}
            {!hovered.inWindow ? <span>{t('窗口外')}</span> : null}
            <span>{`${t('输入')} ${formatCount(hovered.raw.inputTokens)}`}</span>
            <span>{`${t('缓存')} ${formatCount(hovered.cached)}`}</span>
            <span>{`${t('输出')} ${formatCount(hovered.output)}`}</span>
            <span>{formatDurationMs(hovered.raw.durationMs)}</span>
            {hovered.raw.nodeName || hovered.raw.node ? (
              <span>{hovered.raw.nodeName || hovered.raw.node}</span>
            ) : null}
          </div>
        ) : null}
      </div>
    </div>
  );
}
