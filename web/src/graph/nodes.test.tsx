import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { NodeProps } from '@xyflow/react';
import { ReactFlowProvider } from '@xyflow/react';
import type { GraphNode } from './build';
import { BindingNode, EntrypointNode, NodeBody, NodeStats, ProviderNode, RouteNode, handleStyle, nodeMood, selectionStyle } from './nodes';
import { setActiveLang } from '../i18n';

const stats = (requests: number, errors: number) => ({
  requests,
  errors,
  attempts: 0,
  retriedRequests: 0,
  p50Ms: 0,
  p95Ms: 0,
  inputTokens: 0,
  outputTokens: 0,
  cachedTokens: 0,
  outputTokensPerSecond: 0,
  lastFailureStatus: 0,
  lastAttemptStatus: 0,
});

describe('selectionStyle', () => {
  it('draws selection inside the box without changing its size', () => {
    const selected = selectionStyle(true, '#16a34a');
    expect(selected.borderColor).toBe('#0ea5e9');
    expect(selected.boxShadow).toContain('inset');
    expect(selected).not.toHaveProperty('borderWidth');
  });
});

describe('handleStyle', () => {
  it('enlarges the endpoint dot so it is easier to grab', () => {
    const style = handleStyle('#6366f1');
    expect(style.width).toBe(14);
    expect(style.height).toBe(14);
    expect(style.background).toBe('#6366f1');
    expect(style.opacity).toBeUndefined();
  });

  it('hides the dot when no connection can start, keeping its box for the edges', () => {
    const style = handleStyle('#6366f1', false);
    expect(style.opacity).toBe(0);
    expect(style.width).toBe(14);
    expect(style.height).toBe(14);
  });

  it('moves the hidden dot flush inside the card so the line still reaches it', () => {
    // React Flow anchors an edge to the outer edge of the handle box, so a dot
    // centred on the border would leave a 7px gap once it is invisible.
    expect(handleStyle('#6366f1', false).transform).toBe('translateY(-50%)');
    expect(handleStyle('#6366f1').transform).toBeUndefined();
  });
});

describe('endpoint dots', () => {
  const render = (isConnectable: boolean) =>
    renderToStaticMarkup(
      <ReactFlowProvider>
        <RouteNode
          {...({
            id: 'route:x',
            type: 'route',
            data: { kind: 'route', label: 'x' },
            selected: false,
            isConnectable,
          } as unknown as NodeProps<GraphNode>)}
        />
      </ReactFlowProvider>,
    );

  it('shows the dots only in edit mode', () => {
    const monitor = render(false);
    expect(monitor).toContain('opacity:0');
    expect(monitor).toContain('translateY(-50%)');
    const edit = render(true);
    expect(edit).not.toContain('opacity:0');
    expect(edit).not.toContain('translateY(-50%)');
  });
});

describe('NodeBody', () => {
  it('renders only the stable label and sub-lines', () => {
    const html = renderToStaticMarkup(<NodeBody label="route" sub="4 nodes · round" />);
    expect(html).toContain('route');
    expect(html).toContain('4 nodes · round');
    expect(html).not.toContain('position:absolute');
  });
});

describe('EntrypointNode', () => {
  it('uses the gateway icon instead of the old alias tag', () => {
    const props = {
      id: 'entrypoint:main',
      type: 'entrypoint',
      data: { kind: 'entrypoint', label: 'main' },
      selected: false,
      isConnectable: false,
    } as unknown as NodeProps<GraphNode>;

    const html = renderToStaticMarkup(
      <ReactFlowProvider>
        <EntrypointNode {...props} />
      </ReactFlowProvider>,
    );
    expect(html).toContain('anticon-gateway');
    expect(html).not.toContain('anticon-tag');
  });

  it('dims a disabled entrypoint node', () => {
    const props = {
      id: 'entrypoint:paused',
      type: 'entrypoint',
      data: { kind: 'entrypoint', label: 'paused', disabled: true },
      selected: false,
      isConnectable: false,
    } as unknown as NodeProps<GraphNode>;

    const html = renderToStaticMarkup(
      <ReactFlowProvider>
        <EntrypointNode {...props} />
      </ReactFlowProvider>,
    );
    expect(html).toContain('opacity:0.55');
    expect(html).toContain('var(--gw-node-disabled-bg)');
  });
});

