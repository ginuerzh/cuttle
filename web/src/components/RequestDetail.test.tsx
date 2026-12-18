import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import type { RequestRow } from '../api/types';
import { setActiveLang } from '../i18n';
import { HeaderDirection, RequestDetail } from './RequestDetail';

setActiveLang('zh-CN');

afterEach(() => setActiveLang('zh-CN'));

const base: RequestRow = {
  requestId: 'r',
  sid: 'r',
  ts: '2026-11-06T00:00:00Z',
  model: 'm',
  provider: 'p_0000000001',
  providerName: 'p',
  node: '',
  nodeName: '',
  route: '',
  routeName: '',
  gatewayKey: '',
  gatewayKeyName: '',
  protocol: 'chat',
  effort: 'high',
  status: 200,
  durationMs: 12,
  inputTokens: 1500,
  outputTokens: 2500,
  cachedTokens: 0,
  stream: true,
  finishReason: 'stop',
  sawDone: true,
  bytesIn: 100,
  bytesOut: 200,
};

describe('RequestDetail', () => {
  it('shows the request effort and the shared count units', () => {
    const html = renderToStaticMarkup(<RequestDetail request={base} />);

    expect(html).toContain('effort');
    expect(html).toContain('high');
    expect(html).toContain('1.5K');
    expect(html).toContain('2.5K');
  });

  it('renders an unspecified effort as a dash', () => {
    expect(renderToStaticMarkup(<RequestDetail request={{ ...base, effort: '' }} />)).toContain('—');
    expect(renderToStaticMarkup(<RequestDetail request={{ ...base, effort: 'none' }} />)).toContain('—');
  });

  it('labels the route, provider, node and gateway key from the backend names', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          provider: 'p_deleted0001',
          providerName: 'DeepSeek 官方',
          route: 'r_deleted0001',
          routeName: 'strong',
          node: 'n_deleted0001',
          nodeName: 'ds-strong',
          gatewayKey: 'gk_deleted001',
          gatewayKeyName: 'claude-code',
        }}
      />,
    );

    expect(html).toContain('DeepSeek 官方');
    expect(html).toContain('strong');
    expect(html).toContain('ds-strong');
    expect(html).toContain('claude-code');
    expect(html).not.toContain('p_deleted0001');
    expect(html).not.toContain('r_deleted0001');
    expect(html).not.toContain('gk_deleted001');
  });

  it('lists the discarded upstream attempts with their status and message', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          retries: 1,
          attempts: [
            {
              requestId: 'r',
              attempt: 0,
              ts: '2026-11-06T00:00:00Z',
              route: 'r_0000000001',
              routeName: 'strong',
              node: 'n_0000000001',
              nodeName: 'ds-strong',
              provider: 'p_0000000001',
              providerName: 'DeepSeek 官方',
              status: 429,
              error: 'rate limit exceeded',
              errorClass: 'quota',
              durationMs: 40,
              bytesIn: 100,
              bytesOut: 20,
            },
          ],
        }}
      />,
    );

    expect(html).toContain('上游尝试');
    expect(html).toContain('#1');
    expect(html).toContain('429');
    expect(html).toContain('rate limit exceeded');
    expect(html).toContain('40ms');
    expect(html).toContain('DeepSeek 官方/ds-strong');
    expect(html.indexOf('上游尝试')).toBeLessThan(html.indexOf('捕获详情'));
  });

  it('shows a failed dial as a status-less attempt', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          attempts: [
            {
              requestId: 'r',
              attempt: 2,
              ts: '2026-11-06T00:00:00Z',
              routeName: '',
              nodeName: '',
              providerName: '',
              status: 0,
              error: 'dial tcp: connection refused',
              durationMs: 5,
              bytesIn: 0,
              bytesOut: 0,
            },
          ],
        }}
      />,
    );

    expect(html).toContain('#3');
    expect(html).toContain('连接失败');
    expect(html).toContain('dial tcp: connection refused');
    expect(html).toContain('unrouted');
  });

  it('omits the attempt section when the row carries none', () => {
    expect(renderToStaticMarkup(<RequestDetail request={base} />)).not.toContain('上游尝试');
    expect(renderToStaticMarkup(<RequestDetail request={{ ...base, attempts: [] }} />)).not.toContain('上游尝试');
  });
});

