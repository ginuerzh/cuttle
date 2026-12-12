// @vitest-environment jsdom
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { act } from 'react-dom/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConversationSummary } from '../api/types';
import { setActiveLang } from '../i18n';
import { ConversationList } from './ConversationList';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let mounted: { container: HTMLElement; root: ReturnType<typeof createRoot> }[] = [];

function render(el: ReactNode) {
  const container = document.createElement('div');
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(el);
  });
  const handle = { container, root };
  mounted.push(handle);
  return handle;
}

beforeEach(() => setActiveLang('zh-CN'));

afterEach(() => {
  for (const h of mounted) {
    act(() => h.root.unmount());
    h.container.remove();
  }
  mounted = [];
});

const fullId1 = 'abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234561111';
const fullId2 = '9999991234567890abcdef1234567890abcdef1234567890abcdef1234562222';

const sampleConversations: ConversationSummary[] = [
  {
    conversationId: fullId1,
    title: 'Fix SQLite migration deadlock',
    firstTs: '2026-12-11T10:00:00Z',
    lastTs: '2026-12-11T10:30:00Z',
    turns: 5,
    mainTurns: 4,
    subagentTurns: 1,
    errors: 1,
    retries: 0,
    truncated: 0,
    inputTokens: 120000,
    outputTokens: 3200,
    cachedTokens: 60000,
    cacheHitRate: 0.5,
    peakInput: 45000,
    distinctNodes: 2,
    compactions: 1,
    client: 'claude-code',
    clientModel: 'claude-sonnet',
    lastNode: 'n1',
    lastNodeName: 'Anthropic Main',
  },
  {
    conversationId: fullId2,
    title: '',
    firstTs: '2026-12-11T09:00:00Z',
    lastTs: '2026-12-11T09:10:00Z',
    turns: 2,
    mainTurns: 2,
    subagentTurns: 0,
    errors: 0,
    retries: 0,
    truncated: 0,
    inputTokens: 8000,
    outputTokens: 500,
    cachedTokens: 0,
    cacheHitRate: 0,
    peakInput: 5000,
    distinctNodes: 1,
    compactions: 0,
  },
];

describe('ConversationList', () => {
  it('renders first-turn title with truncated ID badge, falls back to truncated ID when title is empty, shows ungrouped banner and multi-node tag, and fires onSelectConversation', () => {
    const onSelect = vi.fn();
    const { container } = render(
      <ConversationList
        conversations={sampleConversations}
        ungroupedCount={7}
        onSelectConversation={onSelect}
      />,
    );

    expect(container.textContent).toContain('Fix SQLite migration deadlock');
    expect(container.textContent).toContain('abcdef…1111');
    expect(container.textContent).toContain('999999…2222');
    expect(container.textContent).toContain('另有 7 条未携带会话标识的独立请求未归组');
    expect(container.textContent).toContain('多节点 (2)');
    expect(container.textContent).toContain('压缩 ×1');

    const cards = container.querySelectorAll('[role="button"]');
    expect(cards.length).toBe(2);
    act(() => {
      cards[0].dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(onSelect).toHaveBeenCalledWith(fullId1);
  });
});
