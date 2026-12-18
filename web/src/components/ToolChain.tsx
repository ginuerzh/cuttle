import { Alert, Button, Tag, Typography } from 'antd';
import { useState, type CSSProperties } from 'react';
import type { ConversationTurn, ToolAuditGap, ToolCall, ToolCallsResponse } from '../api/types';
import { translate as t } from '../i18n';

export interface ToolCallGroup {
  key: string;
  label: string;
  calls: ToolCall[];
}

const MAX_INT = Number.MAX_SAFE_INTEGER;

function shortId(id: string): string {
  return id.slice(0, 8);
}

/** Turn number of a request id, or 0 when the turn list does not carry it. */
function turnOfRequest(turns: ConversationTurn[], requestId?: string): number {
  if (!requestId) return 0;
  return turns.find((turn) => turn.requestId === requestId)?.turn ?? 0;
}

/** The turn a call is attributed to: its origin turn when known, else its request's turn. */
function effectiveTurn(call: ToolCall, turns: ConversationTurn[]): number {
  if (call.originTurn && call.originTurn > 0) return call.originTurn;
  return turnOfRequest(turns, call.requestId);
}

/**
 * Request the `T{effectiveTurn}` badge opens: the origin request when known
 * (for request-sourced calls the origin turn is the previous one, so the call's
 * own request would select the wrong turn), else the call's request.
 */
export function turnBadgeRequestId(call: ToolCall): string {
  return call.originRequestId || call.requestId;
}

/**
 * Thread key a call belongs to: an explicit agent id or subagent marker wins,
 * then a known origin turn is the main thread, then an origin-less call is
 * attributed through its request's turn, else it stays unknown.
 */
function threadKey(call: ToolCall, turns: ConversationTurn[]): string {
  if (call.originAgentId) return `agent:${call.originAgentId}`;
  if (call.originSubagent) return 'subagent';
  if (call.originTurn && call.originTurn > 0) return 'main';
  const turn = turns.find((candidate) => candidate.requestId === call.requestId);
  if (turn) {
    if (turn.agentId) return `agent:${turn.agentId}`;
    if (turn.subagent) return 'subagent';
    return 'main';
  }
  return 'unknown';
}

function groupLabel(key: string): string {
  if (key === 'main') return t('主对话');
  if (key === 'subagent') return t('子代理');
  if (key === 'unknown') return t('来源未知');
  if (key.startsWith('agent:')) return t('子代理 {shortId}', { shortId: shortId(key.slice('agent:'.length)) });
  return key;
}

function groupRank(key: string): number {
  if (key === 'main') return 0;
  if (key === 'unknown') return 2;
  return 1;
}

/**
 * Group calls by thread (main first, then subagent/agent groups by their
 * earliest effective turn, unknown last); inside a group calls sort by
 * effective turn, then timestamp.
 */
export function groupToolCalls(calls: ToolCall[], turns: ConversationTurn[]): ToolCallGroup[] {
  const byKey = new Map<string, ToolCall[]>();
  for (const call of calls) {
    const key = threadKey(call, turns);
    const list = byKey.get(key);
    if (list) list.push(call);
    else byKey.set(key, [call]);
  }

  const groups: ToolCallGroup[] = [...byKey.entries()].map(([key, groupCalls]) => {
    const sorted = [...groupCalls].sort((a, b) => {
      const turnA = effectiveTurn(a, turns) || MAX_INT;
      const turnB = effectiveTurn(b, turns) || MAX_INT;
      if (turnA !== turnB) return turnA - turnB;
      if (a.ts !== b.ts) return a.ts < b.ts ? -1 : 1;
      return a.callId < b.callId ? -1 : a.callId > b.callId ? 1 : 0;
    });
    return { key, label: groupLabel(key), calls: sorted };
  });

  const earliest = (group: ToolCallGroup) => {
    let bestTurn = MAX_INT;
    let bestTs = '';
    for (const call of group.calls) {
      const turn = effectiveTurn(call, turns) || MAX_INT;
      if (turn < bestTurn || (turn === bestTurn && (bestTs === '' || call.ts < bestTs))) {
        bestTurn = turn;
        bestTs = call.ts;
      }
    }
    return { turn: bestTurn, ts: bestTs };
  };

  return groups.sort((a, b) => {
    const rank = groupRank(a.key) - groupRank(b.key);
    if (rank !== 0) return rank;
    const earliestA = earliest(a);
    const earliestB = earliest(b);
    if (earliestA.turn !== earliestB.turn) return earliestA.turn - earliestB.turn;
    if (earliestA.ts !== earliestB.ts) return earliestA.ts < earliestB.ts ? -1 : 1;
    return a.key < b.key ? -1 : a.key > b.key ? 1 : 0;
  });
}