describe('RequestDetail capture markers', () => {
  it('shows the capture origin and SSE retention when present', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:sample',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            captureOrigin: 'rule',
            sseRetention: 'first_last',
          },
        }}
      />,
    );

    expect(html).toContain('捕获来源');
    expect(html).toContain('rule');
    expect(html).toContain('SSE 留存');
    expect(html).toContain('first_last');
  });

  it('hides the capture markers when they are absent or empty', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:header',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
          },
        }}
      />,
    );

    expect(html).not.toContain('捕获来源');
    expect(html).not.toContain('SSE 留存');
  });
});

describe('RequestDetail header pairs', () => {
  it('collapses both directions and hides their values', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:header',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: {
              'x-changed': 'client-value',
              'x-only-client': 'only-before',
              'x-same': 'same-value',
            },
            requestHeadersForwarded: {
              'x-changed': 'forwarded-value',
              'x-only-forwarded': 'only-after',
              'x-same': 'same-value',
            },
            responseHeadersOriginal: { 'x-resp-changed': 'upstream-value' },
            responseHeaders: { 'x-resp-changed': 'delivered-value' },
          },
        }}
      />,
    );

    // Row rendering is covered by the HeaderDirection tests; here only the
    // folded surface shows: a label with its row count and none of the values.
    expect(html).toContain('请求头 (4)');
    expect(html).toContain('响应头 (1)');
    expect(html).not.toContain('client-value');
    expect(html).not.toContain('forwarded-value');
    expect(html).not.toContain('upstream-value');
    expect(html).not.toContain('delivered-value');
  });

  it('shows one panel for a single-map direction and hides the absent one', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:header',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-single': 'single-value' },
          },
        }}
      />,
    );

    expect(html).toContain('请求头 (1)');
    expect(html).not.toContain('x-single');
    // The response direction has neither map, so it is hidden entirely.
    expect(html).not.toContain('响应头');
  });

  it('shows one panel for an original-only response map', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:header',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            responseHeadersOriginal: { 'x-orig': 'orig-value' },
          },
        }}
      />,
    );

    expect(html).toContain('响应头 (1)');
    expect(html).not.toContain('x-orig');
    expect(html).not.toContain('请求头');
  });

  it('shows a truncated tag when headerSnapshot is in truncatedFields', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:header',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1' },
            requestHeadersForwarded: { 'x-a': '1' },
            truncatedFields: ['headerSnapshot'],
          },
        }}
      />,
    );

    expect(html).toContain('请求头');
    expect(html).toContain('已截断');
  });

  it('renders a truncated preview as a glyph, not a text tag', () => {
    setActiveLang('en-US');
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestOriginal: '{"x":1}',
            truncatedFields: ['requestOriginal'],
          },
        }}
      />,
    );
    // Exactly one badge, in the preview heading. `base` carries no `truncated`,
    // so the 流式终止 suffix cannot be the source and this covers the Preview path.
    expect(html.split('aria-label="Truncated"').length - 1).toBe(1);
    expect(html).not.toContain('已截断');
  });

  it('renders the stream truncation hint as a glyph in the stream termination row', () => {
    const html = renderToStaticMarkup(<RequestDetail request={{ ...base, stream: true, truncated: true }} />);
    expect(html.split('aria-label="已截断"').length - 1).toBe(1);
    expect(html.split('已截断').length - 1).toBe(1);
  });

  it('omits the truncation badge when truncatedFields names another field', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1' },
            truncatedFields: ['requestOriginal'],
          },
        }}
      />,
    );
    expect(html).not.toContain('aria-label="已截断"');
  });
});

describe('RequestDetail subagent marker', () => {
  it('shows the marker source for a subagent request', () => {
    const html = renderToStaticMarkup(
      <RequestDetail request={{ ...base, subagent: true, subagentSource: 'opencode' }} />,
    );
    expect(html).toContain('标记来源');
    expect(html).toContain('opencode');
  });

  it('omits the marker row for a lead request', () => {
    const html = renderToStaticMarkup(<RequestDetail request={{ ...base, subagent: false }} />);
    expect(html).not.toContain('标记来源');
  });
});

