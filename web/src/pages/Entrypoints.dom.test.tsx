// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConfigResponse, EntrypointHealth } from '../api/types';

vi.mock('../api/client', () => ({
  getEntrypointHealth: vi.fn(async () => []),
  getSubagentHealth: vi.fn(async () => []),
  putEntrypoints: vi.fn(async () => undefined),
  getProviderModels: vi.fn(async () => []),
  getPresets: vi.fn(async () => []),
  createNode: vi.fn(),
  createProvider: vi.fn(),
  createRoute: vi.fn(),
  deleteNode: vi.fn(),
  deleteProvider: vi.fn(),
  deleteRoute: vi.fn(),
  updateNode: vi.fn(),
  updateProvider: vi.fn(),
  updateRoute: vi.fn(),
  getTopologyPositions: vi.fn(async () => ({})),
  putTopologyPositions: vi.fn(async () => undefined),
  getRequest: vi.fn(async () => null),
}));

import { getEntrypointHealth, getSubagentHealth, putEntrypoints } from '../api/client';
import { EntrypointsPage } from './Entrypoints';
import { setActiveLang } from '../i18n';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const getEntrypointHealthMock = vi.mocked(getEntrypointHealth);
const putEntrypointsMock = vi.mocked(putEntrypoints);
const getSubagentHealthMock = vi.mocked(getSubagentHealth);

const config = {
  providers: [],
  nodes: [],
  routes: [
    { id: 'r_0000000001', name: 'primary', nodes: [] },
    { id: 'r_0000000002', name: 'backup', nodes: [] },
  ],
  entrypoints: [
    { id: 'e_0000000001', name: 'all', match: ['*'], routes: [{ route: 'r_0000000001' }] },
    { id: 'e_0000000002', name: 'claude', match: ['claude-*'], routes: [{ route: 'r_0000000002' }] },
  ],
} as unknown as ConfigResponse;

const health: EntrypointHealth = {
  entrypointId: 'e_0000000001',
  entrypointName: 'all',
  active: { routeId: 'r_0000000001', fallback: false },
  bindings: [{ index: 0, routeId: 'r_0000000001', routeName: 'primary', eligible: false }],
};

function render(el: React.ReactNode) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(el);
  });
  return { container, root };
}

async function settle() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

describe('EntrypointsPage binding health', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    setActiveLang('zh-CN');
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
    getEntrypointHealthMock.mockImplementation(async () => [health]);
    putEntrypointsMock.mockImplementation(async () => undefined);
  });

  it('fetches binding health on mount without a prior topology visit', async () => {
    const { container, root } = render(<EntrypointsPage config={config} onReload={async () => undefined} />);
    await settle();

    expect(getEntrypointHealthMock).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain('未通过');
    expect(container.textContent).toContain('● primary');
    root.unmount();
  });

  it('fetches binding health again after a save reload', async () => {
    const { container, root } = render(<EntrypointsPage config={config} onReload={async () => undefined} />);
    await settle();
    expect(getEntrypointHealthMock).toHaveBeenCalledTimes(1);

    act(() => {
      const down = container.querySelector<HTMLButtonElement>('button[aria-label="下移"]');
      if (!down) throw new Error('button 下移 not found');
      down.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    });
    await settle();

    expect(putEntrypointsMock).toHaveBeenCalledTimes(1);
    expect(getEntrypointHealthMock).toHaveBeenCalledTimes(2);
    root.unmount();
  });
});

describe('EntrypointsPage marker health', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
  });

  it('flags a client that sent traffic without its marker', async () => {
    getSubagentHealthMock.mockResolvedValue([
      { source: 'opencode', client: 'opencode', requests: 10, marked: 10, markedPct: 100, status: 'ok' },
      { source: 'claude_code', client: 'claude-code', requests: 5, marked: 0, markedPct: 0, status: 'regressed' },
      { source: 'codex', client: 'codex', requests: 0, marked: 0, markedPct: 0, status: 'absent' },
    ]);
    const { container } = render(<EntrypointsPage config={config} onReload={async () => {}} />);
    await settle();

    expect(container.textContent).toContain('标记健康');
    expect(container.textContent).toContain('claude-code');
    expect(container.querySelector('[aria-label="未见到标记"]')).not.toBeNull();
    expect(container.querySelector('[aria-label="无流量"]')).not.toBeNull();
    // The glyph is the only carrier of these two statuses, so it stays a tab stop
    // and the tooltip is reachable without a pointer.
    expect(container.querySelector('[aria-label="未见到标记"]')?.getAttribute('tabindex')).toBe('0');
    expect(container.querySelector('[aria-label="无流量"]')?.getAttribute('tabindex')).toBe('0');
    expect(container.textContent).not.toContain('未见到标记');
    expect(container.textContent).not.toContain('无流量');
  });
});