describe('nodeMood', () => {
  it('maps traffic health to the visible states', () => {
    expect(nodeMood(undefined)).toBe('idle');
    expect(nodeMood(stats(0, 0))).toBe('idle');
    expect(nodeMood(stats(10, 0))).toBe('healthy');
    expect(nodeMood(stats(100, 1))).toBe('warn');
    expect(nodeMood(stats(10, 2))).toBe('error');
    expect(nodeMood(stats(10, 0), true)).toBe('dead');
  });

  it('gives partial death its own mood and lets dead win', () => {
    expect(nodeMood(stats(10, 0), false, true)).toBe('partial');
    expect(nodeMood(stats(10, 0), true, true)).toBe('dead');
    expect(nodeMood(stats(10, 2), false, true)).toBe('partial');
  });
});

describe('status badge placement', () => {
  const nodeProps = (type: string, id: string) =>
    ({
      id,
      type,
      data: { kind: type, label: type, metrics: stats(10, 0) },
      selected: false,
      isConnectable: false,
    }) as unknown as NodeProps<GraphNode>;

  it('shows the badge only on binding nodes', () => {
    const entrypoint = renderToStaticMarkup(
      <ReactFlowProvider>
        <EntrypointNode {...nodeProps('entrypoint', 'entrypoint:x')} />
      </ReactFlowProvider>,
    );
    const route = renderToStaticMarkup(
      <ReactFlowProvider>
        <RouteNode {...nodeProps('route', 'route:x')} />
      </ReactFlowProvider>,
    );
    const provider = renderToStaticMarkup(
      <ReactFlowProvider>
        <ProviderNode {...nodeProps('provider', 'provider:x')} />
      </ReactFlowProvider>,
    );
    const binding = renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...nodeProps('node', 'node:x')} />
      </ReactFlowProvider>,
    );

    expect(entrypoint).not.toContain('data-status');
    expect(route).not.toContain('data-status');
    expect(provider).not.toContain('data-status');
    expect(binding).toContain('data-status="healthy"');
  });
});

