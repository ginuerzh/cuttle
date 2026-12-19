import type { ConversationTurn } from '../api/types';

export interface TurnBarSegment {
  key: 'cached' | 'freshInput' | 'output';
  value: number;
  color: string;
}

export interface TurnBar {
  turn: number;
  requestId: string;
  ts: string;
  cached: number;
  freshInput: number;
  output: number;
  total: number;
  segments: TurnBarSegment[];
  subagent: boolean;
  compactionDrop: boolean;
  inWindow: boolean;
  isError: boolean;
  raw: ConversationTurn;
}

export const MAIN_COLORS = {
  cached: '#13c2c2',
  freshInput: '#1677ff',
  output: '#fa8c16',
} as const;

export interface InputBarWidths {
  total: number;
  cache: number;
  fresh: number;
  cachePct: number;
}

/**
 * Computes relative width percentages for a turn's cached/fresh input bar.
 * Returns zero widths for turns without input tokens and never reserves a
 * fresh-input segment once cache coverage reaches 100%.
 */
export function inputBarWidths(
  inputTokens: number,
  cachedTokens: number,
  maxInput: number,
): InputBarWidths {
  const input = Math.max(0, inputTokens || 0);
  if (input <= 0) {
    return { total: 0, cache: 0, fresh: 0, cachePct: 0 };
  }
  const max = Math.max(1, maxInput || 0);
  const total = Math.max(4, Math.round((input / max) * 100));
  const cached = Math.min(Math.max(0, cachedTokens || 0), input);
  const cachePct = Math.round((cached / input) * 100);
  const cache = (total * cachePct) / 100;
  return { total, cache, fresh: total - cache, cachePct };
}

export const SUBAGENT_COLORS = {
  cached: '#9254de',
  freshInput: '#722ed1',
  output: '#d3adf7',
} as const;

/** Truncates a 64-char SHA-256 hex conversation id for compact display. */
export function shortConversationId(id: string): string {
  if (!id) return '';
  if (id.length <= 13) return id;
  return `${id.slice(0, 6)}…${id.slice(-4)}`;
}

/**
 * Converts chronologically ordered conversation turns into stacked bar geometry
 * data. Clamps cached tokens to input tokens so negative fresh-input segments
 * never occur on provider-reported anomalies.
 */
export function buildTurnBars(turns: ConversationTurn[]): TurnBar[] {
  return turns.map((turn, idx) => {
    const input = Math.max(0, turn.inputTokens || 0);
    const cached = Math.min(Math.max(0, turn.cachedTokens || 0), input);
    const freshInput = Math.max(0, input - cached);
    const output = Math.max(0, turn.outputTokens || 0);
    const total = cached + freshInput + output;
    const subagent = Boolean(turn.subagent);
    const palette = subagent ? SUBAGENT_COLORS : MAIN_COLORS;
    const segments: TurnBarSegment[] = [
      { key: 'cached', value: cached, color: palette.cached },
      { key: 'freshInput', value: freshInput, color: palette.freshInput },
      { key: 'output', value: output, color: palette.output },
    ];
    return {
      turn: turn.turn || idx + 1,
      requestId: turn.requestId,
      ts: turn.ts,
      cached,
      freshInput,
      output,
      total,
      segments,
      subagent,
      compactionDrop: Boolean(turn.compactionDrop),
      inWindow: turn.inWindow !== false,
      isError: turn.status >= 400 || Boolean(turn.error),
      raw: turn,
    };
  });
}

/**
 * Picks sparse 0-based x-axis tick indices so long 50+ turn conversations do not
 * overlap labels while always anchoring the first and last turn.
 */
export function turnAxisTicks(count: number, maxTicks = 8): number[] {
  if (count <= 0) return [];
  if (count <= maxTicks) {
    return Array.from({ length: count }, (_, i) => i);
  }
  const step = Math.ceil((count - 1) / (maxTicks - 1));
  const ticks: number[] = [];
  for (let i = 0; i < count - 1; i += step) {
    ticks.push(i);
  }
  if (ticks[ticks.length - 1] !== count - 1) {
    // Avoid crowding the penultimate tick against the final tick.
    if (ticks.length > 1 && count - 1 - ticks[ticks.length - 1] < Math.floor(step / 2)) {
      ticks[ticks.length - 1] = count - 1;
    } else {
      ticks.push(count - 1);
    }
  }
  return ticks;
}