describe('EntrypointsPage marker health in English', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
  });

  it('renders every marker-health string in English', async () => {
    setActiveLang('en-US');
    try {
      getSubagentHealthMock.mockResolvedValue([
        { source: 'opencode', client: 'opencode', requests: 2, marked: 0, markedPct: 0, status: 'regressed' },
        { source: 'codex', client: 'codex', requests: 0, marked: 0, markedPct: 0, status: 'absent' },
      ]);
      const { container } = render(<EntrypointsPage config={config} onReload={async () => {}} />);
      await settle();

      const text = container.textContent ?? '';
      expect(text).toContain('Marker health');
      expect(container.querySelector('[aria-label="No marker seen"]')).not.toBeNull();
      expect(container.querySelector('[aria-label="No traffic"]')).not.toBeNull();
      expect(text).not.toContain('No marker seen');
      expect(text).not.toContain('No traffic');
      expect(text).toContain('A marker is expected only for agent clients');
      expect(text).not.toMatch(/[\u4e00-\u9fff]/);
    } finally {
      setActiveLang('zh-CN');
    }
  });
});

describe('EntrypointsPage enabled switch', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    setActiveLang('zh-CN');
    window.matchMedia = vi.fn().mockReturnValue({
      matches: false,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    }) as unknown as typeof window.matchMedia;
    getEntrypointHealthMock.mockImplementation(async () => []);
    getSubagentHealthMock.mockImplementation(async () => []);
    putEntrypointsMock.mockImplementation(async () => undefined);
  });

  it('toggles an entrypoint and persists the updated list', async () => {
    const onReload = vi.fn(async () => undefined);
    const cfg = {
      ...config,
      entrypoints: [
        { id: 'e_0000000001', name: 'all', match: ['*'], routes: [{ route: 'r_0000000001' }] },
        { id: 'e_0000000002', name: 'claude', match: ['claude-*'], routes: [{ route: 'r_0000000002' }], enabled: false },
      ],
    } as unknown as ConfigResponse;
    const { container, root } = render(<EntrypointsPage config={cfg} onReload={onReload} />);
    await settle();

    const first = container.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="切换 all"]');
    const second = container.querySelector<HTMLButtonElement>('button[role="switch"][aria-label="切换 claude"]');
    if (!first || !second) throw new Error('entrypoint switches not found');
    expect(first.getAttribute('aria-checked')).toBe('true');
    expect(second.getAttribute('aria-checked')).toBe('false');

    act(() => {
      first.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    });
    await settle();

    expect(putEntrypointsMock).toHaveBeenCalledTimes(1);
    expect(putEntrypointsMock).toHaveBeenCalledWith([
      { id: 'e_0000000001', name: 'all', match: ['*'], routes: [{ route: 'r_0000000001' }], enabled: false },
      { id: 'e_0000000002', name: 'claude', match: ['claude-*'], routes: [{ route: 'r_0000000002' }], enabled: false },
    ]);
    expect(onReload).toHaveBeenCalledTimes(1);
    root.unmount();
  });

  it('locks every switch while a save is in flight', async () => {
    const onReload = vi.fn(async () => undefined);
    let release: (() => void) | undefined;
    putEntrypointsMock.mockImplementation(
      () =>
        new Promise<void>((resolve) => {
          release = () => resolve();
        }),
    );
    const { container, root } = render(<EntrypointsPage config={config} onReload={onReload} />);
    await settle();

    const switches = () => Array.from(container.querySelectorAll<HTMLButtonElement>('button[role="switch"]'));
    expect(switches()).toHaveLength(2);

    act(() => {
      switches()[0].dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    });
    await settle();

    // The replacement list is built from the rendered config, so a second save
    // started before the first reload lands would re-enable what the first one
    // disabled. Every switch waits for the in-flight save.
    expect(putEntrypointsMock).toHaveBeenCalledTimes(1);
    expect(switches().map((s) => s.disabled)).toEqual([true, true]);

    release!();
    await settle();
    await settle();
    expect(switches().map((s) => s.disabled)).toEqual([false, false]);
    root.unmount();
  });
});
