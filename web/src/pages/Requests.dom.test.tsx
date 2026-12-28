// @vitest-environment jsdom
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { BreakdownResponse, ConfigResponse, ConversationDetail, ToolCallsResponse } from '../api/types';

const emptyBreakdown: BreakdownResponse = {
  groupBy: 'node',
  kpi: {
    requests: 0,
    errors: 0,
    errorRate: 0,
    retriedRequests: 0,
    totalAttempts: 0,
    truncated: 0,
    earlyFinish: 0,
    inputTokens: 0,
    outputTokens: 0,
    cachedTokens: 0,
    cacheHitRate: 0,
  },
  items: [],
};

vi.mock('../api/client', () => ({
  getRequests: vi.fn(async () => []),
  getRequest: vi.fn(async (id: string) => ({
    requestId: id,
    sid: id,
    ts: '2026-12-11T10:00:00Z',
    provider: 'p_0000000001',
    providerName: 'DeepSeek 官方',
    node: 'n_0000000001',
    nodeName: 'ds-fast',
    route: 'r_0000000001',
    routeName: 'strong',
    gatewayKey: '',
    gatewayKeyName: '',
    protocol: 'anthropic',
    model: 'm1',
    clientModel: 'claude-sonnet',
    effort: 'none',
    status: 200,
    durationMs: 120,
    inputTokens: 10000,
    outputTokens: 300,
    cachedTokens: 4000,
    stream: true,
    bytesIn: 100,
    bytesOut: 200,
  })),
  getConversations: vi.fn(async () => ({ conversations: [], ungroupedCount: 0 })),
  getConversationDetail: vi.fn(async () => ({
    conversationId: 'conv-1',
    title: 'Fix SQLite lock',
    firstTs: '2026-12-11T10:00:00Z',
    lastTs: '2026-12-11T10:15:00Z',
    turns: 2,
    mainTurns: 2,
    subagentTurns: 0,
    errors: 0,
    retries: 0,
    truncated: 0,
    inputTokens: 52000,
    outputTokens: 900,
    cachedTokens: 14000,
    cacheHitRate: 0.27,
    peakInput: 40000,
    distinctNodes: 1,
    compactions: 1,
    turnsList: [],
  })),
  getToolPayloads: vi.fn(async (_conversation: string, ids: string[]) =>
    ids.map(callId => ({callId, arguments: '{"command":"go test"}', result: 'ok'}))),
  searchToolCalls: vi.fn(async () => ['c6000']),
  getToolCalls: vi.fn(async () => ({
    calls: [
      {
        callId: 'call-1',
        requestId: 'turn-req-2',
        toolName: 'read_file',
        arguments: '{"path":"a.sql"}',
        resultRequestId: 'turn-req-2',
        ts: '2026-12-11T10:15:00Z',
        originTurn: 2,
        originRequestId: 'turn-req-2',
      },
    ],
    truncatedCalls: false,
    completeness: {
      verdict: 'gapped',
      gaps: [{ kind: 'audit_off', turn: 2, requestId: 'turn-req-2' }],
      caveats: [],
    },
    evidence: { turns: 2, captured: 2, bodyCaptured: 2, headerOnly: 0, missing: 0, legacy: 0, sseFirstLast: 0, truncated: 0 },
  })),
  getBreakdown: vi.fn(async () => emptyBreakdown),
  getSeries: vi.fn(async () => ({ bucket: '2m0s', points: [] })),
  getAlerts: vi.fn(async () => []),
  listCaptureRules: vi.fn(async () => []),
  createCaptureRule: vi.fn(async () => ({
    id: 'cap_0000000001',
    reason: 'investigate',
    limit: 10,
    ttl: 300,
    created: '',
    expires: '',
    used: 0,
  })),
  deleteCaptureRule: vi.fn(async () => undefined),
  listGatewayKeys: vi.fn(async () => [
    { id: 'gk_0000000001', name: 'claude-code', keyPreview: 'sk-...abcd', enabled: true },
  ]),
}));

import { getToolPayloads, createCaptureRule, getBreakdown, getConversationDetail, getConversations, getRequest, getRequests, getSeries, getToolCalls } from '../api/client';
import { RequestsPage } from './Requests';
import { setActiveLang } from '../i18n';

