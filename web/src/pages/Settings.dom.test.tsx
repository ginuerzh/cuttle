// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConfigResponse } from '../api/types';

vi.mock('../api/client', () => ({
  changePassword: vi.fn(async () => undefined),
  putStatsCapture: vi.fn(async () => undefined),
}));

import { putStatsCapture } from '../api/client';
import { setActiveLang } from '../i18n';
import { SettingsPage } from './Settings';

setActiveLang('zh-CN');

const capture = vi.mocked(putStatsCapture);

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const config = {
  gateway: { listen: ':8787' },
  admin: { listen: ':8788', sessionTTL: '12h' },
  stats: { capture: { mode: 'errors', sampleRate: 0.5, maxBytes: 65536, retain: '24h' } },
  entrypoints: [],
  providers: [],
  nodes: [],
  routes: [],
} as unknown as ConfigResponse;

function render(el: React.ReactNode) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(el);
  });
  return { container, root };
}

function mouseDown(el: Element) {
  act(() => {
    el.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
  });
}

function click(el: Element) {
  act(() => {
    el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
  });
}

function typeInto(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')?.set;
  act(() => {
    input.focus();
    setter?.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

function pressEnter(input: HTMLInputElement) {
  act(() => {
    input.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true, cancelable: true }),
    );
  });
}

function pressEscape(input: HTMLInputElement) {
  act(() => {
    input.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', keyCode: 27, bubbles: true, cancelable: true }),
    );
  });
}

describe('SettingsPage capture form', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
  });

  it('keeps the stored sample rate when saving outside sample mode', async () => {
    const { container } = render(<SettingsPage config={config} onLogout={() => undefined} />);

    const form = container.querySelector('form');
    expect(form).not.toBeNull();
    const submit = form!.querySelector('button[type="submit"]') as HTMLButtonElement;
    expect(submit).not.toBeNull();

    await act(async () => {
      submit.click();
    });

    expect(capture).toHaveBeenCalledTimes(1);
    expect(capture).toHaveBeenCalledWith({
      mode: 'errors',
      sampleRate: 0.5,
      maxBytes: 65536,
      retain: '24h',
      headerNames: [],
    });
  });

  it('offers the four capture modes, each with a one-line description', async () => {
    const { container } = render(<SettingsPage config={config} onLogout={() => undefined} />);

    const headings = Array.from(container.querySelectorAll('.ant-divider-inner-text')).map((el) => el.textContent?.trim());
    expect(headings).toContain('捕获');
    expect(headings).not.toContain('错误捕获');

    const select = Array.from(container.querySelectorAll<HTMLElement>('.ant-select')).find((el) =>
      (el.textContent ?? '').includes('仅错误'),
    );
    expect(select).toBeDefined();
    mouseDown(select!.querySelector('.ant-select-selector') ?? select!);

    const items = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-item-option')).map((el) =>
      (el.textContent ?? '').replace(/\s+/g, ' ').trim(),
    );
    expect(items).toHaveLength(4);
    expect(items.some((text) => text.includes('不捕获') && text.includes('不保存任何请求头或正文'))).toBe(true);
    expect(items.some((text) => text.includes('仅请求头') && text.includes('每个请求都保存请求头，不保存正文'))).toBe(true);
    expect(items.some((text) => text.includes('仅错误') && text.includes('失败请求保存请求头和正文，成功只保存请求头'))).toBe(true);
    expect(items.some((text) => text.includes('抽样') && text.includes('被抽中的请求保存请求头和正文，其余只保存请求头'))).toBe(true);

    // Close the dropdown by picking an option.
    const target = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-item-option')).find((el) =>
      (el.textContent ?? '').includes('仅请求头'),
    );
    expect(target).toBeDefined();
    click(target!);
    await act(async () => {
      await Promise.resolve();
    });
  });

  it('sends header names as a lower-cased array split from the tags input', async () => {
    const { container } = render(<SettingsPage config={config} onLogout={() => undefined} />);

    const hint = container.textContent ?? '';
    expect(hint).toContain('留空保存全部请求头；填写后只保存列出的请求头');

    // antd/rc-select tags mode renders the placeholder as a span, not an input
    // attribute, so locate the search input inside the 请求头名称 form item.
    const formItem = Array.from(container.querySelectorAll('.ant-form-item')).find(
      (el) => el.querySelector('.ant-form-item-label')?.textContent?.trim() === '请求头名称',
    );
    expect(formItem).toBeDefined();
    const searchInput = () =>
      formItem!.querySelector('.ant-select-selection-search-input') as HTMLInputElement | null;
    let input = searchInput();
    expect(input).not.toBeNull();
    typeInto(input!, 'X-Corp-Trace');
    pressEnter(input!);
    // rc-select may remount the search input after a tag commits; re-query it.
    input = searchInput();
    expect(input).not.toBeNull();
    typeInto(input!, 'ACCEPT');
    // The first Enter leaves the dropdown open, and rc-select only commits a
    // tag on Enter while it is closed; Escape closes it without clearing input.
    pressEscape(input!);
    pressEnter(input!);

    const tags = Array.from(formItem!.querySelectorAll('.ant-select-selection-item')).map((el) => el.textContent?.trim());
    expect(tags).toEqual(['X-Corp-Trace', 'ACCEPT']);

    const form = container.querySelector('form');
    const submit = form!.querySelector('button[type="submit"]') as HTMLButtonElement;
    await act(async () => {
      submit.click();
    });

    expect(capture).toHaveBeenCalledTimes(1);
    expect(capture).toHaveBeenCalledWith(
      expect.objectContaining({ mode: 'errors', headerNames: ['x-corp-trace', 'accept'] }),
    );

    const normalizedTags = Array.from(formItem!.querySelectorAll('.ant-select-selection-item')).map((el) =>
      el.textContent?.trim(),
    );
    expect(normalizedTags).toEqual(['x-corp-trace', 'accept']);
  });

  it('hides the header names field when capture mode is off', () => {
    const offConfig = {
      ...config,
      stats: { capture: { mode: 'off', sampleRate: 0.01, maxBytes: 65536, retain: '24h' } },
    } as unknown as ConfigResponse;
    const { container } = render(<SettingsPage config={offConfig} onLogout={() => undefined} />);
    const formItem = Array.from(container.querySelectorAll('.ant-form-item')).find(
      (el) => el.querySelector('.ant-form-item-label')?.textContent?.trim() === '请求头名称',
    );
    expect(formItem).toBeDefined();
    expect(formItem!.className).toContain('ant-form-item-hidden');
  });
});
