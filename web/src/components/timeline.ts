import type { ToolCall, ToolDispatch, ToolIndex } from '../api/types';
import { translate as t } from '../i18n';

export type Run = ToolDispatch & { lane: string; number: number };
export type Span = { start: number; end: number };

export function bounds(center: number, size: number, total: number): Span {
  const width = Math.min(total, Math.max(1, size));
  const start = Math.max(1, Math.min(Math.round(center - (width - 1) / 2), total - width + 1));
  return { start, end: start + width - 1 };
}

export function thread(c: ToolCall) {
  if (c.originAgentId) return 'agent:' + c.originAgentId;
  if (c.originSubagent) return 'subagent';
  return c.turn ? 'main' : 'unknown';
}

export function laneName(key: string) {
  if (key === 'main') return t('主对话');
  if (key === 'subagent') return t('匿名子代理');
  if (key === 'unknown') return t('来源未知');
  if (key === 'unlinked') return t('未关联派发');
  return key.slice(6, 14);
}

export const failed = (c: ToolCall) => c.isError || c.resultStatus === 'error';
export function state(c: ToolCall) {
  if (failed(c)) return 'error';
  if (c.resultRequestId) return c.resultStatus === 'success' ? 'success' : 'reported';
  return c.resultState || 'unknown';
}
export const statusText = {
  error: '错误',
  success: '已报告成功',
  reported: '结果已回传',
  pending: '等待结果',
  missing: '后续未回传结果',
  unknown: '未记录结果',
};

// Calls stay in their observed thread. A span without a unique, explicit child
// can be inspected by dispatch ID but must never absorb a sibling's work.
export function buildTimeline(index: ToolIndex, calls: ToolCall[]) {
  const lanes = new Set(['main', ...Object.keys(index.activity)]);
  const ids = new Map(calls.map((c) => [c.callId, c]));
  const serial = new Map<string, number>();
  const runs = index.dispatches.map((d) => {
    const lane = d.child || 'unlinked';
    lanes.add(lane);
    const number = (serial.get(lane) ?? 0) + 1;
    serial.set(lane, number);
    return { ...d, lane, number };
  });
  const relation = new Map<string, Run>();
  const members = new Map<string, ToolCall[]>();
  const byLane = new Map<string, Run[]>();
  for (const r of runs) {
    relation.set(r.callId, r);
    const list = byLane.get(r.lane) ?? [];
    list.push(r);
    byLane.set(r.lane, list);
  }
  const active = new Map<string, Run[]>();
  let next = 0;
  for (const c of calls) {
    const key = thread(c);
    lanes.add(key);
    const turn = c.turn ?? 0;
    while (next < runs.length && runs[next].start < turn) {
      const r = runs[next++];
      if (r.child && r.start) active.set(r.child, [...(active.get(r.child) ?? []), r]);
    }
    const candidates = active.get(key)?.filter((r) => !r.end || r.end > turn);
    if (!candidates) continue;
    active.set(key, candidates);
    if (candidates.length !== 1 || !candidates[0].end || c.originUnknown) continue;
    const r = candidates[0];
    // A nested dispatch keeps its own detail and is also part of its parent.
    if (!relation.has(c.callId)) relation.set(c.callId, r);
    const list = members.get(r.callId) ?? [];
    list.push(c);
    members.set(r.callId, list);
  }
  return { lanes: [...lanes], byLane, runs, ids, relation, members, errors: calls.filter(failed) };
}

export type Model = ReturnType<typeof buildTimeline>;

export function groupRows(calls: ToolCall[], collapse: boolean, expanded: string) {
  const groups: ToolCall[][] = [];
  for (const c of calls) {
    const last = groups.at(-1);
    const prev = last?.[0];
    if (
      collapse &&
      last &&
      prev &&
      c.turn &&
      c.turn === prev.turn &&
      c.toolName === prev.toolName &&
      thread(c) === thread(prev) &&
      state(c) === state(prev) &&
      !failed(c) &&
      c.turn.toString() !== expanded
    ) {
      last.push(c);
    } else groups.push([c]);
  }
  return groups;
}

export function nextError(
  calls: ToolCall[],
  errors: ToolCall[],
  current: ToolCall | undefined,
  span: Span,
  by: -1 | 1,
): ToolCall | undefined {
  const n = errors.length;
  if (!n) return undefined;
  const errIndex = current ? errors.indexOf(current) : -1;
  if (errIndex >= 0) return errors[(errIndex + by + n) % n];
  const pos = current ? calls.indexOf(current) : -1;
  if (pos >= 0) {
    const errSet = new Set(errors);
    if (by > 0) {
      for (let i = pos + 1; i < calls.length; i++) if (errSet.has(calls[i])) return calls[i];
      return errors[0];
    }
    for (let i = pos - 1; i >= 0; i--) if (errSet.has(calls[i])) return calls[i];
    return errors[n - 1];
  }
  if (by > 0) return errors.find((c) => (c.turn ?? 0) > span.end) ?? errors[0];
  for (let i = n - 1; i >= 0; i--) if ((errors[i].turn ?? 0) < span.start) return errors[i];
  return errors[n - 1];
}

export function target(c?: ToolCall) {
  if (!c?.arguments || c.argumentsTruncated) return '';
  try {
    const obj = JSON.parse(c.arguments);
    for (const k of ['command', 'cmd', 'file_path', 'path', 'query', 'pattern', 'description', 'url']) {
      const v = obj?.[k];
      if (typeof v !== 'string' || !v.trim()) continue;
      if (k === 'url') {
        const url = new URL(v);
        return url.host + url.pathname;
      }
      return v.split('\n', 1)[0].slice(0, 110);
    }
  } catch {
    /* Custom input is available in the inspector. */
  }
  return '';
}