/**
 * Human label for one completeness gap, in the `第 T{turn} 轮…` template form.
 * The turn falls back to the call's origin turn; a missing turn renders `T?`.
 */
export function gapLabel(gap: ToolAuditGap, call?: ToolCall): string {
  const turn = gap.turn && gap.turn > 0 ? gap.turn : call?.originTurn && call.originTurn > 0 ? call.originTurn : 0;
  const turnText = turn > 0 ? turn : '?';
  const toolName = call?.toolName ?? '';
  switch (gap.kind) {
    case 'legacy':
      return t('第 T{turn} 轮：旧数据（审计状态未知）', { turn: turnText });
    case 'audit_off':
      return t('第 T{turn} 轮：审计已关闭', { turn: turnText });
    case 'audit_unavailable':
      return t('第 T{turn} 轮：请求未经过审计通道', { turn: turnText });
    case 'truncated_turns':
      return t('会话超过 1000 轮，仅分析前 1000 轮');
    case 'truncated_calls':
      return t('工具调用列表被截断');
    case 'arguments_truncated':
      return t('第 T{turn} 轮：参数被截断', { turn: turnText });
    case 'result_truncated':
      return t('第 T{turn} 轮：结果被截断', { turn: turnText });
    case 'orphan_result':
      return t('孤立结果（无对应调用）');
    case 'missing_result':
      if (toolName && turn > 0) return t('第 T{turn} 轮 {toolName}：未记录结果', { turn, toolName });
      if (toolName) return t('{toolName}：未记录结果', { toolName });
      if (turn > 0) return t('第 T{turn} 轮：未记录结果', { turn });
      return t('未记录结果');
    case 'tail_call_missing':
      return t('第 T{turn} 轮：末轮工具调用未组装', { turn: turnText });
    default:
      return gap.kind;
  }
}

const preStyle: CSSProperties = {
  margin: 0,
  padding: '6px 10px',
  whiteSpace: 'pre-wrap',
  wordBreak: 'break-all',
  background: 'var(--gw-surface, #fafafa)',
  border: '1px solid var(--gw-border, #e5e7eb)',
  borderRadius: 6,
  fontSize: 12,
  lineHeight: 1.5,
};

function isLong(text: string): boolean {
  return text.length > 400 || text.split('\n').length > 6;
}

/** Raw `<pre>` block; long values start collapsed behind a toggle button. */
function RawBlock({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  if (!text) return null;
  if (!isLong(text) || open) {
    return (
      <div>
        <pre style={preStyle}>{text}</pre>
        {isLong(text) ? (
          <Button type="link" size="small" onClick={() => setOpen(false)} style={{ paddingInline: 4 }}>
            {t('收起')}
          </Button>
        ) : null}
      </div>
    );
  }
  return (
    <Button type="link" size="small" onClick={() => setOpen(true)} style={{ paddingInline: 4 }}>
      {t('展开')}
    </Button>
  );
}

function TruncatedNote() {
  return (
    <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginTop: 2 }}>
      {t('已截断（上限 8 KiB）')}
    </Typography.Text>
  );
}

