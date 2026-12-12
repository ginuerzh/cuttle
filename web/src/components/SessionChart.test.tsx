// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { SessionChart } from './SessionChart';
import { setActiveLang } from '../i18n';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const from = Date.UTC(2026, 10, 11, 10, 0, 0);
const to = from + 3 * 60_000;
const bucket = 60_000;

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

describe('SessionChart', () => {
  it('draws one bar per bucket, including the empty ones', () => {
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 2, errors: 1 }]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={() => undefined}
      />,
    );

    expect(container.querySelectorAll('rect[data-bar]')).toHaveLength(3);
  });

  it('stacks the errors above the sessions in red', () => {
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 5, errors: 2 }]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={() => undefined}
      />,
    );

    const errors = container.querySelectorAll('rect[data-series="errors"]');
    expect(errors).toHaveLength(1);
    expect(errors[0].getAttribute('fill')).toBe('#dc2626');
    expect(container.querySelectorAll('rect[data-series="requests"]')).toHaveLength(3);
  });

  it('describes a bar with its clock time and counts', () => {
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 5, errors: 2 }]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={() => undefined}
      />,
    );

    const titles = Array.from(container.querySelectorAll('title')).map((el) => el.textContent ?? '');
    expect(titles.some((text) => text.includes('5 会话 / 2 错误'))).toBe(true);
  });

  it('selects a bucket on click and clears it on the second click', () => {
    const onSelect = vi.fn();
    const { container, root } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 1, errors: 0 }]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={onSelect}
      />,
    );
    const bar = container.querySelector('rect[data-bar="1"]') as unknown as SVGRectElement;

    act(() => {
      bar.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(onSelect).toHaveBeenLastCalledWith(from + bucket);

    // The page stores the zoom and hands it back as `selected`; a second click
    // on the selected bucket asks it to clear.
    act(() => {
      root.render(
        <SessionChart
          points={[{ bucket: new Date(from).toISOString(), requests: 1, errors: 0 }]}
          from={from}
          to={to}
          bucket={bucket}
          onSelect={onSelect}
          selected={from + bucket}
        />,
      );
    });
    const selectedBar = container.querySelector('rect[data-bar="1"]') as unknown as SVGRectElement;
    act(() => {
      selectedBar.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(onSelect).toHaveBeenLastCalledWith(undefined);
  });

  it('labels the x axis with the time of each labelled bar', () => {
    // Local time so the labels do not depend on the runner's time zone.
    const start = new Date(2026, 10, 11, 10, 0, 0).getTime();
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(start).toISOString(), requests: 1, errors: 0 }]}
        from={start}
        to={start + 3 * 60_000}
        bucket={60_000}
        onSelect={() => undefined}
      />,
    );

    const ticks = Array.from(container.querySelectorAll('[data-tick]')).map((el) => el.textContent);
    expect(ticks).toEqual(['10:00', '10:01', '10:02']);
  });

  it('spreads six x axis labels over a 30 bar window', () => {
    const start = new Date(2026, 10, 11, 10, 0, 0).getTime();
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(start).toISOString(), requests: 1, errors: 0 }]}
        from={start}
        to={start + 60 * 60_000}
        bucket={2 * 60_000}
        onSelect={() => undefined}
      />,
    );

    expect(container.querySelectorAll('rect[data-bar]')).toHaveLength(30);
    const ticks = Array.from(container.querySelectorAll('[data-tick]')).map((el) => el.textContent);
    expect(ticks).toEqual(['10:00', '10:12', '10:24', '10:34', '10:46', '10:58']);
  });

  it('says so when the window has no sessions', () => {
    const { container } = render(
      <SessionChart points={[]} from={from} to={to} bucket={bucket} onSelect={() => undefined} />,
    );

    expect(container.textContent).toContain('窗口内没有会话');
  });

  it('reports a failed series without hiding the rest of the page', () => {
    const { container } = render(
      <SessionChart points={[]} from={from} to={to} bucket={bucket} onSelect={() => undefined} failed />,
    );

    expect(container.textContent).toContain('趋势加载失败');
  });

  it('renders single-point latency circles and empty-latency fallback', () => {
    const { container } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 2, errors: 0, ttftP50Ms: 250, ttftP95Ms: 600 }]}
        from={from}
        to={to}
        bucket={bucket}
        metric="latency"
        onSelect={() => undefined}
      />,
    );
    expect(container.querySelectorAll('circle[data-series="ttftP95-point"]')).toHaveLength(1);
    expect(container.querySelectorAll('circle[data-series="ttftP50-point"]')).toHaveLength(1);

    const { container: noLat } = render(
      <SessionChart
        points={[{ bucket: new Date(from).toISOString(), requests: 2, errors: 0 }]}
        from={from}
        to={to}
        bucket={bucket}
        metric="latency"
        onSelect={() => undefined}
      />,
    );
    expect(noLat.textContent).toContain('窗口内没有流式延迟样本');
  });

  it('emits brush range on pointer drag > 4px', () => {
    const onBrushRange = vi.fn();
    const { container } = render(
      <SessionChart
        points={[
          { bucket: new Date(from).toISOString(), requests: 2, errors: 0 },
          { bucket: new Date(from + bucket).toISOString(), requests: 3, errors: 0 },
          { bucket: new Date(from + 2 * bucket).toISOString(), requests: 1, errors: 0 },
        ]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={() => undefined}
        onBrushRange={onBrushRange}
      />,
    );

    const svg = container.querySelector('svg') as SVGSVGElement;
    vi.spyOn(svg, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 300,
      height: 92,
      right: 300,
      bottom: 92,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    act(() => {
      svg.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 20, button: 0 }));
      svg.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX: 220 }));
    });
    expect(container.querySelector('rect[data-role="brush-selection"]')).not.toBeNull();

    act(() => {
      svg.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 220 }));
    });
    expect(onBrushRange).toHaveBeenCalledTimes(1);
    const range = onBrushRange.mock.calls[0][0];
    expect(range.from.getTime()).toBe(from);
    expect(range.to.getTime()).toBe(from + 3 * bucket);
  });

  it('does not swallow the next bar click when a brush drag ends without a click event', () => {
    const onSelect = vi.fn();
    const onBrushRange = vi.fn();
    const { container } = render(
      <SessionChart
        points={[
          { bucket: new Date(from).toISOString(), requests: 2, errors: 0 },
          { bucket: new Date(from + bucket).toISOString(), requests: 3, errors: 0 },
          { bucket: new Date(from + 2 * bucket).toISOString(), requests: 1, errors: 0 },
        ]}
        from={from}
        to={to}
        bucket={bucket}
        onSelect={onSelect}
        onBrushRange={onBrushRange}
      />,
    );

    const svg = container.querySelector('svg') as SVGSVGElement;
    vi.spyOn(svg, 'getBoundingClientRect').mockReturnValue({
      left: 0,
      top: 0,
      width: 300,
      height: 92,
      right: 300,
      bottom: 92,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });

    act(() => {
      svg.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 10, button: 0 }));
      svg.dispatchEvent(new MouseEvent('pointermove', { bubbles: true, clientX: 220 }));
      svg.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 220 }));
    });
    expect(onBrushRange).toHaveBeenCalledTimes(1);

    // Subsequent intentional click on bar 1 (after pointerdown/pointerup) must still fire onSelect
    const bar = container.querySelector('rect[data-bar="1"]') as unknown as SVGRectElement;
    act(() => {
      svg.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, clientX: 150, button: 0 }));
      svg.dispatchEvent(new MouseEvent('pointerup', { bubbles: true, clientX: 150 }));
      bar.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(onSelect).toHaveBeenCalledWith(from + bucket);
  });
});