setActiveLang('zh-CN');

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const getRequestsMock = vi.mocked(getRequests);
const getBreakdownMock = vi.mocked(getBreakdown);
const getSeriesMock = vi.mocked(getSeries);
const createCaptureMock = vi.mocked(createCaptureRule);
const getConversationsMock = vi.mocked(getConversations);
const getConversationDetailMock = vi.mocked(getConversationDetail);
const getRequestMock = vi.mocked(getRequest);
const getToolCallsMock = vi.mocked(getToolCalls);

const config = {
  gateway: { listen: ':8787' },
  admin: { listen: ':8788', sessionTTL: '12h' },
  providers: [{ id: 'p_0000000001', name: 'DeepSeek 官方', type: 'deepseek', keys: [] }],
  nodes: [{ id: 'n_0000000001', name: 'ds-fast', provider: 'p_0000000001', model: 'm1' }],
  routes: [{ id: 'r_0000000001', name: 'strong', nodes: ['n_0000000001'] }],
  entrypoints: [{ id: 'e_0000000001', name: 'fast', match: ['*'], routes: [{ route: 'r_0000000001' }] }],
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

function buttonByText(container: ParentNode, text: string): HTMLButtonElement {
  const norm = (s: string) => s.replace(/\s+/g, '');
  const buttons = Array.from(container.querySelectorAll('button'));
  const button = buttons.find((b) => norm(b.textContent ?? '') === norm(text));
  if (!button) throw new Error(`button ${text} not found; have ${buttons.map((b) => b.textContent).join('|')}`);
  return button as HTMLButtonElement;
}

function switchByLabel(container: ParentNode, label: string): HTMLElement {
  const el = Array.from(container.querySelectorAll<HTMLElement>('[role="switch"]')).find(
    (node) => node.getAttribute('aria-label') === label,
  );
  if (!el) {
    const have = Array.from(container.querySelectorAll<HTMLElement>('[role="switch"]')).map((node) =>
      node.getAttribute('aria-label'),
    );
    throw new Error(`switch ${label} not found; have ${have.join('|')}`);
  }
  return el;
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

function selectOption(container: ParentNode, current: string, option: string) {
  const select = Array.from(container.querySelectorAll<HTMLElement>('.ant-select')).find((el) =>
    (el.textContent ?? '').includes(current),
  );
  if (!select) {
    const have = Array.from(container.querySelectorAll<HTMLElement>('.ant-select')).map((el) => el.textContent);
    throw new Error(`select ${current} not found; have ${have.join('|')}`);
  }
  mouseDown(select.querySelector('.ant-select-selector') ?? select);
  const items = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-item-option'));
  const target = items.find((el) => (el.textContent ?? '').trim() === option);
  if (!target) throw new Error(`option ${option} not found; have ${items.map((el) => el.textContent).join('|')}`);
  click(target);
}

async function settle() {
  await act(async () => {
    await Promise.resolve();
  });
}

function resetEnv() {
  vi.clearAllMocks();
  document.body.innerHTML = '';
  window.history.replaceState(null, '', '/');
  window.matchMedia = vi.fn().mockReturnValue({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }) as unknown as typeof window.matchMedia;
}

describe('RequestsPage filters', () => {
  beforeEach(resetEnv);

  it('sends the provider id selected by name across requests, series and breakdown', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    const viewSwitch = container.querySelector('[data-role="requests-view-switch"] .gw-segmented-prominent');
    expect(viewSwitch?.textContent).toContain('请求');
    expect(viewSwitch?.textContent).toContain('对话');

    // Only the time range stays in the top filter bar.
    expect(container.querySelector('[aria-label="路由"]')).toBeNull();
    expect(container.querySelector('[aria-label="提供商"]')).toBeNull();
    expect(container.querySelector('[aria-label="节点"]')).toBeNull();
    expect(container.querySelector('input[placeholder="client model"]')).toBeNull();

    click(buttonByText(container, '更多筛选'));
    await settle();
    expect(document.body.querySelector('[aria-label="路由"]')).toBeTruthy();
    expect(document.body.querySelector('[aria-label="提供商"]')).toBeTruthy();
    expect(document.body.querySelector('[aria-label="节点"]')).toBeTruthy();
    expect(document.body.querySelector('input[placeholder="client model"]')).toBeTruthy();
    for (const label of ['仅子代理', '仅截断', '仅错误', '仅捕获正文', '仅早停']) {
      expect(switchByLabel(document.body, label)).toBeTruthy();
    }

    selectOption(document.body, '提供商', 'DeepSeek 官方');
    await settle();

    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'p_0000000001' }));
    expect(getSeriesMock).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'p_0000000001' }));
    expect(getBreakdownMock).toHaveBeenLastCalledWith(expect.objectContaining({ provider: 'p_0000000001', compare: true }));
  });

  it('sends gateway key and switch filters from More Filters popover', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    click(buttonByText(container, '更多筛选'));
    await settle();

    selectOption(document.body, '网关密钥', 'claude-code');
    await settle();
    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ gatewayKey: 'gk_0000000001' }));

    click(switchByLabel(document.body, '仅子代理'));
    await settle();
    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ subagent: '1' }));
    expect(getSeriesMock).toHaveBeenLastCalledWith(expect.objectContaining({ subagent: '1' }));
    expect(getBreakdownMock).toHaveBeenLastCalledWith(expect.objectContaining({ subagent: '1' }));

    click(switchByLabel(document.body, '仅子代理'));
    await settle();
    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ subagent: undefined }));
  });

  it('cross-filters from BreakdownPanel click to Active Chip and clears on close', async () => {
    getBreakdownMock.mockResolvedValue({
      ...emptyBreakdown,
      kpi: { ...emptyBreakdown.kpi, requests: 5 },
      items: [
        {
          key: 'n_0000000001',
          label: 'ds-fast',
          requests: 5,
          errors: 0,
          retriedRequests: 0,
          truncated: 0,
          inputTokens: 100,
          outputTokens: 50,
          cachedTokens: 0,
        },
      ],
    });
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    const barBtn = container.querySelector('[data-breakdown-key="n_0000000001"]') as HTMLButtonElement;
    click(barBtn);
    await settle();

    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ node: 'n_0000000001' }));
    const chip = container.querySelector('[data-chip="node"]');
    expect(chip?.textContent).toContain('ds-fast');

    const closeBtn = chip?.querySelector('.ant-tag-close-icon') as HTMLElement;
    click(closeBtn);
    await settle();

    expect(getRequestsMock).toHaveBeenLastCalledWith(expect.objectContaining({ node: undefined }));
  });
});

