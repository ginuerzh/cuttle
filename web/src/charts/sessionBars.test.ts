import { describe, expect, it } from 'vitest';
import {
  axisTicks,
  barStackSegments,
  bucketFor,
  buildBars,
  indexFromClientX,
  rangeFromBrush,
  splitLatencyPaths,
} from './sessionBars';

describe('bucketFor', () => {
  it('uses one-minute buckets for the 15 minute preset', () => {
    expect(bucketFor(15 * 60_000)).toBe(60_000);
  });

  it('uses two-minute buckets for the one hour preset', () => {
    expect(bucketFor(60 * 60_000)).toBe(120_000);
  });

  it('uses one-hour buckets for the 24 hour preset', () => {
    expect(bucketFor(24 * 60 * 60_000)).toBe(3_600_000);
  });

  it('uses sub-minute buckets for zoomed sub-15m ranges and whole hours for >=12h', () => {
    expect(bucketFor(60_000)).toBe(10_000);
    expect(bucketFor(3 * 60_000)).toBe(10_000);
    expect(bucketFor(8 * 60_000)).toBe(30_000);
    expect(bucketFor(90 * 60_000)).toBe(180_000);
    expect(bucketFor(72 * 60 * 60_000)).toBe(3_600_000);
  });
});

describe('buildBars', () => {
  const from = Date.UTC(2026, 10, 11, 10, 0, 0);
  const to = from + 6 * 60_000;
  const bucket = 60_000;

  it('pads empty buckets with zeros and null latency/TPS in the right position', () => {
    const bars = buildBars(
      [
        {
          bucket: new Date(from).toISOString(),
          requests: 2,
          errors: 1,
          retriedRequests: 1,
          inputTokens: 1000,
          cachedTokens: 400,
          outputTokens: 120,
          ttftP50Ms: 320,
          ttftP95Ms: 850,
          tps: 42.5,
        },
        { bucket: new Date(from + 3 * bucket).toISOString(), requests: 5, errors: 0 },
      ],
      from,
      to,
      bucket,
    );

    expect(bars).toHaveLength(6);
    expect(bars[0]).toMatchObject({
      bucket: from,
      requests: 2,
      errors: 1,
      retriedRequests: 1,
      inputTokens: 1000,
      cachedTokens: 400,
      outputTokens: 120,
      ttftP50Ms: 320,
      ttftP95Ms: 850,
      tps: 42.5,
    });
    expect(bars[1]).toMatchObject({
      bucket: from + bucket,
      requests: 0,
      errors: 0,
      ttftP50Ms: null,
      ttftP95Ms: null,
      tps: null,
    });
    expect(bars[3]).toMatchObject({ bucket: from + 3 * bucket, requests: 5, errors: 0, ttftP50Ms: null });
    expect(bars[5].requests).toBe(0);
  });

  it('clips points outside the window', () => {
    const bars = buildBars(
      [
        { bucket: new Date(from - bucket).toISOString(), requests: 9, errors: 0 },
        { bucket: new Date(from + 10 * bucket).toISOString(), requests: 9, errors: 0 },
        { bucket: new Date(from).toISOString(), requests: 1, errors: 0 },
      ],
      from,
      to,
      bucket,
    );

    expect(bars.reduce((sum, bar) => sum + bar.requests, 0)).toBe(1);
  });

  it('keeps a single bar for a window narrower than one bucket', () => {
    const bars = buildBars([{ bucket: new Date(from).toISOString(), requests: 3, errors: 1 }], from, from + 1, bucket);

    expect(bars).toHaveLength(1);
    expect(bars[0].requests).toBe(3);
  });
});

describe('barStackSegments', () => {
  it('clamps dirty data so cachedTokens <= inputTokens and errors + retried <= requests', () => {
    const dirty = {
      bucket: 0,
      requests: 5,
      errors: 7,
      retriedRequests: 4,
      truncated: 1,
      earlyFinish: 2,
      inputTokens: 100,
      cachedTokens: 150,
      outputTokens: 50,
      ttftP50Ms: null,
      ttftP95Ms: null,
      tps: null,
    };

    const traffic = barStackSegments(dirty, 'traffic');
    expect(traffic.map((s) => s.value)).toEqual([0, 5]);

    const tokens = barStackSegments(dirty, 'tokens');
    expect(tokens.map((s) => s.value)).toEqual([100, 0, 50]);

    const quality = barStackSegments(dirty, 'quality');
    expect(quality.map((s) => s.value)).toEqual([5, 0, 1, 2]);

    expect(barStackSegments(dirty, 'latency')).toEqual([]);
  });
});

