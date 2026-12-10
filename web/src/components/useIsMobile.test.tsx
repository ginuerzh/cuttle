// @vitest-environment jsdom
import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useIsMobile } from './useIsMobile';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** antd subscribes to every breakpoint query; `md` is `(min-width: 768px)`. */
function mockViewportWidth(width: number) {
  window.matchMedia = vi.fn((query: string) => {
    const min = /min-width:\s*(\d+)px/.exec(query);
    const max = /max-width:\s*(\d+)px/.exec(query);
    const matches =
      (min === null || width >= Number(min[1])) && (max === null || width <= Number(max[1]));
    return {
      media: query,
      matches,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    };
  }) as unknown as typeof window.matchMedia;
}

/** Renders one boolean per hook call so the first render can be inspected. */
function render(width: number) {
  mockViewportWidth(width);
  const seen: boolean[] = [];
  function Probe() {
    seen.push(useIsMobile());
    return null;
  }
  const root = createRoot(document.createElement('div'));
  act(() => {
    root.render(<Probe />);
  });
  act(() => {
    root.unmount();
  });
  return seen;
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe('useIsMobile', () => {
  it('keeps the first render on the desktop layout before antd measures the viewport', () => {
    const seen = render(390);
    expect(seen[0]).toBe(false);
    expect(seen[seen.length - 1]).toBe(true);
  });

  it('is mobile when the md breakpoint does not match', () => {
    expect(render(390).at(-1)).toBe(true);
  });

  it('is desktop when the md breakpoint matches', () => {
    expect(render(1440).at(-1)).toBe(false);
  });
});