describe('RequestsPage trend and zoomStack', () => {
  beforeEach(resetEnv);

  it('supports 2-level zoomStack pop and clears zoom on preset change', async () => {
    const now = Date.now();
    getSeriesMock.mockResolvedValue({
      bucket: '2m0s',
      points: [{ bucket: new Date(now - 60_000).toISOString(), requests: 3, errors: 0 }],
    });
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    // Level 1 zoom
    click(container.querySelector('rect[data-bar]') as unknown as SVGRectElement);
    await settle();
    const zoom1 = getSeriesMock.mock.calls.at(-1)?.[0];
    expect(zoom1!.to.getTime() - zoom1!.from.getTime()).toBeLessThanOrEqual(2 * 60_000);

    // Level 2 zoom
    click(container.querySelector('rect[data-bar="1"]') as unknown as SVGRectElement);
    await settle();
    const backBtn = buttonByText(container, '返回上级视图');
    click(backBtn);
    await settle();
    expect(container.textContent).not.toContain('返回上级视图');

    // Range preset resets zoomStack
    selectOption(container, '1 小时', '24 小时');
    await settle();
    const reset = getSeriesMock.mock.calls.at(-1)?.[0];
    expect(reset!.to.getTime() - reset!.from.getTime()).toBeGreaterThan(60 * 60_000);
  });

  it('zooms deeper instead of resetting when clicking bar 0 while already zoomed', async () => {
    const now = Date.now();
    getSeriesMock.mockResolvedValue({
      bucket: '2m0s',
      points: [{ bucket: new Date(now - 60_000).toISOString(), requests: 3, errors: 0 }],
    });
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    // Level 1 zoom
    click(container.querySelector('rect[data-bar="0"]') as unknown as SVGRectElement);
    await settle();
    expect(container.textContent).not.toContain('返回上级视图');

    // Level 2 zoom by clicking bar 0 again (must push, not reset zoomStack)
    click(container.querySelector('rect[data-bar="0"]') as unknown as SVGRectElement);
    await settle();
    expect(container.textContent).toContain('返回上级视图');
  });

  it('refetches only breakdown when switching breakdown dimension tab', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    const reqCallsBefore = getRequestsMock.mock.calls.length;
    const seriesCallsBefore = getSeriesMock.mock.calls.length;
    const bdCallsBefore = getBreakdownMock.mock.calls.length;

    const panel = container.querySelector('[data-role="breakdown-panel"]') as HTMLElement;
    const providerTab = Array.from(panel.querySelectorAll('.ant-segmented-item-label')).find(
      (el) => el.textContent === '提供商',
    ) as HTMLElement | undefined;
    if (providerTab) {
      click(providerTab);
    } else {
      selectOption(panel, '节点', '提供商');
    }
    await settle();

    expect(getRequestsMock.mock.calls.length).toBe(reqCallsBefore);
    expect(getSeriesMock.mock.calls.length).toBe(seriesCallsBefore);
    expect(getBreakdownMock.mock.calls.length).toBe(bdCallsBefore + 1);
    expect(getBreakdownMock).toHaveBeenLastCalledWith(expect.objectContaining({ groupBy: 'provider' }));
  });

  it('does not refetch requests or breakdown when switching among non-latency metrics', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    const reqCallsBefore = getRequestsMock.mock.calls.length;
    const bdCallsBefore = getBreakdownMock.mock.calls.length;
    const seriesCallsBefore = getSeriesMock.mock.calls.length;

    const tokensLabel = Array.from(container.querySelectorAll('.ant-segmented-item-label')).find(
      (el) => el.textContent === 'Token',
    ) as HTMLElement;
    click(tokensLabel);
    await settle();

    expect(getRequestsMock.mock.calls.length).toBe(reqCallsBefore);
    expect(getBreakdownMock.mock.calls.length).toBe(bdCallsBefore);
    expect(getSeriesMock.mock.calls.length).toBe(seriesCallsBefore);
  });

  it('keeps the session rows when series and breakdown fail', async () => {
    getRequestsMock.mockResolvedValueOnce([
      {
        requestId: 'req-1',
        ts: new Date().toISOString(),
        clientModel: 'claude-sonnet',
        model: 'deepseek-v4.1-flash',
        status: 200,
        durationMs: 10,
        ttftMs: 5,
        inputTokens: 100,
        outputTokens: 20,
        cachedTokens: 50,
      } as never,
    ]);
    getSeriesMock.mockRejectedValueOnce(new Error('boom'));
    getBreakdownMock.mockRejectedValueOnce(new Error('bd-boom'));

    const { container } = render(<RequestsPage config={config} />);
    await settle();

    expect(container.textContent).toContain('趋势加载失败');
    expect(container.textContent).toContain('claude-sonnet');
    expect(container.textContent).toContain('Cache 50%');
  });
});

