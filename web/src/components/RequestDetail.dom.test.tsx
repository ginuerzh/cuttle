// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { RequestDetail } from './RequestDetail';
import type { RequestRow } from '../api/types';
import { setActiveLang } from '../i18n';

setActiveLang('zh-CN');

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

window.matchMedia = vi.fn().mockReturnValue({
  matches: false,
  media: '',
  addEventListener: vi.fn(),
  removeEventListener: vi.fn(),
  addListener: vi.fn(),
  removeListener: vi.fn(),
  dispatchEvent: vi.fn(),
}) as unknown as typeof window.matchMedia;

const row = (id: string, body: string): RequestRow =>
  ({
    requestId: id,
    sid: id,
    ts: '2026-11-06T00:00:00Z',
    model: 'm',
    provider: 'p',
    status: 200,
    durationMs: 1,
    inputTokens: 1,
    outputTokens: 1,
    capture: {
      reason: 'mode:errors',
      createdAt: '2026-11-06T00:00:00Z',
      sseEvents: 0,
      requestOriginal: body,
    },
  }) as RequestRow;

const segment = (root: HTMLElement, label: string) =>
  Array.from(root.querySelectorAll<HTMLElement>('.ant-segmented-item'))
    .find((el) => el.textContent?.trim() === label);

/**
 * The collapse header for the preview labelled `label`. The header text also
 * carries the 原文/结构 segmented control for parseable previews, so match by
 * inclusion rather than equality.
 */
const collapseHeader = (root: HTMLElement, label: string) =>
  Array.from(root.querySelectorAll<HTMLElement>('.ant-collapse-header'))
    .find((el) => el.textContent?.includes(label));

const expandPreview = async (host: HTMLElement, label: string) => {
  const header = collapseHeader(host, label);
  if (!header) throw new Error(`preview panel not found: ${label}`);
  await act(async () => {
    header.click();
  });
};

afterEach(() => {
  document.body.innerHTML = '';
});

describe('RequestDetail preview toggle', () => {
  it('folds previews by default and switches between the tree and the raw text once opened', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', '{"model":"m1"}')} />);
    });

    // Folded by default, like the header panels: no body content yet.
    expect(host.textContent).not.toContain('{"model":"m1"}');
    expect(host.textContent).not.toContain('"m1"');

    await expandPreview(host, '原始请求');

    // Open: structured by default. The raw one-line JSON is not shown as text.
    expect(host.textContent).toContain('model');

    await act(async () => {
      segment(host, '原文')?.click();
    });
    expect(host.textContent).toContain('{"model":"m1"}');

    await act(async () => {
      segment(host, '结构')?.click();
    });
    expect(host.textContent).toContain('model');
    expect(host.textContent).not.toContain('{"model":"m1"}');

    await act(async () => {
      root.unmount();
    });
  });

  it('resets the mode when the drawer swaps to another request', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', '{"model":"m1"}')} />);
    });
    await expandPreview(host, '原始请求');
    await act(async () => {
      segment(host, '原文')?.click();
    });
    expect(host.textContent).toContain('{"model":"m1"}');

    // Same drawer, new request: folded again with the structured default.
    await act(async () => {
      root.render(<RequestDetail request={row('r2', '{"model":"m2"}')} />);
    });
    expect(host.textContent).not.toContain('{"model":"m2"}');
    expect(host.textContent).not.toContain('"m2"');

    await expandPreview(host, '原始请求');
    expect(host.textContent).toContain('m2');
    expect(host.textContent).not.toContain('{"model":"m2"}');

    await act(async () => {
      root.unmount();
    });
  });

  it('carries the full long string on the leaf tooltip once opened', async () => {
    const long = 'x'.repeat(120);
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', JSON.stringify({ s: long }))} />);
    });
    await expandPreview(host, '原始请求');
    expect(host.querySelector(`[title="${long}"]`)).not.toBeNull();

    await act(async () => {
      root.unmount();
    });
  });

  it('keeps a dotted key distinct from the nested path in the tooltip lookup', async () => {
    const long = 'y'.repeat(120);
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', JSON.stringify({ 'a.b': long, a: { b: 'short' } }))} />);
    });
    await expandPreview(host, '原始请求');
    // Exactly one tooltip, on the flat dotted leaf; the nested `a.b` leaf is
    // short and must not inherit it (unescaped paths collide at `$.a.b`).
    expect(host.querySelectorAll(`[title="${long}"]`).length).toBe(1);

    await act(async () => {
      root.unmount();
    });
  });

  it('parses SSE payloads once opened, without the framing', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    const sseRow = {
      ...row('r1', ''),
      capture: {
        reason: 'mode:errors',
        createdAt: '2026-11-06T00:00:00Z',
        sseEvents: 1,
        sseFirstOriginal: 'event: message\ndata: {"id":"chatcmpl-sse-1","object":"chat.completion.chunk"}\n\n',
      },
    } as RequestRow;
    await act(async () => {
      root.render(<RequestDetail request={sseRow} />);
    });
    await expandPreview(host, 'SSE 首事件（原始）');
    expect(host.textContent).toContain('chatcmpl-sse-1');
    expect(host.textContent).not.toContain('data: {');

    await act(async () => {
      root.unmount();
    });
  });
});

describe('RequestDetail conversation link', () => {
  it('shows conversationTitle, truncated id, and fires onFocusConversation when clicked; omits when absent', async () => {
    const convId = 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234569999';
    const onFocus = vi.fn();
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);

    await act(async () => {
      root.render(
        <RequestDetail
          request={{
            ...row('r-conv', '{"model":"m1"}'),
            conversationId: convId,
            conversationTitle: 'Implement Phase 2 context curve',
          }}
          onFocusConversation={onFocus}
        />,
      );
    });

    expect(host.textContent).toContain('Implement Phase 2 context curve');
    expect(host.textContent).toContain('abcdef…9999');
    const btn = Array.from(host.querySelectorAll('button')).find((b) =>
      b.textContent?.includes('查看整段对话'),
    );
    expect(btn).toBeTruthy();
    await act(async () => {
      btn?.click();
    });
    expect(onFocus).toHaveBeenCalledWith(convId);

    // Without conversationId, the conversation row and button are omitted.
    await act(async () => {
      root.render(<RequestDetail request={row('r-plain', '{"model":"m1"}')} onFocusConversation={onFocus} />);
    });
    expect(host.textContent).not.toContain('查看整段对话');

    await act(async () => {
      root.unmount();
    });
  });
});