function CallBlock({
  call,
  turns,
  onOpenRequest,
}: {
  call: ToolCall;
  turns: ConversationTurn[];
  onOpenRequest?: (requestId: string) => void;
}) {
  const turn = effectiveTurn(call, turns);
  const resultTurn = turnOfRequest(turns, call.resultRequestId);
  const name = call.orphan || !call.toolName ? t('未知工具调用') : call.toolName;
  const badgeRequestId = turnBadgeRequestId(call);
  const turnBadge =
    turn > 0 ? (
      onOpenRequest && badgeRequestId ? (
        <Button type="link" size="small" onClick={() => onOpenRequest(badgeRequestId)} style={{ paddingInline: 4, fontFamily: 'monospace' }}>
          {`T${turn}`}
        </Button>
      ) : (
        <Tag style={{ marginInlineEnd: 0, fontFamily: 'monospace' }}>{`T${turn}`}</Tag>
      )
    ) : null;
  const resultBadge =
    resultTurn > 0 && resultTurn !== turn ? (
      onOpenRequest && call.resultRequestId ? (
        <Button type="link" size="small" onClick={() => onOpenRequest(call.resultRequestId as string)} style={{ paddingInline: 4, fontFamily: 'monospace' }}>
          {`→ T${resultTurn}`}
        </Button>
      ) : (
        <span style={{ fontFamily: 'monospace', fontSize: 12 }}>{`→ T${resultTurn}`}</span>
      )
    ) : null;

  return (
    <div
      style={{
        fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
        border: '1px solid var(--gw-border, #e5e7eb)',
        borderRadius: 6,
        padding: '8px 10px',
        display: 'flex',
        flexDirection: 'column',
        gap: 6,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <span style={{ fontWeight: 600, fontSize: 13 }}>{`$ ${name}`}</span>
        {turnBadge}
        {resultBadge}
        {call.isError ? (
          <Tag color="red" style={{ marginInlineEnd: 0 }}>
            {t('错误')}
          </Tag>
        ) : null}
        {call.argumentsTruncated ? <Tag style={{ marginInlineEnd: 0 }}>{t('参数截断')}</Tag> : null}
        {call.resultTruncated ? <Tag style={{ marginInlineEnd: 0 }}>{t('结果截断')}</Tag> : null}
        {call.pairing === 'heuristic' ? <Tag style={{ marginInlineEnd: 0 }}>{t('启发式配对')}</Tag> : null}
        {call.orphan ? <Tag style={{ marginInlineEnd: 0 }}>{t('孤立结果')}</Tag> : null}
        {call.originUnknown ? <Tag style={{ marginInlineEnd: 0 }}>{t('来源未知')}</Tag> : null}
      </div>
      {call.arguments ? (
        <div>
          <RawBlock text={call.arguments} />
          {call.argumentsTruncated ? <TruncatedNote /> : null}
        </div>
      ) : null}
      {!call.resultRequestId ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('未记录结果')}
        </Typography.Text>
      ) : call.result ? (
        <div>
          <RawBlock text={call.result} />
          {call.resultTruncated ? <TruncatedNote /> : null}
        </div>
      ) : call.resultTruncated ? (
        <TruncatedNote />
      ) : null}
    </div>
  );
}

/**
 * Terminal-style tool-call chain for one conversation: a completeness banner
 * (verdict, gaps, caveats, capture evidence) above calls grouped by thread.
 */
