import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { HintBadge } from './HintBadge';

describe('HintBadge', () => {
  it('leaves the label in the markup exactly once, never as text', () => {
    const html = renderToStaticMarkup(<HintBadge label="已截断" icon={<span>i</span>} />);
    expect(html).toContain('aria-label="已截断"');
    expect(html.split('已截断').length - 1).toBe(1);
  });

  it('takes any label and glyph', () => {
    const html = renderToStaticMarkup(<HintBadge label="旧数据" icon={<span>x</span>} />);
    expect(html).toContain('aria-label="旧数据"');
    expect(html).toContain('>x<');
  });

  it('does not add a tab stop by default', () => {
    const html = renderToStaticMarkup(<HintBadge label="已截断" icon={<span>i</span>} />);
    expect(html).not.toContain('tabindex');
    expect(html).toContain('<span aria-hidden="true"');
  });

  it('becomes focusable only when the caller asks', () => {
    const html = renderToStaticMarkup(<HintBadge label="已截断" icon={<span>i</span>} focusable />);
    expect(html).toContain('tabindex="0"');
  });

  it('paints the default tone with the warning variable', () => {
    expect(renderToStaticMarkup(<HintBadge label="x" icon={<span>i</span>} />)).toContain('color:var(--gw-warning)');
  });

  it('maps each tone to its own variable', () => {
    const at = (tone: 'warning' | 'danger' | 'info' | 'success' | 'muted') =>
      renderToStaticMarkup(<HintBadge label="x" icon={<span>i</span>} tone={tone} />);
    expect(at('danger')).toContain('color:var(--gw-danger)');
    expect(at('info')).toContain('color:var(--gw-info)');
    expect(at('success')).toContain('color:var(--gw-success)');
    expect(at('muted')).toContain('color:var(--gw-text-muted)');
    expect(at('warning')).toContain('color:var(--gw-warning)');
  });
});
