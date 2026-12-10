// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConfigResponse } from '../api/types';
import { setActiveLang } from '../i18n';

const getRouteHealthMock = vi.fn();

vi.mock('../api/client', () => ({
  getRouteHealth: (...args: unknown[]) => getRouteHealthMock(...args),
  deleteRoute: vi.fn(),
}));

import { RoutesPage } from './Routes';

describe('RoutesPage', () => {
  beforeEach(() => {
    setActiveLang('zh-CN');
    vi.clearAllMocks();
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
  });

  it('keeps the numbered dead-count badge as text and renders actions as glyphs', async () => {
    getRouteHealthMock.mockResolvedValue([
      { id: 'r_0000000001', name: 'main', nodes: [{ id: 'n_1', dead: true }] },
    ]);
    const config = {
      providers: [],
      nodes: [{ id: 'n_1', name: 'node-1', provider: 'p_1', model: 'm1' }],
      routes: [{ id: 'r_0000000001', name: 'main', nodes: ['n_1'] }],
      entrypoints: [],
    } as unknown as ConfigResponse;

    const container = document.createElement('div');
    document.body.appendChild(container);
    const root = createRoot(container);

    await act(async () => {
      root.render(<RoutesPage config={config} onReload={async () => undefined} />);
    });
    await act(async () => {
      await Promise.resolve();
    });

    expect(container.textContent).toContain('1 dead');
    expect(container.querySelector('[aria-label="1 dead"]')).toBeNull();
    expect(container.querySelector('button[aria-label="编辑"]')).not.toBeNull();
    expect(container.querySelector('button[aria-label="删除"]')).not.toBeNull();
    expect(container.textContent).not.toContain('编辑');
    expect(container.textContent).not.toContain('删除');

    await act(async () => {
      root.unmount();
    });
    document.body.innerHTML = '';
  });
});