describe('RequestsPage capture rule', () => {
  beforeEach(resetEnv);

  it('creates the rule with the route id selected by name', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    click(container.querySelector('button[aria-label="捕获"]') as HTMLButtonElement);
    await settle();

    selectOption(document.body, '路由（留空表示全部）', 'strong');

    await act(async () => {
      buttonByText(document.body, '开始捕获').click();
    });
    await settle();

    expect(createCaptureMock).toHaveBeenCalledWith(expect.objectContaining({ route: 'r_0000000001' }));
  });

  it('renders toolbar 刷新 and 捕获 as icon-only actions while keeping modal 开始捕获 as text', async () => {
    const { container } = render(<RequestsPage config={config} />);
    await settle();

    const refresh = container.querySelector<HTMLButtonElement>('button[aria-label="刷新"]');
    expect(refresh).not.toBeNull();
    expect(refresh?.textContent?.trim()).toBe('');

    const captureBtn = container.querySelector<HTMLButtonElement>('button[aria-label="捕获"]');
    expect(captureBtn).not.toBeNull();
    expect(captureBtn?.textContent?.trim()).toBe('');
    click(captureBtn!);
    await settle();

    const startBtn = buttonByText(document.body, '开始捕获');
    expect(startBtn.textContent?.replace(/\s+/g, '')).toBe('开始捕获');
  });
});

