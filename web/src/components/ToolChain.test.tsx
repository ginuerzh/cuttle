import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import type { ConversationTurn, ToolCall, ToolCallsResponse } from '../api/types';
import { setActiveLang, translateFor } from '../i18n';
import { ToolChain, gapLabel, groupToolCalls, turnBadgeRequestId } from './ToolChain';

setActiveLang('zh-CN');

afterEach(() => setActiveLang('zh-CN'));

function turn(over: Partial<ConversationTurn>): ConversationTurn {
  return {
    turn: 1,
    requestId: 'req-1',
    ts: '2026-12-18T00:00:00Z',
    status: 200,
    durationMs: 10,
    inputTokens: 1,
    outputTokens: 1,
    cachedTokens: 0,
    ...over,
  };
}

const turns: ConversationTurn[] = [
  turn({ turn: 1, requestId: 'req-1', ts: '2026-12-18T00:00:01Z' }),
  turn({ turn: 2, requestId: 'req-2', ts: '2026-12-18T00:00:02Z' }),
  turn({ turn: 3, requestId: 'req-3', ts: '2026-12-18T00:00:03Z', subagent: true }),
  turn({ turn: 4, requestId: 'req-4', ts: '2026-12-18T00:00:04Z', subagent: true, agentId: 'abcdef123456' }),
  turn({ turn: 5, requestId: 'req-5', ts: '2026-12-18T00:00:05Z', subagent: true, agentId: 'abcdef123456' }),
];

function call(over: Partial<ToolCall>): ToolCall {
  return {
    callId: 'c1',
    requestId: 'req-1',
    toolName: 'Bash',
    arguments: '{"command":"ls"}',
    result: 'ok-output',
    resultRequestId: 'req-2',
    ts: '2026-12-18T00:00:01Z',
    originTurn: 1,
    ...over,
  };
}

function data(over: Partial<ToolCallsResponse>): ToolCallsResponse {
  return { calls: [call({})], truncatedCalls: false, ...over };
}

describe('gapLabel', () => {
  it('labels every gap kind', () => {
    expect(gapLabel({ kind: 'legacy', turn: 3 })).toBe('第 T3 轮：旧数据（审计状态未知）');
    expect(gapLabel({ kind: 'audit_off', turn: 4 })).toBe('第 T4 轮：审计已关闭');
    expect(gapLabel({ kind: 'audit_unavailable', turn: 5 })).toBe('第 T5 轮：请求未经过审计通道');
    expect(gapLabel({ kind: 'truncated_turns' })).toBe('会话超过 1000 轮，仅分析前 1000 轮');
    expect(gapLabel({ kind: 'truncated_calls' })).toBe('工具调用列表被截断');
    expect(gapLabel({ kind: 'arguments_truncated', turn: 6 })).toBe('第 T6 轮：参数被截断');
    expect(gapLabel({ kind: 'result_truncated', turn: 8 })).toBe('第 T8 轮：结果被截断');
    expect(gapLabel({ kind: 'orphan_result' })).toBe('孤立结果（无对应调用）');
    expect(gapLabel({ kind: 'missing_result', turn: 9 }, call({ toolName: 'Read' }))).toBe('第 T9 轮 Read：未记录结果');
    expect(gapLabel({ kind: 'tail_call_missing', turn: 10 })).toBe('第 T10 轮：末轮工具调用未组装');
  });

  it('falls back to the call origin turn and tool name when the gap omits them', () => {
    expect(gapLabel({ kind: 'arguments_truncated' }, call({ originTurn: 7 }))).toBe('第 T7 轮：参数被截断');
    expect(gapLabel({ kind: 'missing_result' }, call({ originTurn: 2, toolName: 'Write' }))).toBe(
      '第 T2 轮 Write：未记录结果',
    );
    expect(gapLabel({ kind: 'orphan_result' }, undefined)).toBe('孤立结果（无对应调用）');
    expect(gapLabel({ kind: 'result_truncated' })).toBe('第 T? 轮：结果被截断');
    expect(gapLabel({ kind: 'something_else' })).toBe('something_else');
  });
});

