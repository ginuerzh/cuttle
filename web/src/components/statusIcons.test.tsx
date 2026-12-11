import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it } from 'vitest';
import { setActiveLang } from '../i18n';
import { STATUS, StatusHint, TruncatedHint } from './statusIcons';

setActiveLang('zh-CN');
afterEach(() => setActiveLang('zh-CN'));

const NAMES = [
  'truncated',
  'disabled',
  'deleted',
  'cached',
  'stale',
  'noTraffic',
  'noMarker',
  'subagent',
  'editing',
  'applying',
] as const;

describe('StatusHint', () => {
  it.each(NAMES)('renders %s as a glyph with its label on aria-label only', (name) => {
    const html = renderToStaticMarkup(<StatusHint name={name} />);
    const label = STATUS[name].key;
    expect(html).toContain(`aria-label="${label}"`);
    // Exactly one occurrence: the label never renders as a text node.
    expect(html.split(label).length - 1).toBe(1);
  });

  it('translates the label with the active language', () => {
    setActiveLang('en-US');
    expect(renderToStaticMarkup(<StatusHint name="disabled" />)).toContain('aria-label="Disabled"');
    const truncated = renderToStaticMarkup(<TruncatedHint />);
    expect(truncated).toContain('aria-label="Truncated"');
    expect(truncated).not.toContain('已截断');
  });

  it('carries the tone each status declares', () => {
    expect(renderToStaticMarkup(<StatusHint name="disabled" />)).toContain('color:var(--gw-text-muted)');
    expect(renderToStaticMarkup(<StatusHint name="stale" />)).toContain('color:var(--gw-warning)');
    expect(renderToStaticMarkup(<StatusHint name="cached" />)).toContain('color:var(--gw-info)');
  });

  it('is reachable by keyboard only when it is the sole carrier of the status', () => {
    expect(renderToStaticMarkup(<StatusHint name="noMarker" />)).not.toContain('tabindex');
    expect(renderToStaticMarkup(<StatusHint name="noMarker" focusable />)).toContain('tabindex="0"');
  });
});
