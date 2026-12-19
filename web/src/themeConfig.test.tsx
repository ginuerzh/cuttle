import { renderToStaticMarkup } from 'react-dom/server';
import { Checkbox, ConfigProvider, Radio, Switch } from 'antd';
import { StyleProvider, createCache, extractStyle } from '@ant-design/cssinjs';
import { describe, expect, it } from 'vitest';
import { buildM3Theme } from './themeConfig';

function renderThemeCss(dark: boolean): string {
  const cache = createCache();
  renderToStaticMarkup(
    <StyleProvider cache={cache}>
      <ConfigProvider theme={buildM3Theme(dark)}>
        <Checkbox>remember</Checkbox>
        <Switch />
        <Radio>choice</Radio>
      </ConfigProvider>
    </StyleProvider>,
  );
  return extractStyle(cache);
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function colorInRule(css: string, selector: string, declaration: string): string {
  const rule = css.match(new RegExp(`${escapeRegExp(selector)}\\{[^}]*${declaration}`));
  const color = rule?.[1];
  if (!color) {
    throw new Error(`Could not find ${declaration} in ${selector}`);
  }
  return color;
}

function normalizeHex(hex: string): string {
  return hex.length === 4 ? `#${hex[1]}${hex[1]}${hex[2]}${hex[2]}${hex[3]}${hex[3]}` : hex;
}

function luminance(hex: string): number {
  const normalized = normalizeHex(hex);
  const channels = [1, 3, 5].map((start) => parseInt(normalized.slice(start, start + 2), 16) / 255);
  const linear = channels.map((value) =>
    value <= 0.03928 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4,
  );
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
}

function contrast(foreground: string, background: string): number {
  const first = luminance(foreground);
  const second = luminance(background);
  return (Math.max(first, second) + 0.05) / (Math.min(first, second) + 0.05);
}

function expectControlContrast(label: string, foreground: string, background: string): void {
  const ratio = contrast(foreground, background);
  expect(ratio, `${label}: ${foreground} on ${background}`).toBeGreaterThanOrEqual(3);
}

describe('buildM3Theme', () => {
  for (const dark of [false, true]) {
    it(`keeps checked controls readable in ${dark ? 'dark' : 'light'} mode`, () => {
      const css = renderThemeCss(dark);

      const checkboxBg = colorInRule(
        css,
        '.ant-checkbox-checked .ant-checkbox-inner',
        'background-color:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      const checkboxHoverBg = colorInRule(
        css,
        '.ant-checkbox-wrapper:not(.ant-checkbox-wrapper-disabled):hover .ant-checkbox-checked:not(.ant-checkbox-disabled) .ant-checkbox-inner',
        'background-color:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      const checkmark = colorInRule(
        css,
        '.ant-checkbox .ant-checkbox-inner:after',
        'border:2px solid (#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      expectControlContrast('checkbox', checkmark, checkboxBg);
      expectControlContrast('checkbox hover', checkmark, checkboxHoverBg);

      const switchBg = colorInRule(
        css,
        '.ant-switch.ant-switch-checked',
        'background:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      const switchHoverBg = colorInRule(
        css,
        '.ant-switch.ant-switch-checked:hover:not(.ant-switch-disabled)',
        'background:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      const switchHandle = colorInRule(
        css,
        '.ant-switch .ant-switch-handle::before',
        'background-color:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      expectControlContrast('switch', switchHandle, switchBg);
      expectControlContrast('switch hover', switchHandle, switchHoverBg);

      const radioBg = colorInRule(
        css,
        '.ant-radio-wrapper .ant-radio-checked .ant-radio-inner',
        'background-color:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      const radioDot = colorInRule(
        css,
        '.ant-radio-wrapper .ant-radio-inner::after',
        'background-color:(#(?:[0-9a-fA-F]{6}|[0-9a-fA-F]{3}))',
      );
      expectControlContrast('radio', radioDot, radioBg);
    });
  }
});
