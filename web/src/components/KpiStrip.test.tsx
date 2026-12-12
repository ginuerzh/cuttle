// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { KpiStrip } from './KpiStrip';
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

describe('KpiStrip', () => {
  it('renders 4 KPI cards with delta badges and fires pivot callbacks', () => {
    const onPivotErrors = vi.fn();
    const onPivotTruncated = vi.fn();
    const onPivotEarlyFinish = vi.fn();

    const { container } = render(
      <KpiStrip
        kpi={{
          requests: 100,
          errors: 5,
          errorRate: 0.05,
          retriedRequests: 8,
          totalAttempts: 112,
          truncated: 3,
          earlyFinish: 2,
          inputTokens: 50_000,
          outputTokens: 10_000,
          cachedTokens: 25_000,
          cacheHitRate: 0.5,
          ttftP50Ms: 320,
          ttftP95Ms: 900,
          tps: 55.2,
        }}
        previous={{
          requests: 80,
          errors: 2,
          errorRate: 0.025,
          retriedRequests: 4,
          totalAttempts: 85,
          truncated: 1,
          earlyFinish: 0,
          inputTokens: 40_000,
          outputTokens: 8_000,
          cachedTokens: 16_000,
          cacheHitRate: 0.4,
          ttftP50Ms: 300,
          ttftP95Ms: 600,
          tps: 50,
        }}
        onPivotErrors={onPivotErrors}
        onPivotTruncated={onPivotTruncated}
        onPivotEarlyFinish={onPivotEarlyFinish}
      />,
    );

    expect(container.textContent).toContain('请求与错误率');
    expect(container.textContent).toContain('TTFT P95 / 吞吐');
    expect(container.textContent).toContain('Token 与缓存命中');
    expect(container.textContent).toContain('重试与质量异常');
    expect(container.textContent).toContain('+2.5pp');
    expect(container.textContent).toContain('+50%');
    expect(container.textContent).toContain('+10.0pp');
    expect(container.textContent).toContain('1.12×');

    act(() => {
      (container.querySelector('[data-pivot="errors"]') as HTMLElement).click();
      (container.querySelector('[data-pivot="truncated"]') as HTMLElement).click();
      (container.querySelector('[data-pivot="early"]') as HTMLElement).click();
    });
    expect(onPivotErrors).toHaveBeenCalledTimes(1);
    expect(onPivotTruncated).toHaveBeenCalledTimes(1);
    expect(onPivotEarlyFinish).toHaveBeenCalledTimes(1);
  });

  it('shows em-dash fallbacks when latency/TPS/tokens are absent', () => {
    const { container } = render(
      <KpiStrip
        kpi={{
          requests: 0,
          errors: 0,
          errorRate: 0,
          retriedRequests: 0,
          totalAttempts: 0,
          truncated: 0,
          earlyFinish: 0,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          cacheHitRate: 0,
        }}
      />,
    );

    expect(container.textContent).toContain('—');
  });

  it('omits rate delta badges when previous window had zero traffic or zero input tokens', () => {
    const { container } = render(
      <KpiStrip
        kpi={{
          requests: 20,
          errors: 2,
          errorRate: 0.1,
          retriedRequests: 0,
          totalAttempts: 20,
          truncated: 0,
          earlyFinish: 0,
          inputTokens: 1000,
          outputTokens: 200,
          cachedTokens: 500,
          cacheHitRate: 0.5,
        }}
        previous={{
          requests: 0,
          errors: 0,
          errorRate: 0,
          retriedRequests: 0,
          totalAttempts: 0,
          truncated: 0,
          earlyFinish: 0,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          cacheHitRate: 0,
        }}
      />,
    );

    expect(container.textContent).not.toContain('pp');
  });
});
