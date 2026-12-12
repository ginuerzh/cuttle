// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { BreakdownPanel } from './BreakdownPanel';
import { setActiveLang } from '../i18n';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function render(el: React.ReactNode) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(el);
  });
  return { container, root };
}

if (typeof window !== 'undefined' && !window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }),
  });
}

beforeEach(() => setActiveLang('zh-CN'));

describe('BreakdownPanel', () => {
  it('renders Top-N bars with avgTtftMs, Others row, active highlight, and click callback', () => {
    const onSelectKey = vi.fn();
    const onGroupByChange = vi.fn();

    const { container } = render(
      <BreakdownPanel
        groupBy="node"
        onGroupByChange={onGroupByChange}
        activeKey="n1"
        onSelectKey={onSelectKey}
        data={{
          groupBy: 'node',
          kpi: {
            requests: 10,
            errors: 2,
            errorRate: 0.2,
            retriedRequests: 1,
            totalAttempts: 11,
            truncated: 0,
            earlyFinish: 0,
            inputTokens: 1000,
            outputTokens: 200,
            cachedTokens: 400,
            cacheHitRate: 0.4,
          },
          items: [
            {
              key: 'n1',
              label: 'Claude Main',
              requests: 6,
              errors: 1,
              retriedRequests: 1,
              truncated: 0,
              inputTokens: 600,
              outputTokens: 120,
              cachedTokens: 300,
              avgTtftMs: 420,
            },
            {
              key: 'n2',
              label: 'Claude Backup',
              requests: 2,
              errors: 1,
              retriedRequests: 0,
              truncated: 0,
              inputTokens: 200,
              outputTokens: 40,
              cachedTokens: 100,
              avgTtftMs: 800,
            },
          ],
          others: {
            key: '__others__',
            requests: 2,
            errors: 0,
            retriedRequests: 0,
            truncated: 0,
            inputTokens: 200,
            outputTokens: 40,
            cachedTokens: 0,
            avgTtftMs: 550,
          },
        }}
      />,
    );

    const n1Btn = container.querySelector('[data-breakdown-key="n1"]') as HTMLButtonElement;
    const n2Btn = container.querySelector('[data-breakdown-key="n2"]') as HTMLButtonElement;
    expect(n1Btn.getAttribute('data-active')).toBe('1');
    expect(n2Btn.getAttribute('data-active')).toBe('0');
    expect(container.textContent).toContain('Claude Main');
    expect(container.textContent).toContain('420ms');
    expect(container.querySelector('[data-breakdown-others="1"]')?.textContent).toContain('其他');
    expect(container.querySelector('[data-breakdown-others="1"]')?.textContent).toContain('550ms');

    act(() => {
      n2Btn.click();
    });
    expect(onSelectKey).toHaveBeenCalledWith('node', 'n2');
  });

  it('renders empty-key rows as non-interactive without firing onSelectKey', () => {
    const onSelectKey = vi.fn();
    const { container } = render(
      <BreakdownPanel
        groupBy="route"
        onGroupByChange={() => undefined}
        onSelectKey={onSelectKey}
        data={{
          groupBy: 'route',
          kpi: {
            requests: 4,
            errors: 0,
            errorRate: 0,
            retriedRequests: 0,
            totalAttempts: 4,
            truncated: 0,
            earlyFinish: 0,
            inputTokens: 0,
            outputTokens: 0,
            cachedTokens: 0,
            cacheHitRate: 0,
          },
          items: [
            {
              key: '',
              requests: 4,
              errors: 0,
              retriedRequests: 0,
              truncated: 0,
              inputTokens: 0,
              outputTokens: 0,
              cachedTokens: 0,
            },
          ],
        }}
      />,
    );

    const row = container.querySelector('[data-breakdown-key=""]') as HTMLElement;
    expect(row.tagName).toBe('DIV');
    act(() => {
      row.click();
    });
    expect(onSelectKey).not.toHaveBeenCalled();
  });
});
