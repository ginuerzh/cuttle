import { describe, expect, it } from 'vitest';
import type { ConversationTurn } from '../api/types';
import {
  buildTurnBars,
  inputBarWidths,
  MAIN_COLORS,
  shortConversationId,
  SUBAGENT_COLORS,
  turnAxisTicks,
} from './conversationCurve';

function makeTurn(overrides: Partial<ConversationTurn> = {}): ConversationTurn {
  return {
    turn: 1,
    requestId: 'req-1',
    ts: '2026-12-11T10:00:00Z',
    status: 200,
    durationMs: 1200,
    inputTokens: 10000,
    outputTokens: 500,
    cachedTokens: 4000,
    inWindow: true,
    ...overrides,
  };
}

describe('conversationCurve', () => {
  it('clamps cached tokens exceeding input tokens without negative freshInput', () => {
    const [bar] = buildTurnBars([
      makeTurn({ inputTokens: 1000, cachedTokens: 1500, outputTokens: 200 }),
    ]);
    expect(bar.cached).toBe(1000);
    expect(bar.freshInput).toBe(0);
    expect(bar.output).toBe(200);
    expect(bar.total).toBe(1200);
  });

  it('uses distinct palettes for main agent vs subagent and preserves flags', () => {
    const bars = buildTurnBars([
      makeTurn({ turn: 1, subagent: false, inWindow: false }),
      makeTurn({ turn: 2, requestId: 'req-2', subagent: true, compactionDrop: false, inWindow: true }),
      makeTurn({ turn: 3, requestId: 'req-3', subagent: false, compactionDrop: true, status: 502 }),
    ]);

    expect(bars[0].segments[1].color).toBe(MAIN_COLORS.freshInput);
    expect(bars[0].inWindow).toBe(false);

    expect(bars[1].segments[1].color).toBe(SUBAGENT_COLORS.freshInput);
    expect(bars[1].subagent).toBe(true);
    expect(bars[1].inWindow).toBe(true);

    expect(bars[2].compactionDrop).toBe(true);
    expect(bars[2].isError).toBe(true);
  });

  it('omits the fresh-input bar segment at 100% cache and for zero-token turns', () => {
    expect(inputBarWidths(1000, 1000, 10000)).toEqual({
      total: 10,
      cache: 10,
      fresh: 0,
      cachePct: 100,
    });
    expect(inputBarWidths(0, 0, 10000)).toEqual({
      total: 0,
      cache: 0,
      fresh: 0,
      cachePct: 0,
    });
    const half = inputBarWidths(5000, 2500, 10000);
    expect(half.total).toBe(50);
    expect(half.cache).toBe(25);
    expect(half.fresh).toBe(25);
    expect(half.cachePct).toBe(50);
  });

  it('computes sparse x-axis ticks for 50-turn conversations anchored at first and last', () => {
    const ticks = turnAxisTicks(50);
    expect(ticks[0]).toBe(0);
    expect(ticks[ticks.length - 1]).toBe(49);
    expect(ticks.length).toBeLessThanOrEqual(8);
    expect(turnAxisTicks(4)).toEqual([0, 1, 2, 3]);
    expect(turnAxisTicks(0)).toEqual([]);
  });

  it('truncates long SHA-256 hex ids cleanly', () => {
    const full = 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234569999';
    expect(shortConversationId(full)).toBe('abcdef…9999');
    expect(shortConversationId('short-id')).toBe('short-id');
  });
});