const dir = (before: Record<string, string>, after: Record<string, string>) =>
  renderToStaticMarkup(
    <HeaderDirection beforeLabel="客户端发送" afterLabel="转发到上游" before={before} after={after} />,
  );

describe('HeaderDirection', () => {
  it('draws a repeated header once, with no second line or empty table header', () => {
    const html = dir({ 'x-same': 'same-value' }, { 'x-same': 'same-value' });
    expect(html.split('same-value').length - 1).toBe(1);
    expect(html).not.toContain('color:var(--gw-warning)');
    expect(html).not.toContain('<thead');
  });

  it('stacks both values when they differ, the second one painted', () => {
    const html = dir({ 'x-c': 'client-value' }, { 'x-c': 'forwarded-value' });
    expect(html.split('client-value').length - 1).toBe(1);
    expect(html.split('forwarded-value').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
    // Before above, after below, and the paint sitting between them means it is
    // on the after line. Swapping the two lines would invert what the drawer says.
    expect(html.indexOf('client-value')).toBeLessThan(html.indexOf('color:var(--gw-warning)'));
    expect(html.indexOf('color:var(--gw-warning)')).toBeLessThan(html.indexOf('forwarded-value'));
  });

  it('shows a dash above an injected header', () => {
    const html = dir({}, { 'x-api-key': 'sk-injected' });
    expect(html.split('—').length - 1).toBe(1);
    expect(html.split('sk-injected').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('shows a dash below a stripped header', () => {
    const html = dir({ 'accept-encoding': 'gzip, br' }, {});
    expect(html.split('gzip, br').length - 1).toBe(1);
    expect(html.split('—').length - 1).toBe(1);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('treats an empty value as present rather than missing', () => {
    const html = dir({ 'x-empty': '' }, { 'x-empty': 'filled' });
    expect(html.split('—').length - 1).toBe(0);
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(1);
  });

  it('renders two identical empty values as a blank line, not a dash', () => {
    const html = dir({ 'x-e': '' }, { 'x-e': '' });
    expect(html.split('—').length - 1).toBe(0);
    expect(html).not.toContain('color:var(--gw-warning)');
  });

  it('keeps keys that differ only in case as separate rows', () => {
    const html = dir({ Accept: 'a' }, { accept: 'b' });
    expect(html).toContain('Accept');
    expect(html).toContain('accept');
    expect(html.split('color:var(--gw-warning)').length - 1).toBe(2);
  });

  it('renders a single populated map flat, without a second line', () => {
    const html = renderToStaticMarkup(
      <HeaderDirection beforeLabel="客户端发送" afterLabel="转发到上游" before={{ 'x-single': 'single-value' }} />,
    );
    expect(html.split('single-value').length - 1).toBe(1);
    expect(html).not.toContain('color:var(--gw-warning)');
    // A flat list has no before/after, so no line carries a direction label.
    expect(html).not.toContain('客户端发送');
  });

  it('labels the stacked lines and keeps the union sorted', () => {
    const html = dir(
      { 'x-changed': 'client-value', 'x-only-client': 'only-before', 'x-same': 'same-value' },
      { 'x-changed': 'forwarded-value', 'x-only-forwarded': 'only-after', 'x-same': 'same-value' },
    );

    // The direction of each line lives on its title, not on a visible caption.
    expect(html).toContain('title="客户端发送"');
    expect(html).toContain('title="转发到上游"');

    expect(html).toContain('client-value');
    expect(html).toContain('forwarded-value');
    expect(html).toContain('only-before');
    expect(html).toContain('only-after');
    expect(html.split('same-value').length - 1).toBe(1);

    // A key present on one side only shows a dash on the other line.
    expect(html.slice(html.indexOf('x-only-client'), html.indexOf('x-only-forwarded'))).toContain('—');
    expect(html.slice(html.indexOf('x-only-forwarded'), html.indexOf('x-same'))).toContain('—');

    // Sorted union order.
    expect(html.indexOf('x-changed')).toBeLessThan(html.indexOf('x-only-client'));
    expect(html.indexOf('x-only-client')).toBeLessThan(html.indexOf('x-only-forwarded'));
    expect(html.indexOf('x-only-forwarded')).toBeLessThan(html.indexOf('x-same'));
  });
});

describe('RequestDetail header panels', () => {
  it('titles each panel with its row count and keeps the values collapsed', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1', 'x-b': '2' },
            requestHeadersForwarded: { 'x-a': '1' },
            responseHeadersOriginal: { 'x-r': 'r' },
            responseHeaders: { 'x-r': 'r' },
          },
        }}
      />,
    );
    expect(html).toContain('请求头 (2)');
    expect(html).toContain('响应头 (1)');
    expect(html).not.toContain('x-a');
    expect(html).not.toContain('x-r');
  });

  it('renders no panel when both maps of a direction are empty', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: {},
            requestHeadersForwarded: {},
          },
        }}
      />,
    );
    expect(html).not.toContain('请求头');
    expect(html).not.toContain('响应头');
    // No stray empty panel either: the shell must not render at all.
    expect(html).not.toContain('ant-collapse');
  });

  it('keeps the truncation glyph visible while collapsed', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:headers',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestHeaders: { 'x-a': '1' },
            truncatedFields: ['headerSnapshot'],
          },
        }}
      />,
    );
    expect(html).toContain('请求头 (1)');
    expect(html).toContain('aria-label="已截断"');
  });
});

