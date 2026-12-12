import type { SeriesPoint, SessionChartMetric, TimeRange } from '../api/types';
import { monotonePath } from './balanceLine';

/** One bar of the session chart: `bucket` is the bucket start in unix ms. */
export interface Bar {
  bucket: number;
  requests: number;
  errors: number;
  retriedRequests: number;
  truncated: number;
  earlyFinish: number;
  inputTokens: number;
  outputTokens: number;
  cachedTokens: number;
  ttftP50Ms: number | null;
  ttftP95Ms: number | null;
  tps: number | null;
}

export interface BarSegment {
  key: string;
  value: number;
  color: string;
}

export interface LatencySeriesGeometry {
  paths: string[];
  singles: Array<[number, number]>;
}

const SECOND = 1_000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const TARGET_BARS = 30;
const MAX_TICKS = 6;

/**
 * The bucket width for a window: sub-15m zoomed windows step down to 10s/30s,
 * medium windows target ~30 whole-minute bars, and >=12h uses whole hours.
 */
export function bucketFor(rangeMs: number): number {
  if (rangeMs <= 0) return MINUTE;
  if (rangeMs >= 12 * HOUR) return HOUR;
  if (rangeMs <= 3 * MINUTE) return 10 * SECOND;
  if (rangeMs <= 10 * MINUTE) return 30 * SECOND;
  const raw = rangeMs / TARGET_BARS;
  const minutes = Math.max(1, Math.round(raw / MINUTE));
  return Math.min(HOUR, minutes * MINUTE);
}

/**
 * Pads the sparse payload to exactly one bar per bucket of [from, to), so an
 * empty bucket renders as zero height instead of shifting the bars left. Points
 * outside the window are dropped. Latency/TPS stay null when absent so empty or
 * non-streaming buckets never draw as 0ms valleys.
 */
export function buildBars(points: SeriesPoint[], from: number, to: number, bucket: number): Bar[] {
  const width = bucket > 0 ? bucket : MINUTE;
  const count = Math.max(1, Math.ceil((to - from) / width));
  const bars: Bar[] = [];
  for (let i = 0; i < count; i++) {
    bars.push({
      bucket: from + i * width,
      requests: 0,
      errors: 0,
      retriedRequests: 0,
      truncated: 0,
      earlyFinish: 0,
      inputTokens: 0,
      outputTokens: 0,
      cachedTokens: 0,
      ttftP50Ms: null,
      ttftP95Ms: null,
      tps: null,
    });
  }
  for (const point of points) {
    const ts = Date.parse(point.bucket);
    if (Number.isNaN(ts)) continue;
    const index = Math.floor((ts - from) / width);
    if (index < 0 || index >= count) continue;
    const bar = bars[index];
    bar.requests += point.requests;
    bar.errors += point.errors;
    bar.retriedRequests += point.retriedRequests ?? 0;
    bar.truncated += point.truncated ?? 0;
    bar.earlyFinish += point.earlyFinish ?? 0;
    bar.inputTokens += point.inputTokens ?? 0;
    bar.outputTokens += point.outputTokens ?? 0;
    bar.cachedTokens += point.cachedTokens ?? 0;
    if (point.ttftP50Ms != null) bar.ttftP50Ms = point.ttftP50Ms;
    if (point.ttftP95Ms != null) bar.ttftP95Ms = point.ttftP95Ms;
    if (point.tps != null) bar.tps = point.tps;
  }
  return bars;
}

/**
 * Returns stacked bar segments for a given metric, clamping dirty or overlapping
 * counters so no segment ever produces a negative height.
 */
