import { renderToStaticMarkup } from 'react-dom/server';
import { beforeEach, describe, expect, it } from 'vitest';
import { setActiveLang } from '../i18n';
import { GatewayKeyCard, GatewaySecretContent, gatewayKeyState } from './GatewayKeys';

beforeEach(() => setActiveLang('zh-CN'));

describe('gatewayKeyState', () => {
  it('classifies the empty and all-disabled states', () => {
    expect(gatewayKeyState([])).toBe('none');
    expect(gatewayKeyState([{ enabled: false }])).toBe('all-disabled');
    expect(gatewayKeyState([{ enabled: true }])).toBe('ok');
    expect(gatewayKeyState([{ enabled: false }, { enabled: true }])).toBe('ok');
  });
});

describe('GatewayKeyCard', () => {
  it('renders a key card with mask and usage', () => {
    const html = renderToStaticMarkup(
      <GatewayKeyCard
        item={{ id: 'gk_0000000001', name: 'claude-code', keyPreview: 'sk-...abcd', enabled: true }}
        usage={{
          id: 'gk_0000000001',
          name: 'claude-code',
          configured: true,
          enabled: true,
          keyPreview: 'sk-...abcd',
          requests: 12,
          errors: 1,
          inputTokens: 1000,
          outputTokens: 2000,
          cachedTokens: 500,
        }}
      />,
    );

    expect(html).toContain('claude-code');
    expect(html).toContain('sk-...abcd');
    expect(html).toContain('会话 12');
    expect(html).toContain('错误 1');
    expect(html).toContain('输入 1K');
    expect(html).toContain('输出 2K');
    expect(html).toContain('缓存 500');
    expect(html).toContain('aria-label="启用 claude-code"');
  });

  it('renders the disabled and deleted states as glyphs, not text', () => {
    const disabledHtml = renderToStaticMarkup(
      <GatewayKeyCard item={{ id: 'gk_0000000002', name: 'disabled-key', keyPreview: 'sk-...0000', enabled: false }} />,
    );
    expect(disabledHtml).toContain('aria-label="已禁用"');
    expect(disabledHtml).not.toContain('>已禁用<');
    expect(disabledHtml).toContain('color:var(--gw-text-muted)');

    const deletedHtml = renderToStaticMarkup(
      <GatewayKeyCard
        item={{ id: 'gk_0000000003', name: 'old-key', keyPreview: 'sk-...1111', enabled: false }}
        usage={{
          id: 'gk_0000000003',
          name: 'old-key',
          configured: false,
          enabled: false,
          keyPreview: 'sk-...1111',
          requests: 1,
          errors: 0,
          inputTokens: 10,
          outputTokens: 20,
          cachedTokens: 0,
        }}
      />,
    );
    expect(deletedHtml).toContain('aria-label="已删除"');
    expect(deletedHtml).not.toContain('>已删除<');
    // Deleted and disabled are different states on the same card title; the tone
    // has to tell them apart once the words are gone.
    expect(deletedHtml).toContain('color:var(--gw-danger)');
  });
});

describe('GatewaySecretContent', () => {
  it('shows the one-time secret and warning', () => {
    const html = renderToStaticMarkup(
      <GatewaySecretContent secret={{ id: 'gk_0000000002', name: 'k', key: 'sk-gw-raw' }} />,
    );

    expect(html).toContain('sk-gw-raw');
    expect(html).toContain('该密钥只显示一次，请立即复制保存。');
  });
});