describe('groupToolCalls', () => {
  it('groups main, agent, bare subagent and unknown in order', () => {
    const groups = groupToolCalls(
      [
        call({ callId: 'unknown', requestId: 'req-missing', originTurn: 0, originUnknown: true, ts: '2026-12-18T00:00:09Z' }),
        call({ callId: 'sub', requestId: 'req-3', originTurn: 3, originSubagent: true, originAgentId: '', ts: '2026-12-18T00:00:03Z' }),
        call({
          callId: 'agent',
          requestId: 'req-4',
          originTurn: 4,
          originAgentId: 'abcdef123456',
          ts: '2026-12-18T00:00:04Z',
        }),
        call({ callId: 'main', requestId: 'req-1', originTurn: 1 }),
      ],
      turns,
    );

    expect(groups.map((g) => g.key)).toEqual(['main', 'subagent', 'agent:abcdef123456', 'unknown']);
    expect(groups.map((g) => g.label)).toEqual(['主对话', '子代理', '子代理 abcdef12', '来源未知']);
  });

  it('attributes origin-less calls through their request turn', () => {
    const groups = groupToolCalls(
      [
        call({ callId: 'derived-agent', requestId: 'req-4', originTurn: 0, originUnknown: true, ts: '2026-12-18T00:00:04Z' }),
        call({ callId: 'derived-sub', requestId: 'req-3', originTurn: 0, ts: '2026-12-18T00:00:03Z' }),
        call({ callId: 'derived-main', requestId: 'req-2', originTurn: 0, ts: '2026-12-18T00:00:02Z' }),
      ],
      turns,
    );

    expect(groups.map((g) => g.key)).toEqual(['main', 'subagent', 'agent:abcdef123456']);
    expect(groups[2].label).toBe('子代理 abcdef12');
  });

  it('sorts within a group by effective turn then timestamp', () => {
    const groups = groupToolCalls(
      [
        call({ callId: 'later', requestId: 'req-2', originTurn: 2, ts: '2026-12-18T00:00:02Z' }),
        call({ callId: 'earlier-same-turn', requestId: 'req-1', originTurn: 1, ts: '2026-12-18T00:00:01Z' }),
        call({ callId: 'derived', requestId: 'req-1', originTurn: 0, ts: '2026-12-18T00:00:00.500Z' }),
      ],
      turns,
    );

    expect(groups).toHaveLength(1);
    expect(groups[0].calls.map((c) => c.callId)).toEqual(['derived', 'earlier-same-turn', 'later']);
  });

  it('orders subagent groups by earliest effective turn', () => {
    const groups = groupToolCalls(
      [
        call({ callId: 'agent-late', requestId: 'req-5', originTurn: 5, originAgentId: 'zzzzzzzz9999', ts: '2026-12-18T00:00:05Z' }),
        call({ callId: 'sub-early', requestId: 'req-3', originTurn: 3, originSubagent: true, ts: '2026-12-18T00:00:03Z' }),
      ],
      turns,
    );
    expect(groups.map((g) => g.key)).toEqual(['subagent', 'agent:zzzzzzzz9999']);
  });
});