export function barStackSegments(bar: Bar, metric: SessionChartMetric): BarSegment[] {
  if (metric === 'latency') return [];
  if (metric === 'tokens') {
    const input = Math.max(0, bar.inputTokens);
    const cached = Math.max(0, Math.min(bar.cachedTokens, input));
    const uncached = Math.max(0, input - cached);
    const output = Math.max(0, bar.outputTokens);
    return [
      { key: 'cached', value: cached, color: '#06b6d4' },
      { key: 'input', value: uncached, color: '#6366f1' },
      { key: 'output', value: output, color: '#8b5cf6' },
    ];
  }
  if (metric === 'quality') {
    const reqs = Math.max(0, bar.requests);
    const errors = Math.max(0, Math.min(bar.errors, reqs));
    const retried = Math.max(0, Math.min(bar.retriedRequests, Math.max(0, reqs - errors)));
    const truncated = Math.max(0, bar.truncated);
    const earlyFinish = Math.max(0, bar.earlyFinish);
    return [
      { key: 'errors', value: errors, color: '#ef4444' },
      { key: 'retried', value: retried, color: '#f59e0b' },
      { key: 'truncated', value: truncated, color: '#ec4899' },
      { key: 'earlyFinish', value: earlyFinish, color: '#a855f7' },
    ];
  }
  const reqs = Math.max(0, bar.requests);
  const errors = Math.max(0, Math.min(bar.errors, reqs));
  const ok = Math.max(0, reqs - errors);
  return [
    { key: 'ok', value: ok, color: '#3b82f6' },
    { key: 'errors', value: errors, color: '#ef4444' },
  ];
}

/**
 * Splits a nullable metric series into contiguous monotone SVG paths plus
 * single-point coordinates so null buckets leave visible gaps instead of 0ms drops.
 */
export function splitLatencyPaths(
  bars: Bar[],
  pick: (bar: Bar) => number | null,
  maxY: number,
  barWidth: number,
  height: number,
): LatencySeriesGeometry {
  const scale = maxY > 0 ? maxY : 1;
  const paths: string[] = [];
  const singles: Array<[number, number]> = [];
  let run: Array<[number, number]> = [];

  const flush = () => {
    if (run.length === 1) {
      singles.push(run[0]);
    } else if (run.length >= 2) {
      paths.push(monotonePath(run));
    }
    run = [];
  };

  for (let i = 0; i < bars.length; i++) {
    const val = pick(bars[i]);
    if (val == null || !Number.isFinite(val)) {
      flush();
      continue;
    }
    const x = (i + 0.5) * barWidth;
    const clamped = Math.max(0, Math.min(1, val / scale));
    const y = height - clamped * height;
    run.push([x, y]);
  }
  flush();

  return { paths, singles };
}

/** Maps a pointer clientX coordinate inside an SVG rect to a clamped bar index. */
export function indexFromClientX(
  clientX: number,
  rectLeft: number,
  rectWidth: number,
  count: number,
): number {
  if (count <= 0 || rectWidth <= 0) return 0;
  const ratio = (clientX - rectLeft) / rectWidth;
  if (ratio <= 0) return 0;
  if (ratio >= 1) return count - 1;
  return Math.floor(ratio * count);
}

/**
 * Converts a brush or click selection [startIdx, endIdx] into a [from, to]
 * TimeRange, normalizing reverse drags and enforcing at least a 1s span.
 */
export function rangeFromBrush(
  bars: Bar[],
  startIdx: number,
  endIdx: number,
  bucketMs: number,
  windowEnd?: number,
): TimeRange | null {
  if (bars.length === 0) return null;
  const lo = Math.max(0, Math.min(startIdx, endIdx));
  const hi = Math.min(bars.length - 1, Math.max(startIdx, endIdx));
  const width = Math.max(SECOND, bucketMs);
  const from = bars[lo].bucket;
  let to = bars[hi].bucket + width;
  if (windowEnd != null && to > windowEnd) {
    to = windowEnd;
  }
  if (to < from + SECOND) {
    to = from + SECOND;
  }
  return { from: new Date(from), to: new Date(to) };
}

/**
 * The bars that carry an x-axis label: at most `maxTicks` of them, spread evenly
 * and always including the first and the last bar so both window edges read.
 * Labelling every bar of a 30 bar window would overlap.
 */
export function axisTicks(count: number, maxTicks = MAX_TICKS): number[] {
  if (count <= 0) return [];
  if (count <= maxTicks) return Array.from({ length: count }, (_, i) => i);
  const step = (count - 1) / (maxTicks - 1);
  return Array.from({ length: maxTicks }, (_, i) => Math.round(i * step));
}