describe('RequestDetail copy action', () => {
  it('renders the requestId copy button as an icon-only action', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          requestId: 'req-copy-1',
          sid: 'sid-1',
          ts: '2026-11-08T12:00:00Z',
          provider: 'p1',
          model: 'm1',
          status: 200,
          durationMs: 10,
          inputTokens: 1,
          outputTokens: 1,
        } as Parameters<typeof RequestDetail>[0]['request']}
      />,
    );
    expect(html).toContain('aria-label="复制"');
    expect(html).not.toContain('>复制<');
  });
});

describe('RequestDetail structured previews', () => {
  const withBody = (text: string) =>
    renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:errors',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 0,
            requestOriginal: text,
          },
        }}
      />,
    );

  it('shows the raw/structured toggle on a parseable preview', () => {
    const html = withBody('{"model":"m1","max_tokens":64}');
    expect(html).toContain('原文');
    expect(html).toContain('结构');
  });

  it('folds previews by default like the header panels: the body is not rendered open', () => {
    const html = withBody('{"sentinel_key":"sentinel_val","max_tokens":64}');
    // Collapsed Collapse bodies are not mounted, so neither the tree
    // keys nor the raw JSON appear in the SSR markup.
    expect(html).not.toContain('sentinel_key');
    expect(html).not.toContain('sentinel_val');
    expect(html).not.toContain('max_tokens');
    expect(html).not.toContain('{&quot;sentinel_key&quot;:&quot;sentinel_val&quot;');
  });

  it('falls back to raw text with no toggle when the body does not parse', () => {
    const html = withBody('{"sentinel_key":"sentinel_val","max_to');
    // Folded by default, so the raw text is not mounted either; the
    // toggle segment (结构) must be absent — body renders raw once opened
    // (covered by the DOM tests).
    expect(html).not.toContain('sentinel_val');
    expect(html).not.toContain('结构');
    expect(html).toContain('原始请求');
  });

  it('parses SSE payloads instead of showing the framing', () => {
    const html = renderToStaticMarkup(
      <RequestDetail
        request={{
          ...base,
          capture: {
            reason: 'mode:errors',
            createdAt: '2026-11-06T00:00:00Z',
            sseEvents: 1,
            sseFirstOriginal: 'event: message\ndata: {"id":"chatcmpl-sse-1","object":"chat.completion.chunk"}\n\n',
          },
        }}
      />,
    );
    // Folded by default: no payload content and no framing in the SSR markup.
    expect(html).not.toContain('chatcmpl-sse-1');
    expect(html).not.toContain('data: {');
  });
});