describe('ToolChain banner', () => {
  it('shows the complete verdict with the heuristic caveat', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({
          calls: [call({ pairing: 'heuristic' })],
          completeness: { verdict: 'complete', gaps: [], caveats: ['heuristic_pairing'] },
          evidence: { turns: 2, captured: 2, bodyCaptured: 2, headerOnly: 0, missing: 0, legacy: 0, sseFirstLast: 0, truncated: 0 },
        })}
        turns={turns}
      />,
    );
    expect(html).toContain('工具链完整');
    expect(html).toContain('Gemini 配对为启发式（1 条）');
    expect(html).toContain('原始捕获：正文 2');
  });

  it('shows gapped labels and the evidence line', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({
          completeness: {
            verdict: 'gapped',
            gaps: [
              { kind: 'legacy', turn: 1, requestId: 'req-1' },
              { kind: 'missing_result', turn: 1, callId: 'c1', requestId: 'req-1' },
              { kind: 'orphan_result', callId: 'c-orphan' },
            ],
            caveats: ['unknown_origin'],
          },
          evidence: { turns: 5, captured: 3, bodyCaptured: 1, headerOnly: 1, missing: 1, legacy: 2, sseFirstLast: 1, truncated: 1 },
        })}
        turns={turns}
        onOpenRequest={() => {}}
      />,
    );
    expect(html).toContain('工具链不完整');
    expect(html).toContain('第 T1 轮：旧数据（审计状态未知）');
    expect(html).toContain('第 T1 轮 Bash：未记录结果');
    expect(html).toContain('孤立结果（无对应调用）');
    expect(html).toContain('1 条调用无法归属到前一轮');
    expect(html).toContain('原始捕获：正文 1 / 仅头部 1 / 缺失 1 / 旧行 2 / 仅首尾 SSE 1 / 截断 1（共 5 轮）');
  });

  it('renders a known-request gap as a button and an unknown-request gap as plain text', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({
          completeness: {
            verdict: 'gapped',
            gaps: [
              { kind: 'legacy', turn: 1, requestId: 'req-1' },
              { kind: 'legacy', turn: 99, requestId: 'req-missing' },
            ],
          },
        })}
        turns={turns}
        onOpenRequest={() => {}}
      />,
    );
    expect(html).toContain('<button');
    expect(html).toContain('第 T1 轮：旧数据（审计状态未知）');
    // Unknown requestId must not be a dead button: label as plain span.
    expect(html).toContain('<span>第 T99 轮：旧数据（审计状态未知）</span>');
  });

  it('shows the unknown verdict', () => {
    const html = renderToStaticMarkup(
      <ToolChain data={data({ completeness: { verdict: 'unknown', gaps: [] } })} turns={turns} />,
    );
    expect(html).toContain('完整性未知');
  });
});

describe('ToolChain calls', () => {
  it('renders groups, turn badges, result arrow and tags', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({
          calls: [
            call({
              callId: 'main-error',
              requestId: 'req-1',
              originTurn: 1,
              resultRequestId: 'req-2',
              isError: true,
              argumentsTruncated: true,
              resultTruncated: true,
              pairing: 'heuristic',
              originUnknown: true,
            }),
            call({
              callId: 'agent-call',
              requestId: 'req-4',
              originTurn: 4,
              originAgentId: 'abcdef123456',
              resultRequestId: 'req-5',
            }),
          ],
        })}
        turns={turns}
        onOpenRequest={() => {}}
      />,
    );
    expect(html.indexOf('主对话')).toBeLessThan(html.indexOf('子代理 abcdef12'));
    expect(html).toContain('$');
    expect(html).toContain('Bash');
    expect(html).toContain('T1');
    expect(html).toContain('→ T2');
    expect(html).toContain('错误');
    expect(html).toContain('参数截断');
    expect(html).toContain('结果截断');
    expect(html).toContain('启发式配对');
    expect(html).toContain('来源未知');
    expect(html).toContain('已截断（上限 8 KiB）');
    expect(html).toContain('{&quot;command&quot;:&quot;ls&quot;}');
    expect(html).toContain('ok-output');
  });

  it('renders an orphan result only, with the unknown-tool heading', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({
          calls: [call({ callId: 'o1', toolName: '', arguments: '', result: 'orphan-result-body', orphan: true, originTurn: 0 })],
        })}
        turns={turns}
      />,
    );
    expect(html).toContain('未知工具调用');
    expect(html).toContain('孤立结果');
    expect(html).toContain('orphan-result-body');
  });

  it('shows the missing-result placeholder when no result request is recorded', () => {
    const html = renderToStaticMarkup(
      <ToolChain
        data={data({ calls: [call({ resultRequestId: '', result: '' })] })}
        turns={turns}
      />,
    );
    expect(html).toContain('未记录结果');
  });

  it('collapses a long argument behind a toggle and shows a short one directly', () => {
    const longArg = `{"sentinel":"${'x'.repeat(500)}"}`;
    const html = renderToStaticMarkup(
      <ToolChain data={data({ calls: [call({ arguments: longArg })] })} turns={turns} />,
    );
    expect(html).not.toContain('sentinel');
    expect(html).toContain('展开');

    const short = renderToStaticMarkup(
      <ToolChain data={data({ calls: [call({ arguments: '{"short":"visible"}', result: 'short-result' })] })} turns={turns} />,
    );
    expect(short).toContain('visible');
    expect(short).toContain('short-result');
    expect(short).not.toContain('展开');
  });

  it('shows the truncated-calls footer', () => {
    const html = renderToStaticMarkup(
      <ToolChain data={data({ truncatedCalls: true })} turns={turns} />,
    );
    expect(html).toContain('工具调用超过上限，仅显示前 1 条');
  });
});

