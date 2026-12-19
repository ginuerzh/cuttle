// @vitest-environment jsdom
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConversationTurn } from '../api/types';
import { setActiveLang } from '../i18n';
import { ConversationCurve } from './ConversationCurve';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let mounted: { container: HTMLElement; root: ReturnType<typeof createRoot> }[] = [];

function render(el: ReactNode) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(el);
  });
  const handle = { container, root };
  mounted.push(handle);
  return handle;
}

beforeEach(() => setActiveLang('zh-CN'));

afterEach(() => {
  for (const h of mounted) {
    act(() => h.root.unmount());
    h.container.remove();
  }
  mounted = [];
});

const sampleTurns: ConversationTurn[] = [
  {
    turn: 1,
    requestId: 'r1',
    ts: '2026-12-11T10:00:00Z',
    status: 200,
    durationMs: 1100,
    inputTokens: 40000,
    cachedTokens: 10000,
    outputTokens: 600,
    inWindow: false,
  },
  {
    turn: 2,
    requestId: 'r2',
    ts: '2026-12-11T10:15:00Z',
    status: 200,
    durationMs: 900,
    inputTokens: 12000,
    cachedTokens: 4000,
    outputTokens: 500,
    compactionDrop: true,
    inWindow: true,
  },
];

describe('ConversationCurve', () => {
  it('renders T1..Tn bars, compaction label only on compactionDrop bars, and fires onSelectTurn on click', () => {
    const onSelect = vi.fn();
    const { container } = render(<ConversationCurve turns={sampleTurns} onSelectTurn={onSelect} />);

    expect(container.textContent).toContain('T1');
    expect(container.textContent).toContain('T2');
    const compactionLabels = Array.from(container.querySelectorAll('text')).filter(
      (el) => el.textContent === '压缩',
    );
    expect(compactionLabels).toHaveLength(1);

    const bar1 = container.querySelector('[data-testid="turn-bar-1"]');
    const bar2 = container.querySelector('[data-testid="turn-bar-2"]');
    expect(bar1?.getAttribute('data-in-window')).toBe('false');
    expect(bar2?.getAttribute('data-in-window')).toBe('true');

    act(() => {
      bar2?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(onSelect).toHaveBeenCalledWith('r2');
  });

  it('does not crash and clears hover when turns shrink while a later bar is hovered', () => {
    const { container, root } = render(<ConversationCurve turns={sampleTurns} onSelectTurn={() => {}} />);
    const bar2 = container.querySelector('[data-testid="turn-bar-2"]');
    expect(bar2).toBeTruthy();
    act(() => {
      bar2?.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    });
    expect(container.textContent).toContain('T2');

    act(() => {
      root.render(<ConversationCurve turns={[sampleTurns[0]]} onSelectTurn={() => {}} />);
    });
    expect(container.textContent).toContain('T1');
    expect(container.textContent).not.toContain('上下文压缩');
  });

  it('displays 1000-turn truncation notice when truncatedTurns is true', () => {
    const { container } = render(
      <ConversationCurve turns={sampleTurns} truncatedTurns onSelectTurn={() => {}} />,
    );
    expect(container.textContent).toContain('该对话超过 1000 轮，仅展示前 1000 轮');
  });

  it('renders SVG at 1:1 width, fits the viewport, and expands at minimum slot width for horizontal scroll', () => {
    const { container } = render(<ConversationCurve turns={sampleTurns} onSelectTurn={() => {}} />);
    const svg = container.querySelector('svg');
    expect(svg?.getAttribute('preserveAspectRatio')).toBeNull();
    expect(svg?.getAttribute('width')).toBe('340');

    // 100 bars exceed the fallback width at the 4px minimum slot, so the SVG
    // grows past the container and the wrapper scrolls horizontally.
    const manyTurns: ConversationTurn[] = Array.from({ length: 100 }, (_, i) => ({
      ...sampleTurns[0],
      turn: i + 1,
      requestId: `r-${i + 1}`,
    }));
    const { container: wide } = render(<ConversationCurve turns={manyTurns} onSelectTurn={() => {}} />);
    const wideSvg = wide.querySelector('svg');
    expect(Number(wideSvg?.getAttribute('width'))).toBe(100 * 4);
  });
});