describe('BindingNode', () => {
  const props = {
    id: 'node:a',
    type: 'node',
    data: { kind: 'node', label: 'a' },
    selected: false,
    isConnectable: false,
  } as unknown as NodeProps<GraphNode>;

  const render = (data: Partial<GraphNode['data']>) => {
    const nodeProps = { ...props, data: { ...props.data, ...data } } as unknown as NodeProps<GraphNode>;
    return renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...nodeProps} />
      </ReactFlowProvider>,
    );
  };

  it('hides the dead state and the mood badge for an idle node', () => {
    const html = render({});
    expect(html).toContain('background:#0891b2');
    expect(html).not.toContain('var(--gw-text-muted)');
    expect(html).not.toContain('data-status');
  });

  it('greys the node icon and shows the dead icon inside the inline badge rail', () => {
    const html = render({ dead: true });
    expect(html).toContain('background:var(--gw-text-muted)');
    expect(html).toContain('border-radius:9999px');
    expect(html).toContain('border-radius:50%');
    expect(html).toContain('data-badge-rail="true"');
    expect(html).toContain('data-status="dead"');
    expect(html).toContain('aria-label="dead"');
    expect(html).toContain('title="dead"');
    expect(html).toContain('viewBox="0 0 90 90"');
    expect(html).toContain('width="13"');
    expect(html).not.toContain('top:5px');
    expect(html).not.toContain('right:6px');
    expect(html).not.toContain('background:#fff');
    expect(html).not.toContain('box-shadow:0 1px 2px');
    expect(html).not.toContain('ant-badge-status-error');
    expect(html).not.toContain('>dead<');
  });

  it('names the dead routes in the badge tooltip instead of their ids', () => {
    const html = render({ deadRoutes: ['r_0000000001'], deadRouteLabels: ['deepseek-flash'] });

    expect(html).toContain('title="dead in deepseek-flash"');
    expect(html).not.toContain('r_0000000001');
  });

  it('shows an amber dead face naming the dead routes', () => {
    const html = render({ deadRoutes: ['r1'] });

    expect(html).toContain('data-status="partial"');
    expect(html).toContain('title="dead in r1"');
    expect(html).toContain('color:#d97706');
    expect(html).not.toContain('background:var(--gw-text-muted)');
  });

  it('explains a dead node with the window failures, like the panel badge', () => {
    setActiveLang('zh-CN');
    const html = render({
      dead: true,
      metrics: {
        ...stats(12, 3),
        attempts: 2,
        attemptStatus: { '429': 2 },
        failureStatus: { '429': 2, '503': 1 },
        lastFailureTs: new Date(2026, 10, 11, 3, 0, 16).getTime(),
        lastFailureStatus: 429,
      },
    });

    expect(html).toContain('aria-label="dead"');
    expect(html).toContain('title="失败 3（429×2, 503×1）· 重试丢弃 2 · 最后 03:00:16 429"');
  });

  it('keeps the plain dead title when the window has no failure data', () => {
    expect(render({ dead: true })).toContain('title="dead"');
    expect(render({ dead: true, metrics: stats(10, 0) })).toContain('title="dead"');
  });

  it('shows the capture badge only when the node is captured', () => {
    setActiveLang('en-US');
    const captured = render({ captured: { remaining: 190, limit: 200 } });
    expect(captured).toContain('data-badge-rail="true"');
    expect(captured).toContain('data-status="captured"');
    expect(captured).toContain('title="Capturing (remaining 190/200)"');
    expect(captured).toContain('anticon-camera');
    expect(captured).not.toContain('bottom:5px');
    expect(captured).not.toContain('right:6px');
    const plain = render({});
    expect(plain).not.toContain('data-badge-rail="true"');
    expect(plain).not.toContain('data-status="captured"');
    expect(plain).not.toContain('anticon-camera');
  });

  it('shows a smile for healthy traffic and a meh for elevated errors', () => {
    expect(render({ metrics: stats(10, 0) })).toContain('anticon-smile');
    expect(render({ metrics: stats(10, 0) })).toContain('data-status="healthy"');
    expect(render({ metrics: stats(100, 1) })).toContain('anticon-meh');
    expect(render({ metrics: stats(100, 1) })).toContain('data-status="warn"');
  });

  it('shows a frown for a high error rate', () => {
    const html = render({ metrics: stats(10, 2) });
    expect(html).toContain('anticon-frown');
    expect(html).toContain('data-status="error"');
    expect(html).toContain('#dc2626');
    expect(html).not.toContain('anticon-meh');
  });

  it('flashes the icon for a traffic pulse and turns red for errors', () => {
    const pulseProps = {
      ...props,
      data: { ...props.data, pulse: 3, error: false },
    } as unknown as NodeProps<GraphNode>;
    const html = renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...pulseProps} />
      </ReactFlowProvider>,
    );
    expect(html).toContain('gw-node-flash');
    expect(html).not.toContain('gw-node-pulse');
    expect(html).not.toContain('gw-node-flash-error');

    const errorProps = {
      ...props,
      data: { ...props.data, pulse: 3, error: true },
    } as unknown as NodeProps<GraphNode>;
    const errorHtml = renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...errorProps} />
      </ReactFlowProvider>,
    );
    expect(errorHtml).toContain('gw-node-flash-error');
  });

  it('does not flash while idle', () => {
    const html = renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...props} />
      </ReactFlowProvider>,
    );
    expect(html).not.toContain('gw-node-flash');
  });
});