describe('RequestsPage conversations view and focus mode', () => {
  beforeEach(resetEnv);

  it('switches to 对话 view, enters single-conversation focus mode, opens turn detail, and exits cleanly', async () => {
    const convId = 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567777';
    getConversationsMock.mockResolvedValue({
      conversations: [
        {
          conversationId: convId,
          title: 'Debug context growth curve',
          firstTs: '2026-12-11T10:00:00Z',
          lastTs: '2026-12-11T10:15:00Z',
          turns: 2,
          mainTurns: 2,
          subagentTurns: 0,
          errors: 0,
          retries: 0,
          truncated: 0,
          inputTokens: 52000,
          outputTokens: 900,
          cachedTokens: 14000,
          cacheHitRate: 0.27,
          peakInput: 40000,
          distinctNodes: 1,
          compactions: 1,
        },
      ],
      ungroupedCount: 3,
    });
    getConversationDetailMock.mockResolvedValue({
      conversationId: convId,
      title: 'Debug context growth curve',
      firstTs: '2026-12-11T10:00:00Z',
      lastTs: '2026-12-11T10:15:00Z',
      turns: 2,
      mainTurns: 2,
      subagentTurns: 0,
      errors: 0,
      retries: 0,
      truncated: 0,
      inputTokens: 52000,
      outputTokens: 900,
      cachedTokens: 14000,
      cacheHitRate: 0.27,
      peakInput: 40000,
      distinctNodes: 1,
      compactions: 1,
      turnsList: [
        {
          turn: 1,
          requestId: 'turn-req-1',
          ts: '2026-12-11T10:00:00Z',
          status: 200,
          durationMs: 1100,
          inputTokens: 40000,
          outputTokens: 500,
          cachedTokens: 10000,
          inWindow: false,
        },
        {
          turn: 2,
          requestId: 'turn-req-2',
          ts: '2026-12-11T10:15:00Z',
          status: 200,
          durationMs: 900,
          inputTokens: 12000,
          outputTokens: 400,
          cachedTokens: 4000,
          compactionDrop: true,
          inWindow: true,
        },
      ],
    });

    const { container } = render(<RequestsPage config={config} />);
    await settle();

    // Switch L4 Segmented from 请求 to 对话
    const switchEl = container.querySelector('[data-role="requests-view-switch"]');
    const convSeg = Array.from(switchEl?.querySelectorAll<HTMLElement>('.ant-segmented-item') ?? []).find(
      (el) => el.textContent?.trim() === '对话',
    );
    expect(convSeg).toBeTruthy();
    click(convSeg!);
    await settle();

    expect(getConversationsMock).toHaveBeenCalled();
    expect(container.textContent).toContain('Debug context growth curve');

    const reqCallsBeforeFocus = getRequestsMock.mock.calls.length;
    const bdCallsBeforeFocus = getBreakdownMock.mock.calls.length;
    const seriesCallsBeforeFocus = getSeriesMock.mock.calls.length;

    // Click conversation card -> focus mode
    const card = Array.from(container.querySelectorAll<HTMLElement>('[role="button"]')).find((el) =>
      el.textContent?.includes('Debug context growth curve'),
    );
    expect(card).toBeTruthy();
    click(card!);
    await settle();

    expect(window.location.search).toContain(`conversation=${convId}`);
    expect(getConversationDetailMock).toHaveBeenCalledTimes(1);
    expect(getConversationDetailMock).toHaveBeenCalledWith(convId, expect.anything());
    expect(getRequestsMock.mock.calls.length).toBe(reqCallsBeforeFocus);
    expect(getBreakdownMock.mock.calls.length).toBe(bdCallsBeforeFocus);
    expect(getSeriesMock.mock.calls.length).toBe(seriesCallsBeforeFocus);
    expect(container.querySelector('[data-role="conversation-focus-kpis"]')).toBeTruthy();

    // Focus header displays conversation title; the global filter chip bar is hidden.
    expect(container.textContent).toContain('Debug context growth curve');
    expect(container.querySelector('[data-chip="conversation"]')).toBeNull();

    // Clicking T2 bar in ConversationCurve opens RequestDetailDrawer
    const bar2 = container.querySelector('[data-testid="turn-bar-2"]');
    expect(bar2).toBeTruthy();
    click(bar2!);
    await settle();
    expect(getRequestMock).toHaveBeenCalledWith('turn-req-2');

    // Back to conversation list exits focus mode cleanly
    click(buttonByText(container, '返回对话列表'));
    await settle();

    expect(window.location.search).not.toContain('conversation=');
    expect(container.querySelector('[data-role="conversation-focus-kpis"]')).toBeNull();
  });
});

