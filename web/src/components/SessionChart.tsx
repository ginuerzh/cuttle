import { Segmented, Typography } from 'antd';
import { useRef, useState } from 'react';
import type { PointerEvent as ReactPointerEvent } from 'react';
import type { SeriesPoint, SessionChartMetric, TimeRange } from '../api/types';
import {
  axisTicks,
  barStackSegments,
  buildBars,
  indexFromClientX,
  rangeFromBrush,
  splitLatencyPaths,
} from '../charts/sessionBars';
import { translate as t } from '../i18n';
import { formatClock, formatDurationMs, formatHourMinute, formatTokenRate } from '../time';
import { useIsMobile } from './useIsMobile';

const GAP = 1;
const BAR = 12;
const AXIS_HEIGHT = 16;
const BRUSH_THRESHOLD_PX = 4;

function formatCompact(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

/**
 * Multi-metric session trend chart. Renders inline SVG bars (traffic, tokens,
 * quality) or monotone TTFT P50/P95 lines (latency) with Pointer Events brush
 * zoom and a clamped HTML tooltip.
 */
export function SessionChart({
  points,
  from,
  to,
  bucket,
  metric = 'traffic',
  onMetricChange,
  onSelect,
  onBrushRange,
  selected,
  failed,
}: {
  points: SeriesPoint[];
  from: number;
  to: number;
  bucket: number;
  metric?: SessionChartMetric;
  onMetricChange?: (metric: SessionChartMetric) => void;
  onSelect: (bucket?: number) => void;
  onBrushRange?: (range: TimeRange) => void;
  selected?: number;
  failed?: boolean;
}) {
  const isMobile = useIsMobile();
  const height = isMobile ? 72 : 92;
  const svgRef = useRef<SVGSVGElement | null>(null);
  const dragRef = useRef<{
    active: boolean;
    pointerId: number;
    startX: number;
    startIdx: number;
    moved: boolean;
  } | null>(null);
  const suppressClickRef = useRef(false);

  const [brush, setBrush] = useState<{ startIdx: number; endIdx: number } | null>(null);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  const header = onMetricChange ? (
    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8, gap: 8, flexWrap: 'wrap' }}>
      <Segmented
        size="small"
        value={metric}
        onChange={(v) => onMetricChange(v as SessionChartMetric)}
        options={[
          { label: t('流量'), value: 'traffic' },
          { label: t('Token'), value: 'tokens' },
          { label: t('延迟'), value: 'latency' },
          { label: t('质量'), value: 'quality' },
        ]}
      />
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {metric === 'traffic'
          ? t('点击或拖拽框选放大')
          : metric === 'tokens'
            ? t('缓存 / 输入 / 输出 Token')
            : metric === 'latency'
              ? t('TTFT P95（橙） / P50（蓝）')
              : t('错误 / 重试 / 截断 / 早停')}
      </Typography.Text>
    </div>
  ) : null;

  if (failed) {
    return (
      <div>
        {header}
        <Typography.Text type="secondary">{t('趋势加载失败')}</Typography.Text>
      </div>
    );
  }
  if (points.length === 0) {
    return (
      <div>
        {header}
        <Typography.Text type="secondary">{t('窗口内没有会话')}</Typography.Text>
      </div>
    );
  }

  const bars = buildBars(points, from, to, bucket);
  const width = bars.length * BAR;
  const ticks = axisTicks(bars.length);
  const last = bars.length - 1;

  const hasLatencySamples = bars.some((b) => b.ttftP50Ms != null || b.ttftP95Ms != null);
  const latencyMax = Math.max(
    1,
    ...bars.map((b) => Math.max(b.ttftP95Ms ?? 0, b.ttftP50Ms ?? 0)),
  );
  const p95Geom = metric === 'latency' ? splitLatencyPaths(bars, (b) => b.ttftP95Ms, latencyMax, BAR, height) : null;
  const p50Geom = metric === 'latency' ? splitLatencyPaths(bars, (b) => b.ttftP50Ms, latencyMax, BAR, height) : null;

  const maxStack =
    metric === 'latency'
      ? 1
      : Math.max(
          1,
          ...bars.map((bar) =>
            barStackSegments(bar, metric).reduce((sum, seg) => sum + seg.value, 0),
          ),
        );

  const brushLo = brush ? Math.min(brush.startIdx, brush.endIdx) : -1;
  const brushHi = brush ? Math.max(brush.startIdx, brush.endIdx) : -1;

  const resolveIndex = (clientX: number): number => {
    const rect = svgRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return 0;
    return indexFromClientX(clientX, rect.left, rect.width, bars.length);
  };

  const handlePointerDown = (e: ReactPointerEvent<SVGSVGElement>) => {
    if (e.button !== 0 && e.pointerType === 'mouse') return;
    suppressClickRef.current = false;
    const idx = resolveIndex(e.clientX);
    dragRef.current = {
      active: true,
      pointerId: e.pointerId,
      startX: e.clientX,
      startIdx: idx,
      moved: false,
    };
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };

  const handlePointerMove = (e: ReactPointerEvent<SVGSVGElement>) => {
    const idx = resolveIndex(e.clientX);
    setHoverIdx(idx);
    const drag = dragRef.current;
    if (!drag || !drag.active) return;
    if (!drag.moved && Math.abs(e.clientX - drag.startX) > BRUSH_THRESHOLD_PX) {
      drag.moved = true;
    }
    if (drag.moved) {
      setBrush({ startIdx: drag.startIdx, endIdx: idx });
    }
  };

  const finishDrag = (e: ReactPointerEvent<SVGSVGElement>, cancelled: boolean) => {
    const drag = dragRef.current;
    if (!drag || !drag.active) return;
    dragRef.current = null;
    e.currentTarget.releasePointerCapture?.(drag.pointerId);
    if (!cancelled && drag.moved && onBrushRange) {
      const endIdx = resolveIndex(e.clientX);
      const range = rangeFromBrush(bars, drag.startIdx, endIdx, bucket, to);
      suppressClickRef.current = true;
      window.setTimeout(() => {
        suppressClickRef.current = false;
      }, 0);
      setBrush(null);
      if (range) onBrushRange(range);
      return;
    }
    setBrush(null);
  };

  const handleBarClick = (bucketStart: number, isSelected: boolean) => {
    if (suppressClickRef.current) {
      suppressClickRef.current = false;
      return;
    }
    onSelect(isSelected ? undefined : bucketStart);
  };

  const hoveredBar = hoverIdx != null && hoverIdx >= 0 && hoverIdx < bars.length ? bars[hoverIdx] : null;
  const tooltipLeftPct =
    hoverIdx != null && bars.length > 0
      ? Math.max(12, Math.min(88, ((hoverIdx + 0.5) / bars.length) * 100))
      : 50;

  return (
    <div>
      {header}
      {metric === 'latency' && !hasLatencySamples ? (
        <Typography.Text type="secondary">{t('窗口内没有流式延迟样本')}</Typography.Text>
      ) : (
        <div style={{ position: 'relative' }}>
          <svg
            ref={svgRef}
            role="img"
            aria-label={t('会话趋势')}
            viewBox={`0 0 ${width} ${height}`}
            preserveAspectRatio="none"
            style={{
              width: '100%',
              height,
              display: 'block',
              touchAction: 'pan-y',
              userSelect: 'none',
              cursor: onBrushRange ? 'crosshair' : 'pointer',
            }}
            onPointerDown={handlePointerDown}
            onPointerMove={handlePointerMove}
            onPointerUp={(e) => finishDrag(e, false)}
            onPointerCancel={(e) => finishDrag(e, true)}
            onPointerLeave={() => setHoverIdx(null)}
          >
            {metric === 'latency' ? (
              <>
                {bars.map((bar, index) => {
                  const x = index * BAR;
                  const isSelected = selected === bar.bucket;
                  const dimmed = brush != null && (index < brushLo || index > brushHi);
                  return (
                    <rect
                      key={bar.bucket}
                      data-bar={index}
                      x={x}
                      y={0}
                      width={BAR}
                      height={height}
                      fill={isSelected ? 'rgba(14,165,233,0.14)' : 'transparent'}
                      opacity={dimmed ? 0.35 : 1}
                      onClick={() => handleBarClick(bar.bucket, isSelected)}
                    >
                      <title>
                        {`${formatClock(bar.bucket)} · P95 ${formatDurationMs(bar.ttftP95Ms ?? undefined)} / P50 ${formatDurationMs(bar.ttftP50Ms ?? undefined)}`}
                      </title>
                    </rect>
                  );
                })}
                {p95Geom?.paths.map((d, i) => (
                  <path
                    key={`p95-${i}`}
                    data-series="ttftP95"
                    d={d}
                    fill="none"
                    stroke="#f59e0b"
                    strokeWidth={2}
                    vectorEffect="non-scaling-stroke"
                    style={{ pointerEvents: 'none' }}
                  />
                ))}
                {p50Geom?.paths.map((d, i) => (
                  <path
                    key={`p50-${i}`}
                    data-series="ttftP50"
                    d={d}
                    fill="none"
                    stroke="#0ea5e9"
                    strokeWidth={1.75}
                    vectorEffect="non-scaling-stroke"
                    style={{ pointerEvents: 'none' }}
                  />
                ))}
              </>
            ) : metric === 'traffic' ? (
              bars.map((bar, index) => {
                const x = index * BAR;
                const total = (bar.requests / maxStack) * height;
                const errors = (Math.min(bar.errors, bar.requests) / maxStack) * height;
                const isSelected = selected === bar.bucket;
                const dimmed = brush != null && (index < brushLo || index > brushHi);
                return (
                  <g key={bar.bucket} opacity={dimmed ? 0.35 : 1}>
                    <rect
                      data-bar={index}
                      x={x + GAP}
                      y={0}
                      width={BAR - GAP * 2}
                      height={height}
                      fill={isSelected ? 'rgba(14,165,233,0.12)' : 'transparent'}
                      style={{ cursor: 'pointer' }}
                      onClick={() => handleBarClick(bar.bucket, isSelected)}
                    >
                      <title>
                        {`${formatClock(bar.bucket)} · ${t('{requests} 会话 / {errors} 错误', {
                          requests: bar.requests,
                          errors: bar.errors,
                        })}`}
                      </title>
                    </rect>
                    <rect
                      data-series="requests"
                      x={x + GAP}
                      y={height - total}
                      width={BAR - GAP * 2}
                      height={total}
                      fill={isSelected ? '#0ea5e9' : '#94a3b8'}
                      style={{ pointerEvents: 'none' }}
                    />
                    {errors > 0 ? (
                      <rect
                        data-series="errors"
                        x={x + GAP}
                        y={height - total}
                        width={BAR - GAP * 2}
                        height={errors}
                        fill="#dc2626"
                        style={{ pointerEvents: 'none' }}
                      />
                    ) : null}
                  </g>
                );
              })
            ) : (
              bars.map((bar, index) => {
                const x = index * BAR;
                const segments = barStackSegments(bar, metric);
                const isSelected = selected === bar.bucket;
                const dimmed = brush != null && (index < brushLo || index > brushHi);
                let accY = height;
                return (
                  <g key={bar.bucket} opacity={dimmed ? 0.35 : 1}>
                    <rect
                      data-bar={index}
                      x={x + GAP}
                      y={0}
                      width={BAR - GAP * 2}
                      height={height}
                      fill={isSelected ? 'rgba(14,165,233,0.12)' : 'transparent'}
                      style={{ cursor: 'pointer' }}
                      onClick={() => handleBarClick(bar.bucket, isSelected)}
                    >
                      <title>
                        {metric === 'tokens'
                          ? `${formatClock(bar.bucket)} · In ${formatCompact(bar.inputTokens)} / Out ${formatCompact(bar.outputTokens)} / Cache ${formatCompact(bar.cachedTokens)}`
                          : `${formatClock(bar.bucket)} · Err ${bar.errors} / Retry ${bar.retriedRequests} / Trunc ${bar.truncated} / Early ${bar.earlyFinish}`}
                      </title>
                    </rect>
                    {segments.map((seg) => {
                      if (seg.value <= 0) return null;
                      const segH = (seg.value / maxStack) * height;
                      accY -= segH;
                      return (
                        <rect
                          key={seg.key}
                          data-series={seg.key}
                          x={x + GAP}
                          y={accY}
                          width={BAR - GAP * 2}
                          height={segH}
                          fill={seg.color}
                          style={{ pointerEvents: 'none' }}
                        />
                      );
                    })}
                  </g>
                );
              })
            )}

            {brush ? (
              <rect
                data-role="brush-selection"
                x={brushLo * BAR}
                y={0}
                width={(brushHi - brushLo + 1) * BAR}
                height={height}
                fill="rgba(14,165,233,0.18)"
                stroke="#0ea5e9"
                strokeWidth={1}
                vectorEffect="non-scaling-stroke"
                style={{ pointerEvents: 'none' }}
              />
            ) : null}
          </svg>

          {metric === 'latency' && ((p95Geom?.singles.length ?? 0) > 0 || (p50Geom?.singles.length ?? 0) > 0) ? (
            <svg
              aria-hidden="true"
              style={{
                position: 'absolute',
                inset: 0,
                width: '100%',
                height,
                pointerEvents: 'none',
                overflow: 'visible',
              }}
            >
              {p95Geom?.singles.map(([cx, cy], i) => (
                <circle
                  key={`p95-dot-${i}`}
                  data-series="ttftP95-point"
                  cx={`${(cx / width) * 100}%`}
                  cy={cy}
                  r={3}
                  fill="#f59e0b"
                />
              ))}
              {p50Geom?.singles.map(([cx, cy], i) => (
                <circle
                  key={`p50-dot-${i}`}
                  data-series="ttftP50-point"
                  cx={`${(cx / width) * 100}%`}
                  cy={cy}
                  r={3}
                  fill="#0ea5e9"
                />
              ))}
            </svg>
          ) : null}

          {hoveredBar && !brush ? (
            <div
              data-role="chart-tooltip"
              style={{
                position: 'absolute',
                top: 4,
                left: `${tooltipLeftPct}%`,
                transform: 'translateX(-50%)',
                background: 'rgba(15, 23, 42, 0.92)',
                color: '#f8fafc',
                padding: '4px 8px',
                borderRadius: 6,
                fontSize: 11,
                lineHeight: 1.4,
                whiteSpace: 'nowrap',
                pointerEvents: 'none',
                zIndex: 10,
              }}
            >
              <div>{formatClock(hoveredBar.bucket)}</div>
              {metric === 'traffic' ? (
                <div>{t('{requests} 会话 / {errors} 错误', { requests: hoveredBar.requests, errors: hoveredBar.errors })}</div>
              ) : metric === 'tokens' ? (
                <div>
                  {`In ${formatCompact(hoveredBar.inputTokens)} · Out ${formatCompact(hoveredBar.outputTokens)} · Cache ${formatCompact(hoveredBar.cachedTokens)}`}
                </div>
              ) : metric === 'latency' ? (
                <div>
                  {`P95 ${formatDurationMs(hoveredBar.ttftP95Ms ?? undefined)} · P50 ${formatDurationMs(hoveredBar.ttftP50Ms ?? undefined)}${hoveredBar.tps != null ? ` · ${formatTokenRate(hoveredBar.tps)}` : ''}`}
                </div>
              ) : (
                <div>
                  {`${t('错误')} ${hoveredBar.errors} · ${t('重试')} ${hoveredBar.retriedRequests} · ${t('截断')} ${hoveredBar.truncated} · ${t('早停')} ${hoveredBar.earlyFinish}`}
                </div>
              )}
            </div>
          ) : null}
        </div>
      )}

      <div style={{ position: 'relative', height: AXIS_HEIGHT }} aria-hidden="true">
        {ticks.map((index) => (
          <span
            key={index}
            data-tick={index}
            style={{
              position: 'absolute',
              top: 0,
              fontSize: 11,
              lineHeight: `${AXIS_HEIGHT}px`,
              color: '#94a3b8',
              whiteSpace: 'nowrap',
              ...(index === 0
                ? { left: 0 }
                : index === last
                  ? { right: 0 }
                  : {
                      left: `${(((index + 0.5) * BAR) / width) * 100}%`,
                      transform: 'translateX(-50%)',
                    }),
            }}
          >
            {formatHourMinute(bars[index].bucket)}
          </span>
        ))}
      </div>
    </div>
  );
}
