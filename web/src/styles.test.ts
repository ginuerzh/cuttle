// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
// @ts-expect-error The web tsconfig omits Node types; vitest runs in Node.
import { readFileSync } from 'node:fs';

const styles = readFileSync('src/styles.css', 'utf8');

function addStyle(css: string): void {
  const style = document.createElement('style');
  style.textContent = css;
  document.head.appendChild(style);
}

function mediaBlock(css: string, query: string): string {
  const start = css.indexOf(`@media (${query})`);
  if (start < 0) {
    return '';
  }
  const open = css.indexOf('{', start);
  let depth = 0;
  for (let index = open; index < css.length; index += 1) {
    if (css[index] === '{') {
      depth += 1;
    } else if (css[index] === '}') {
      depth -= 1;
      if (depth === 0) {
        return css.slice(open + 1, index);
      }
    }
  }
  return '';
}

afterEach(() => {
  document.head.innerHTML = '';
  document.body.innerHTML = '';
  document.documentElement.removeAttribute('data-theme');
});

describe('Material 3 stylesheet overrides', () => {
  it('keeps multiline text areas softly rounded while single-line inputs stay pills', () => {
    addStyle(styles);
    // Ant Design injects its CSS-in-JS after the bundled stylesheet.
    addStyle('.ant-input { border-radius: 9999px; }');
    document.body.innerHTML = '<textarea class="ant-input"></textarea><input class="ant-input" />';

    const textarea = document.querySelector('textarea');
    const input = document.querySelector('input');
    expect(textarea).not.toBeNull();
    expect(input).not.toBeNull();
    expect(getComputedStyle(textarea!).borderRadius).toBe('14px');
    expect(getComputedStyle(input!).borderRadius).toBe('9999px');
  });

  it('applies the M3 minimap radius in dark mode', () => {
    document.documentElement.dataset.theme = 'dark';
    addStyle(styles);
    document.body.innerHTML = '<div class="react-flow__minimap"></div>';

    const minimap = document.querySelector('.react-flow__minimap');
    expect(minimap).not.toBeNull();
    expect(getComputedStyle(minimap!).borderRadius).toBe('16px');
  });

  it('disables button press motion when reduced motion is preferred', () => {
    const block = mediaBlock(styles, 'prefers-reduced-motion: reduce');
    expect(block).toMatch(/\.ant-btn\s*\{[^}]*transition:\s*none/);
    expect(block).toMatch(/\.ant-btn:not\(:disabled\):active\s*\{[^}]*transform:\s*none/);
  });
});