describe('splitLatencyPaths', () => {
  it('splits contiguous runs on null gaps and detects single-point runs', () => {
    const base = {
      bucket: 0,
      requests: 1,
      errors: 0,
      retriedRequests: 0,
      truncated: 0,
      earlyFinish: 0,
      inputTokens: 0,
      outputTokens: 0,
      cachedTokens: 0,
      ttftP50Ms: null as number | null,
      ttftP95Ms: null as number | null,
      tps: null,
    };
    const bars = [
      { ...base, ttftP95Ms: 200 },
      { ...base, ttftP95Ms: 400 },
      { ...base, ttftP95Ms: null },
      { ...base, ttftP95Ms: 600 },
    ];
    const geom = splitLatencyPaths(bars, (b) => b.ttftP95Ms, 1000, 10, 100);
    expect(geom.paths).toHaveLength(1);
    expect(geom.paths[0]).toMatch(/^M5\.0 80\.0C/);
    expect(geom.singles).toEqual([[35, 40]]);
  });
});

describe('indexFromClientX and rangeFromBrush', () => {
  const from = Date.UTC(2026, 10, 11, 10, 0, 0);
  const bucket = 60_000;
  const bars = buildBars([], from, from + 5 * bucket, bucket);

  it('clamps clientX to valid bar indices', () => {
    expect(indexFromClientX(95, 100, 500, 5)).toBe(0);
    expect(indexFromClientX(100, 100, 500, 5)).toBe(0);
    expect(indexFromClientX(250, 100, 500, 5)).toBe(1);
    expect(indexFromClientX(599, 100, 500, 5)).toBe(4);
    expect(indexFromClientX(900, 100, 500, 5)).toBe(4);
  });

  it('normalizes forward, reverse, and single-click brush ranges', () => {
    const forward = rangeFromBrush(bars, 1, 3, bucket, from + 5 * bucket);
    const reverse = rangeFromBrush(bars, 3, 1, bucket, from + 5 * bucket);
    expect(forward).toEqual(reverse);
    expect(forward?.from.getTime()).toBe(from + bucket);
    expect(forward?.to.getTime()).toBe(from + 4 * bucket);

    const click = rangeFromBrush(bars, 2, 2, bucket, from + 5 * bucket);
    expect(click?.from.getTime()).toBe(from + 2 * bucket);
    expect(click?.to.getTime()).toBe(from + 3 * bucket);
  });
});

describe('axisTicks', () => {
  it('labels every bar when they all fit', () => {
    expect(axisTicks(1)).toEqual([0]);
    expect(axisTicks(3)).toEqual([0, 1, 2]);
    expect(axisTicks(6)).toEqual([0, 1, 2, 3, 4, 5]);
  });

  it('spreads at most six labels over a wider window, keeping both edges', () => {
    // 15m/1m, 1h/2m and 24h/1h presets.
    expect(axisTicks(15)).toEqual([0, 3, 6, 8, 11, 14]);
    expect(axisTicks(30)).toEqual([0, 6, 12, 17, 23, 29]);
    expect(axisTicks(24)).toEqual([0, 5, 9, 14, 18, 23]);
  });

  it('has nothing to label without bars', () => {
    expect(axisTicks(0)).toEqual([]);
  });

  it('never repeats an index', () => {
    for (const count of [7, 8, 9, 11, 13, 17, 40]) {
      const ticks = axisTicks(count);
      expect(ticks).toHaveLength(6);
      expect(new Set(ticks).size).toBe(ticks.length);
      expect(ticks[0]).toBe(0);
      expect(ticks[ticks.length - 1]).toBe(count - 1);
    }
  });
});