// Mutable failure toggle for the getToolCalls mock below (armToolCalls reads it).
const toolCallsState = { fail: false };

function toolCallsPayload(): ToolCallsResponse {
  return {
    calls: [
      {
        callId: 'call-1',
        requestId: 'turn-req-2',
        conversationId: 'conv-1',
        toolName: 'read_file',
        arguments: '{"path":"a.sql"}',
        result: 'file contents',
        resultRequestId: 'turn-req-2',
        ts: '2026-12-11T10:15:00Z',
        originTurn: 2,
        originRequestId: 'turn-req-2',
      },
    ],
    truncatedCalls: false,
    completeness: {
      verdict: 'gapped',
      gaps: [{ kind: 'audit_off', turn: 2, requestId: 'turn-req-2' }],
      caveats: [],
    },
    evidence: { turns: 2, captured: 2, bodyCaptured: 2, headerOnly: 0, missing: 0, legacy: 0, sseFirstLast: 0, truncated: 0 },
  } as unknown as ToolCallsResponse;
}

// (Re)arm the getToolCalls mock; the failure toggle is reset in beforeEach.
function armToolCalls() {
  getToolCallsMock.mockImplementation(async () => {
    if (toolCallsState.fail) throw new Error('tool calls offline');
    return toolCallsPayload();
  });
}

function focusDetail(): ConversationDetail {
  return {
    conversationId: 'conv-1',
    title: 'Fix SQLite lock',
    firstTs: '2026-12-11T10:00:00Z',
    lastTs: '2026-12-11T10:15:00Z',
    turns: 2,
    mainTurns: 2,
    subagentTurns: 0,
    errors: 0,
    retries: 0,
    truncated: 0,
    inputTokens: 52000,
    outputTokens: 900,
    cachedTokens: 14000,
    cacheHitRate: 0.27,
    peakInput: 40000,
    distinctNodes: 1,
    compactions: 1,
    turnsList: [
      {
        turn: 1,
        requestId: 'turn-req-1',
        ts: '2026-12-11T10:00:00Z',
        status: 200,
        durationMs: 1100,
        inputTokens: 40000,
        outputTokens: 500,
        cachedTokens: 10000,
        inWindow: false,
      } as unknown as ConversationDetail['turnsList'][number],
      {
        turn: 2,
        requestId: 'turn-req-2',
        ts: '2026-12-11T10:15:00Z',
        status: 200,
        durationMs: 900,
        inputTokens: 12000,
        outputTokens: 400,
        cachedTokens: 4000,
        compactionDrop: true,
        inWindow: true,
      } as unknown as ConversationDetail['turnsList'][number],
    ],
  } as unknown as ConversationDetail;
}

function segmentedItem(container: ParentNode, label: string, scope?: Element | null): HTMLElement {
  const root: ParentNode = scope ?? container;
  const items = Array.from(root.querySelectorAll<HTMLElement>('.ant-segmented-item'));
  const hit = items.find((el) => (el.textContent ?? '').replace(/\s+/g, '') === label.replace(/\s+/g, ''));
  if (!hit) {
    throw new Error(`segmented item ${label} not found; have ${items.map((el) => el.textContent).join('|')}`);
  }
  return hit;
}

async function renderFocus() {
  window.history.replaceState(null, '', '/?view=conversations&conversation=conv-1');
  getConversationDetailMock.mockResolvedValue(focusDetail());
  armToolCalls();
  const rendered = render(<RequestsPage config={config} />);
  await settle();
  await settle();
  return rendered;
}

