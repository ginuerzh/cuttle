import { describe, expect, it } from 'vitest';
import type { ToolCall, ToolIndex } from '../api/types';
import { bounds, buildTimeline, groupRows, nextError, state } from './timeline';

function call(turn: number, callId: string, originAgentId?: string): ToolCall {
  return {
    callId,
    turn,
    originAgentId,
    toolName: originAgentId ? 'Read' : 'Agent',
    requestId: 'r' + turn,
    ts: '',
  };
}

describe('timeline', () => {
  const index: ToolIndex = {
    turns: 2000,
    bucketSize: 10,
    density: [],
    activity: {},
    dispatches: [
      { callId: 'A', start: 1001, end: 1008, parent: 'main', child: 'agent:one' },
      { callId: 'B', start: 1001, end: 1009, parent: 'main', child: 'agent:two' },
      { callId: 'C', start: 1010, end: 1018, parent: 'main', child: 'agent:one' },
      { callId: 'D', start: 1011, end: 1017, parent: 'main', child: 'agent:one' },
      { callId: 'E', start: 1020, parent: 'main' },
    ],
  };
  it('distinguishes parallel, repeated and ambiguous dispatches without matching by timing alone', () => {
    const model = buildTimeline(index, [
      call(1001, 'A'),
      call(1001, 'B'),
      call(1004, 'read-a', 'one'),
      call(1005, 'read-b', 'two'),
      call(1010, 'C'),
      call(1011, 'D'),
      call(1012, 'ambiguous', 'one'),
      call(1017, 'read-c', 'one'),
      call(1020, 'E'),
      call(1021, 'later', 'two'),
    ]);
    expect(model.relation.get('read-a')?.callId).toBe('A');
    expect(model.relation.get('read-b')?.callId).toBe('B');
    expect(model.relation.get('read-c')?.number).toBe(2);
    expect(model.relation.has('ambiguous')).toBe(false);
    expect(model.relation.has('later')).toBe(false);
    expect(model.byLane.get('unlinked')?.[0].callId).toBe('E');
  });
  it('keeps errors separate when collapsing tools and preserves neutral result status', () => {
    const c = call(2000, 'a', 'one');
    const list = [c, { ...c, callId: 'b' }, { ...c, callId: 'c', isError: true }];
    expect(groupRows(list, true, '').map((g) => g.length)).toEqual([2, 1]);
    expect(groupRows(list, true, '2000')).toHaveLength(3);
    expect(state({ ...c, resultRequestId: 'r' })).toBe('reported');
    expect(bounds(2000, 60, 2000)).toEqual({ start: 1941, end: 2000 });
    expect(bounds(1, 60, 3)).toEqual({ start: 1, end: 3 });
  });
  it('steps to previous and next errors on the same turn using call order', () => {
    const e1 = { ...call(5, 'e1'), isError: true };
    const ok = call(5, 'ok');
    const e2 = { ...call(5, 'e2'), isError: true };
    const e3 = { ...call(8, 'e3'), isError: true };
    const calls = [e1, ok, e2, e3];
    const errors = [e1, e2, e3];
    const span = { start: 1, end: 10 };
    expect(nextError(calls, errors, ok, span, 1)).toBe(e2);
    expect(nextError(calls, errors, ok, span, -1)).toBe(e1);
    expect(nextError(calls, errors, e2, span, 1)).toBe(e3);
    expect(nextError(calls, errors, e1, span, -1)).toBe(e3);
    expect(nextError(calls, errors, undefined, { start: 6, end: 7 }, 1)).toBe(e3);
    expect(nextError(calls, errors, undefined, { start: 6, end: 7 }, -1)).toBe(e2);
  });
});
