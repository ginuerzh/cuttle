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

  it('does not transition segmented item backgrounds during the thumb handoff', () => {
    addStyle(styles);
    document.body.innerHTML = `
      <div class="gw-segmented gw-segmented-prominent ant-segmented">
        <div class="ant-segmented-group">
          <div class="ant-segmented-thumb"></div>
          <label class="ant-segmented-item ant-segmented-item-selected">
            <div class="ant-segmented-item-label">对话</div>
          </label>
        </div>
      </div>
    `;

    const item = document.querySelector('.ant-segmented-item');
    const selected = document.querySelector('.ant-segmented-item-selected');
    const thumb = document.querySelector('.ant-segmented-thumb');
    expect(item).not.toBeNull();
    expect(selected).not.toBeNull();
    expect(thumb).not.toBeNull();
    expect(getComputedStyle(item!).transitionProperty).not.toContain('background');
    expect(getComputedStyle(selected!).backgroundColor).toBe(getComputedStyle(thumb!).backgroundColor);
  });

  it('sizes the prominent view switches for easy tapping and highlights the active option', () => {
    addStyle(styles);
    addStyle(
      '.ant-segmented { padding: 4px; } ' +
        '.ant-segmented .ant-segmented-item { font-size: 14px; } ' +
        '.ant-segmented .ant-segmented-item-label { min-height: 28px; line-height: 28px; padding: 0 11px; font-size: 14px; }',
    );
    document.body.innerHTML = `
      <div class="gw-segmented gw-segmented-prominent ant-segmented">
        <div class="ant-segmented-group">
          <label class="ant-segmented-item"><div class="ant-segmented-item-label">请求</div></label>
          <label class="ant-segmented-item ant-segmented-item-selected"><div class="ant-segmented-item-label">对话</div></label>
        </div>
      </div>
    `;

    const container = document.querySelector('.gw-segmented-prominent');
    const selected = document.querySelector('.ant-segmented-item-selected');
    const label = selected?.querySelector('.ant-segmented-item-label');
    expect(container).not.toBeNull();
    expect(selected).not.toBeNull();
    expect(label).not.toBeNull();
    expect(getComputedStyle(container!).padding).toBe('5px');
    expect(getComputedStyle(label!).minHeight).toBe('44px');
    expect(getComputedStyle(label!).lineHeight).toBe('44px');
    expect(getComputedStyle(label!).fontSize).toBe('16px');
    expect(getComputedStyle(label!).fontWeight).toBe('700');
    expect(getComputedStyle(selected!).backgroundColor).toBe('rgb(11, 87, 208)');
    expect(getComputedStyle(selected!).color).toBe('rgb(255, 255, 255)');

    document.documentElement.dataset.theme = 'dark';
    expect(getComputedStyle(selected!).backgroundColor).toBe('rgb(168, 199, 250)');
    expect(getComputedStyle(selected!).color).toBe('rgb(6, 46, 111)');
  });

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