describe('turn badge link target', () => {
  it('links to the origin request for a request-sourced call in the previous turn', () => {
    const requestSourced = call({
      requestId: 'req-2',
      originTurn: 1,
      originRequestId: 'req-1',
      resultRequestId: 'req-2',
    });
    expect(turnBadgeRequestId(requestSourced)).toBe('req-1');
  });

  it('falls back to the call request when there is no origin request id', () => {
    expect(turnBadgeRequestId(call({ requestId: 'req-2', originTurn: 0 }))).toBe('req-2');
    expect(turnBadgeRequestId(call({ requestId: 'req-2', originTurn: 0, originRequestId: '' }))).toBe('req-2');
  });
});

describe('ToolChain states', () => {
  it('renders loading, failed with retry and empty states', () => {
    expect(renderToStaticMarkup(<ToolChain data={null} turns={turns} loading />)).toContain('加载中…');

    const failed = renderToStaticMarkup(<ToolChain data={null} turns={turns} failed onRetry={() => {}} />);
    expect(failed).toContain('工具调用加载失败');
    expect(failed).toContain('重试');

    expect(
      renderToStaticMarkup(<ToolChain data={{ calls: [], truncatedCalls: false }} turns={turns} />),
    ).toContain('暂无工具调用记录');
    expect(renderToStaticMarkup(<ToolChain data={null} turns={turns} />)).toContain('暂无工具调用记录');
  });
});

describe('ToolChain translations', () => {
  it('has en-US entries for the new keys', () => {
    const cases: Array<[string, Record<string, string | number> | undefined, string]> = [
      ['工具链', undefined, 'Tool chain'],
      ['完整性未知', undefined, 'Completeness unknown'],
      ['工具链完整', undefined, 'Tool chain complete'],
      ['工具链不完整', undefined, 'Tool chain incomplete'],
      ['未记录结果', undefined, 'No result recorded'],
      ['启发式配对', undefined, 'Heuristic pairing'],
      ['主对话', undefined, 'Main conversation'],
      ['来源未知', undefined, 'Unknown origin'],
      ['未知工具调用', undefined, 'Unknown tool call'],
      ['参数截断', undefined, 'Arguments truncated'],
      ['结果截断', undefined, 'Result truncated'],
      ['孤立结果', undefined, 'Orphan result'],
      ['暂无工具调用记录', undefined, 'No tool calls recorded'],
      ['工具调用加载失败', undefined, 'Failed to load tool calls'],
      ['已截断（上限 8 KiB）', undefined, 'Truncated (8 KiB limit)'],
      ['原始捕获：正文 {bodyCaptured} / 仅头部 {headerOnly} / 缺失 {missing} / 旧行 {legacy} / 仅首尾 SSE {sseFirstLast} / 截断 {truncated}（共 {turns} 轮）',
        { bodyCaptured: 1, headerOnly: 2, missing: 3, legacy: 4, sseFirstLast: 5, truncated: 6, turns: 7 },
        'Raw capture: body 1 / headers only 2 / missing 3 / legacy 4 / SSE first-last only 5 / truncated 6 (7 turns total)'],
      ['第 T{turn} 轮：旧数据（审计状态未知）', { turn: 3 }, 'Turn T3: legacy data (audit state unknown)'],
      ['第 T{turn} 轮 {toolName}：未记录结果', { turn: 9, toolName: 'Read' }, 'Turn T9 Read: no result recorded'],
      ['Gemini 配对为启发式（{count} 条）', { count: 2 }, 'Gemini pairing is heuristic (2)'],
      ['{count} 条调用无法归属到前一轮', { count: 3 }, '3 calls could not be attributed to a previous turn'],
      ['工具调用超过上限，仅显示前 {count} 条', { count: 4 }, 'Tool calls exceed the limit; showing the first 4'],
    ];
    for (const [key, params, expected] of cases) {
      expect(translateFor('en-US', key, params)).toBe(expected);
    }
  });
});
