import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { ToolCall, ToolIndex } from '../api/types';
import { setActiveLang } from '../i18n';
import { buildTimeline } from './timeline';
import { Inspector } from './ToolTimeline';
import { LocalTracks } from './ToolTracks';

setActiveLang('zh-CN');

describe('ToolTracks & Inspector regressions', () => {
  it('skips turn-less calls when plotting LocalTracks points and sets type=button', () => {
    const index: ToolIndex = {
      turns: 5,
      bucketSize: 1,
      density: [1, 0, 0, 0, 0],
      activity: { main: [1] },
      dispatches: [],
    };
    const calls: ToolCall[] = [
      { callId: 'no-turn', requestId: 'r0', toolName: 'Bash', ts: '' },
      { callId: 't1', turn: 1, requestId: 'r1', toolName: 'Read', ts: '' },
    ];
    const model = buildTimeline(index, calls);
    const html = renderToStaticMarkup(
      <LocalTracks
        index={index}
        model={model}
        span={{ start: 1, end: 5 }}
        choose={() => {}}
        move={() => {}}
        visible={calls}
        current={calls[1]}
        filter={() => {}}
      />,
    );
    expect(html).not.toContain('NaN%');
    expect(html).not.toContain('Tundefined');
    expect(html).toContain('title="T1 · Read × 1"');
    expect(html).not.toMatch(/<button(?![^>]*type="button")/);
  });

  it('renders available arguments in Inspector even when a merged resultCallId row is missing', () => {
    const index: ToolIndex = {
      turns: 2,
      bucketSize: 1,
      density: [1, 0],
      activity: { main: [1, 2] },
      dispatches: [],
    };
    const call: ToolCall = {
      callId: 'call-arg',
      resultCallId: 'call-res-missing',
      turn: 1,
      resultTurn: 2,
      requestId: 'r1',
      resultRequestId: 'r2',
      toolName: 'Bash',
      ts: '',
    };
    const model = buildTimeline(index, [call]);
    const rows = new Map<string, ToolCall>([
      ['call-arg', { ...call, arguments: '{"command":"ls -la"}' }],
    ]);
    const html = renderToStaticMarkup(
      <Inspector
        model={model}
        call={call}
        rows={rows}
        open={undefined}
        choose={() => {}}
        scope=""
        focus={() => {}}
      />,
    );
    expect(html).toContain('调用参数');
    expect(html).toContain('ls -la');
    expect(html).not.toContain('暂无调用正文');
    expect(html).not.toContain('工具结果');
  });
});