describe('RequestsPage tool-chain mode', () => {
  beforeEach(() => {
    resetEnv();
    toolCallsState.fail = false;
  });

  it('fetches tool calls on switching to 工具链, renders banner/call, hides turn list, and switches back', async () => {
    const { container } = await renderFocus();

    const modeSwitch = Array.from(container.querySelectorAll('.gw-segmented-prominent')).find((el) =>
      (el.textContent ?? '').includes('对话时间线'),
    );
    expect(modeSwitch?.textContent).toContain('工具链');
    expect(container.querySelector('[data-role="conversation-focus-kpis"]')).toBeTruthy();
    expect(container.textContent).toContain('Fix SQLite lock');
    // Turns mode is the default: turn list visible, no tool fetch yet.
    expect(container.querySelector('[data-testid="turn-bar-2"]')).toBeTruthy();
    expect(getToolCallsMock).not.toHaveBeenCalled();

    click(segmentedItem(container, '工具链'));
    await settle();
    await settle();

    expect(getToolCallsMock).toHaveBeenCalledWith('conv-1', 'timeline');
    expect(container.textContent).toContain('工具链不完整');
    expect(container.textContent).toContain('read_file');
    expect(container.textContent).not.toContain('审计已关闭');
    // Turn list / curve hidden in tools mode.
    expect(container.querySelector('[data-testid="turn-bar-2"]')).toBeNull();

    click(segmentedItem(container, '对话时间线'));
    await settle();

    expect(container.querySelector('[data-testid="turn-bar-2"]')).toBeTruthy();
    expect(container.textContent).not.toContain('read_file');
  });

  it('shows failed state on getToolCalls error and 重试 refetches successfully', async () => {
    toolCallsState.fail = true;
    const { container: box } = await renderFocus();

    click(segmentedItem(box, '工具链'));
    await settle();
    await settle();

    expect(getToolCallsMock).toHaveBeenCalledWith('conv-1', 'timeline');
    expect(box.textContent).toContain('工具调用加载失败');

    // Heal the backend, then retry: a second fetch returns the call.
    toolCallsState.fail = false;
    const callsBefore = getToolCallsMock.mock.calls.length;
    click(buttonByText(box, '重试'));
    await settle();
    await settle();

    expect(getToolCallsMock.mock.calls.length).toBeGreaterThan(callsBefore);
    expect(box.textContent).toContain('read_file');
    expect(box.textContent).not.toContain('工具调用加载失败');
  });

  it('opens a tail error and its off-page result with bounded payload reads', async () => {
    const { container } = await renderFocus();
    const data = toolCallsPayload();
    getToolCallsMock.mockResolvedValueOnce({
      ...data,
      calls: Array.from({length: 6000}, (_, i) => ({
        ...data.calls[0], callId: 'c' + (i+1), turn: Math.floor(i/3)+1,
        originTurn: Math.floor(i/3)+1, resultRequestId: 'tail-result', resultTurn: 2000,
        isError: i===5999, arguments: undefined, result: undefined,
      })),
      timeline: { turns:2000, bucketSize:10, density:Array(200).fill(30), activity:{main:[]}, dispatches:[] },
    });
    click(segmentedItem(container, '工具链'));
    await settle();
    await settle();
    expect(container.querySelector('.tt-id')?.textContent).toBe('c6000');
    expect(container.querySelectorAll('.tt-density i')).toHaveLength(200);
    expect(container.querySelectorAll('.tt-row').length).toBeLessThanOrEqual(24);
    const ids = vi.mocked(getToolPayloads).mock.calls.at(-1)![1];
    expect(ids).toContain('c6000');
    expect(ids.length).toBeLessThanOrEqual(24);
    click(container.querySelectorAll('.tt-meta button')[1]);
    await settle();
    expect(getRequestMock).toHaveBeenLastCalledWith('tail-result');
    click(container.querySelector('.tt-zoom button')!);
    await settle();
    expect(container.querySelector('.tt-id')?.textContent).not.toBe('c6000');
  });

  it('refresh (tick) refetches tool calls while in tools mode', async () => {
    const { container } = await renderFocus();
    click(segmentedItem(container, '工具链'));
    await settle();
    await settle();
    expect(getToolCallsMock).toHaveBeenCalledWith('conv-1', 'timeline');
    const before = getToolCallsMock.mock.calls.length;

    click(container.querySelector('button[aria-label="刷新"]') as HTMLButtonElement);
    await settle();
    await settle();

    expect(getToolCallsMock.mock.calls.length).toBeGreaterThan(before);
    expect(getToolCallsMock).toHaveBeenLastCalledWith('conv-1', 'timeline');
  });
});
