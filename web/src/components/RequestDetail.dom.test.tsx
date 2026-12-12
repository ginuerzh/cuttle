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

afterEach(() => {
  document.body.innerHTML = '';
});

describe('RequestDetail preview toggle', () => {
  it('switches between the tree and the raw text', async () => {
    const host = document.createElement('div');
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(<RequestDetail request={row('r1', '{"model":"m1"}')} />);
    });

    // Default: structured. The raw one-line JSON is not shown as text.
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
    await act(async () => {
      segment(host, '原文')?.click();
    });
    expect(host.textContent).toContain('{"model":"m1"}');

    // Same drawer, new request: back to the structured default.
    await act(async () => {
      root.render(<RequestDetail request={row('r2', '{"model":"m2"}')} />);
    });
    expect(host.textContent).toContain('m2');
    expect(host.textContent).not.toContain('{"model":"m2"}');

    await act(async () => {
      root.unmount();
    });
  });
});
