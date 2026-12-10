import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import { setActiveLang } from '../i18n';
import { HintBadge, TruncatedHint } from './HintBadge';

// The module-level default language follows the browser, which is English under
// vitest. Pin it, or the first test sees `aria-label="Truncated"`.
setActiveLang('zh-CN');

afterEach(() => setActiveLang('zh-CN'));

describe('HintBadge', () => {
  it('leaves the localized label in the markup exactly once, never as text', () => {
    const html = renderToStaticMarkup(<TruncatedHint />);
    expect(html).toContain('aria-label="已截断"');
    expect(html.split('已截断').length - 1).toBe(1);
  });

  it('translates the accessible label with the active language', () => {
    setActiveLang('en-US');
    const html = renderToStaticMarkup(<TruncatedHint />);
    expect(html).toContain('aria-label="Truncated"');
    expect(html).not.toContain('已截断');
  });

  it('paints the glyph with the warning token', () => {
    expect(renderToStaticMarkup(<TruncatedHint />)).toContain('color:var(--gw-warning)');
  });

  it('takes any label and glyph', () => {
    const html = renderToStaticMarkup(<HintBadge label="旧数据" icon={<span>x</span>} />);
    expect(html).toContain('aria-label="旧数据"');
    expect(html).toContain('>x<');
  });

  it('keeps the badge keyboard-focusable and hides the inner icon from assistive tech', () => {
    const html = renderToStaticMarkup(<TruncatedHint />);
    expect(html).toContain('tabindex="0"');
    expect(html).toContain('<span aria-hidden="true"');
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