describe('NodeStats', () => {
  it('renders nothing when metrics are unavailable', () => {
    expect(renderToStaticMarkup(<NodeStats />)).toBe('');
  });

  it('renders the metrics outside the node flow', () => {
    const html = renderToStaticMarkup(
      <NodeStats
        metrics={{
          requests: 10,
          errors: 0,
          attempts: 0,
          retriedRequests: 0,
          p50Ms: 3,
          p95Ms: 5,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          outputTokensPerSecond: 0,
          lastFailureStatus: 0,
          lastAttemptStatus: 0,
        }}
      />,
    );

    // Absolute and anchored to the card bottom: the caption must never change
    // the node size, otherwise switching edit/monitor moves every edge.
    expect(html).toContain('position:absolute');
    expect(html).toContain('top:100%');
    expect(html).toContain('text-align:center');
    expect(html).toContain('10 ·');
    expect(html).not.toContain('req');
  });

  it('colors the error rate red and drops the err suffix', () => {
    const html = renderToStaticMarkup(
      <NodeStats
        metrics={{
          requests: 10,
          errors: 2,
          attempts: 0,
          retriedRequests: 0,
          p50Ms: 3,
          p95Ms: 5,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          outputTokensPerSecond: 0,
          lastFailureStatus: 0,
          lastAttemptStatus: 0,
        }}
      />,
    );

    expect(html).toContain('10 ·');
    expect(html).toContain('20%');
    expect(html).toContain('color:#dc2626');
    expect(html).not.toContain('err');
    expect(html).not.toContain('req');
  });

  it('hides the error share when there are no errors', () => {
    const html = renderToStaticMarkup(
      <NodeStats
        metrics={{
          requests: 10,
          errors: 0,
          attempts: 0,
          retriedRequests: 0,
          p50Ms: 3,
          p95Ms: 5,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          outputTokensPerSecond: 0,
          lastFailureStatus: 0,
          lastAttemptStatus: 0,
        }}
      />,
    );

    expect(html).toContain('10 · p95 5ms');
    expect(html).not.toContain('0.0%');
  });

  it('renders long p95 latencies in seconds, never as kms', () => {
    const html = renderToStaticMarkup(
      <NodeStats
        metrics={{
          requests: 10,
          errors: 0,
          attempts: 0,
          retriedRequests: 0,
          p50Ms: 800,
          p95Ms: 1500,
          inputTokens: 0,
          outputTokens: 0,
          cachedTokens: 0,
          outputTokensPerSecond: 0,
          lastFailureStatus: 0,
          lastAttemptStatus: 0,
        }}
      />,
    );

    expect(html).toContain('p95 1.5s');
    expect(html).not.toContain('kms');
  });

  it('shows the token rate only when asked and available', () => {
    const metrics = {
      requests: 10, errors: 0, attempts: 0, retriedRequests: 0, p50Ms: 3, p95Ms: 5,
      inputTokens: 0, outputTokens: 80, cachedTokens: 0,
      outputTokensPerSecond: 42.34, lastFailureStatus: 0, lastAttemptStatus: 0,
    };
    const withRate = renderToStaticMarkup(<NodeStats metrics={metrics} showRate />);
    expect(withRate).toContain('42.3 tok/s');

    const withoutRate = renderToStaticMarkup(<NodeStats metrics={metrics} />);
    expect(withoutRate).not.toContain('tok/s');
  });

  it('omits a zero token rate', () => {
    const html = renderToStaticMarkup(
      <NodeStats
        metrics={{
          requests: 10, errors: 0, attempts: 0, retriedRequests: 0, p50Ms: 3, p95Ms: 5,
          inputTokens: 0, outputTokens: 0, cachedTokens: 0,
          outputTokensPerSecond: 0,
          lastFailureStatus: 0,
          lastAttemptStatus: 0,
        }}
        showRate
      />,
    );
    expect(html).not.toContain('tok/s');
  });
});

describe('DraftBadge', () => {
  it('marks an unconnected entrypoint and node', () => {
    setActiveLang('zh-CN');
    const entryProps = {
      id: 'entrypoint:e_0000000001',
      type: 'entrypoint',
      data: { kind: 'entrypoint', label: 'draft', unconnected: true },
      selected: false,
      isConnectable: false,
    } as unknown as NodeProps<GraphNode>;
    const entry = renderToStaticMarkup(
      <ReactFlowProvider>
        <EntrypointNode {...entryProps} />
      </ReactFlowProvider>,
    );
    expect(entry).toContain('data-status="draft"');
    expect(entry).toContain('未连接');
    expect(entry).toContain('anticon-disconnect');
    expect(entry).not.toContain('>未连接<');

    const nodeProps = {
      id: 'node:n_0000000001',
      type: 'node',
      data: {
        kind: 'node',
        label: 'draft',
        unconnected: true,
        node: { id: 'n_0000000001', name: 'draft', provider: '', model: '' },
      },
      selected: false,
      isConnectable: false,
    } as unknown as NodeProps<GraphNode>;
    const node = renderToStaticMarkup(
      <ReactFlowProvider>
        <BindingNode {...nodeProps} />
      </ReactFlowProvider>,
    );
    expect(node).toContain('data-status="draft"');
    expect(node).toContain('未连接');
    expect(node).toContain('anticon-disconnect');
    expect(node).not.toContain('>未连接<');
  });
});