export function ToolChain({
  data,
  turns,
  loading,
  failed,
  onRetry,
  onOpenRequest,
}: {
  data: ToolCallsResponse | null;
  turns: ConversationTurn[];
  loading?: boolean;
  failed?: boolean;
  onRetry?: () => void;
  onOpenRequest?: (requestId: string) => void;
}) {
  if (loading) {
    return <Typography.Text type="secondary">{t('加载中…')}</Typography.Text>;
  }

  if (failed) {
    return (
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
        <Typography.Text type="secondary">{t('工具调用加载失败')}</Typography.Text>
        <Button size="small" onClick={onRetry} autoInsertSpace={false}>
          {t('重试')}
        </Button>
      </div>
    );
  }

  if (!data) {
    return <Typography.Text type="secondary">{t('暂无工具调用记录')}</Typography.Text>;
  }

  const completeness = data.completeness;
  const verdict = completeness?.verdict ?? 'unknown';
  const bannerType = verdict === 'complete' ? 'success' : verdict === 'gapped' ? 'warning' : 'info';
  const bannerTitle = verdict === 'complete' ? t('工具链完整') : verdict === 'gapped' ? t('工具链不完整') : t('完整性未知');
  const callById = new Map(data.calls.map((call) => [call.callId, call]));

  const heuristicCount = data.calls.filter((call) => call.pairing === 'heuristic').length;
  const unknownOriginCount = data.calls.filter((call) => call.originUnknown).length;
  // A caveat code is only emitted when at least one call matches it, so a
  // present caveat with no locally countable call still reads as one.
  const caveatLines: string[] = [];
  for (const caveat of completeness?.caveats ?? []) {
    if (caveat === 'heuristic_pairing') {
      caveatLines.push(t('Gemini 配对为启发式（{count} 条）', { count: Math.max(1, heuristicCount) }));
    } else if (caveat === 'unknown_origin') {
      caveatLines.push(t('{count} 条调用无法归属到前一轮', { count: Math.max(1, unknownOriginCount) }));
    } else {
      caveatLines.push(caveat);
    }
  }

  const groups = groupToolCalls(data.calls, turns);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      {completeness || data.evidence ? (
        <Alert
          type={bannerType}
          showIcon
          message={bannerTitle}
          description={
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              {(completeness?.gaps ?? []).map((gap, idx) => {
                const label = gapLabel(gap, gap.callId ? callById.get(gap.callId) : undefined);
                const clickable = Boolean(
                  gap.requestId && onOpenRequest && turns.find((turn) => turn.requestId === gap.requestId),
                );
                return (
                  <div key={`${gap.kind}-${gap.turn ?? ''}-${gap.callId ?? ''}-${gap.requestId ?? ''}-${idx}`}>
                    {clickable ? (
                      <Button
                        type="link"
                        size="small"
                        onClick={() => onOpenRequest?.(gap.requestId as string)}
                        style={{ paddingInline: 0, height: 'auto' }}
                      >
                        {label}
                      </Button>
                    ) : (
                      <span>{label}</span>
                    )}
                  </div>
                );
              })}
              {caveatLines.map((line) => (
                <div key={line}>{line}</div>
              ))}
              {data.evidence ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t(
                    '原始捕获：正文 {bodyCaptured} / 仅头部 {headerOnly} / 缺失 {missing} / 旧行 {legacy} / 仅首尾 SSE {sseFirstLast} / 截断 {truncated}（共 {turns} 轮）',
                    {
                      bodyCaptured: data.evidence.bodyCaptured,
                      headerOnly: data.evidence.headerOnly,
                      missing: data.evidence.missing,
                      legacy: data.evidence.legacy,
                      sseFirstLast: data.evidence.sseFirstLast,
                      truncated: data.evidence.truncated,
                      turns: data.evidence.turns,
                    },
                  )}
                </Typography.Text>
              ) : null}
            </div>
          }
        />
      ) : null}

      {data.calls.length === 0 ? (
        <Typography.Text type="secondary">{t('暂无工具调用记录')}</Typography.Text>
      ) : (
        groups.map((group) => (
          <div key={group.key} style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
            <Typography.Text strong style={{ fontSize: 13 }}>
              {group.label}
            </Typography.Text>
            {group.calls.map((call) => (
              <CallBlock key={call.callId} call={call} turns={turns} onOpenRequest={onOpenRequest} />
            ))}
          </div>
        ))
      )}

      {data.truncatedCalls ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('工具调用超过上限，仅显示前 {count} 条', { count: data.calls.length })}
        </Typography.Text>
      ) : null}
    </div>
  );
}
