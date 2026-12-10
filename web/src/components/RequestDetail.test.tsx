import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { RequestRow } from '../api/types';
import { setActiveLang } from '../i18n';
import { RequestDetail } from './RequestDetail';

setActiveLang('zh-CN');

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

describe('RequestDetail header pairs', () => {
  it('renders request and response header pairs with a diff marker for changed keys', () => {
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
            responseHeadersOriginal: {
              'x-resp-changed': 'upstream-value',
              'x-resp-same': 'resp-same',
            },
            responseHeaders: {
              'x-resp-changed': 'delivered-value',
              'x-resp-same': 'resp-same',
            },
          },
        }}
      />,
    );

    // One paired heading per direction, with both side labels.
    expect(html).toContain('请求头');
    expect(html).toContain('客户端发送');
    expect(html).toContain('转发到上游');
    expect(html).toContain('响应头');
    expect(html).toContain('上游返回');
    expect(html).toContain('返回客户端');

    // Both sides of a changed key, and one-sided keys, are shown.
    expect(html).toContain('client-value');
    expect(html).toContain('forwarded-value');
    expect(html).toContain('only-before');
    expect(html).toContain('only-after');
    expect(html).toContain('same-value');
    expect(html).toContain('upstream-value');
    expect(html).toContain('delivered-value');

    // Markers: x-changed, the two one-sided request keys, and x-resp-changed.
    // The unchanged keys (x-same, x-resp-same) carry none.
    expect(html.split('已变更').length - 1).toBe(4);

    // A key present on one side only shows a dash in the opposite cell.
    expect(html.slice(html.indexOf('x-only-client'), html.indexOf('x-only-forwarded'))).toContain('—');
    expect(html.slice(html.indexOf('x-only-forwarded'), html.indexOf('x-same'))).toContain('—');

    // Sorted union order within the request pair.
    expect(html.indexOf('x-changed')).toBeLessThan(html.indexOf('x-only-client'));
    expect(html.indexOf('x-only-client')).toBeLessThan(html.indexOf('x-only-forwarded'));
    expect(html.indexOf('x-only-forwarded')).toBeLessThan(html.indexOf('x-same'));
  });

  it('renders a single populated map flat, without a pair or a diff marker', () => {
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

    expect(html).toContain('请求头');
    expect(html).toContain('x-single');
    expect(html).toContain('single-value');
    expect(html).not.toContain('客户端发送');
    expect(html).not.toContain('转发到上游');
    expect(html).not.toContain('已变更');
    // The response direction has neither map, so it is hidden entirely.
    expect(html).not.toContain('响应头');
  });

  it('renders an original-only response map flat, without a pair or a marker', () => {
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

    expect(html).toContain('响应头');
    expect(html).toContain('x-orig');
    expect(html).toContain('orig-value');
    expect(html).not.toContain('上游返回');
    expect(html).not.toContain('返回客户端');
    expect(html).not.toContain('已变更');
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
    setActiveLang('zh-CN');
    // Exactly one badge, in the preview heading. `base` carries no `truncated`,
    // so the 流式终止 suffix cannot be the source and this covers the Preview path.
    expect(html.split('aria-label="Truncated"').length - 1).toBe(1);
    expect(html).not.toContain('已截断');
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
