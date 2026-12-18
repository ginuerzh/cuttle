import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  createCaptureRule,
  createGatewayKey,
  createProvider,
  deleteGatewayKey,
  deleteNode,
  deleteProvider,
  deleteRoute,
  getAttempts,
  getConfig,
  getEntrypointHealth,
  getGatewayKeyUsage,
  getProviderModels,
  getProviderUsage,
  getRequests,
  getBreakdown,
  getSeries,
  getSubagentHealth,
  getToolCalls,
  getTopologyPositions,
  listCaptureRules,
  putStatsCapture,
  rotateGatewayKey,
  testProvider,
  updateGatewayKey,
  updateNode,
  updateProvider,
  updateRoute,
} from './client';

describe('request', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('accepts an empty 201 response', async () => {
    vi.stubGlobal('document', { cookie: '' });
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(null, { status: 201 })),
    );

    await expect(createProvider({ name: 'p' })).resolves.toBeUndefined();
  });
});

it('normalizes topology positions', async () => {
  vi.stubGlobal('document', { cookie: '' });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(JSON.stringify({ positions: { a: { x: 1, y: 2 } } }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    ),
  );
  await expect(getTopologyPositions()).resolves.toEqual({ a: { x: 1, y: 2 } });
});

it('requests the session series with the bucket and the list filters', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({ bucket: '2m0s', points: [] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);
  const from = new Date(Date.UTC(2026, 10, 11, 10, 0, 0));
  const to = new Date(from.getTime() + 60 * 60_000);

  await getSeries({ from, to, bucket: 120_000, node: 'n1', errorsOnly: true });

  const url = String((fetchMock.mock.calls[0] as unknown as [string])[0]);
  expect(url).toContain('/api/stats/series?');
  expect(url).toContain('bucket=120000ms');
  expect(url).toContain('node=n1');
  expect(url).toContain('errors=1');
  expect(url).toContain(`from=${encodeURIComponent(from.toISOString())}`);
});

it('loads capture rules as an array', async () => {
  vi.stubGlobal('document', { cookie: '' });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } })),
  );
  await expect(listCaptureRules()).resolves.toEqual([]);
});

it('creates a capture rule', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({ id: 'cap-1', reason: 'test', limit: 5, used: 0 }), {
      status: 201,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);
  await expect(
    createCaptureRule({ route: 'fast', reason: 'test', limit: 5, ttlSeconds: 60 }),
  ).resolves.toMatchObject({ id: 'cap-1' });
  expect(fetchMock).toHaveBeenCalledWith(
    '/api/captures',
    expect.objectContaining({ method: 'POST' }),
  );
  await createCaptureRule({ node: 'n1', provider: 'p1', reason: 'panel:quick', limit: 200, ttlSeconds: 300 });
  const body = JSON.parse(String((fetchMock.mock.calls[1] as unknown as [string, RequestInit])[1].body));
  expect(body).toMatchObject({ node: 'n1', provider: 'p1', reason: 'panel:quick', limit: 200, ttlSeconds: 300 });
});

it('filters captured requests', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
  await getRequests({ from: new Date(0), to: new Date(), capturedOnly: true, limit: 10 });
  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url).toContain('captured=1');
});

it('loads provider usage and normalizes null arrays', async () => {
  vi.stubGlobal('document', { cookie: '' });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(JSON.stringify({ providers: null, totals: null }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    ),
  );
  await expect(getProviderUsage({ from: new Date(0), to: new Date() })).resolves.toMatchObject({
    providers: [],
  });
});

it('passes refresh to provider usage', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({ providers: [] }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);
  await getProviderUsage({ from: new Date(0), to: new Date(), refresh: true });
  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url).toContain('refresh=1');
});

it('creates a gateway key', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({ name: 'claude-code', key: 'sk-gw-abc' }), {
      status: 201,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);

  await expect(createGatewayKey({ name: 'claude-code' })).resolves.toEqual({
    name: 'claude-code',
    key: 'sk-gw-abc',
  });
  expect(fetchMock).toHaveBeenCalledWith(
    '/api/gateway-keys',
    expect.objectContaining({
      method: 'POST',
      body: JSON.stringify({ name: 'claude-code' }),
    }),
  );
});

it('loads gateway key usage', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const body = {
    from: '2026-11-06T00:00:00.000Z',
    to: '2026-11-07T00:00:00.000Z',
    totals: { requests: 3, errors: 1, inputTokens: 40, outputTokens: 8, cachedTokens: 2 },
    keys: [],
  };
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    ),
  );

  await expect(
    getGatewayKeyUsage({ from: new Date('2026-11-06T00:00:00Z'), to: new Date('2026-11-07T00:00:00Z') }),
  ).resolves.toEqual(body);
});

it('normalizes missing gateway key usage fields', async () => {
  vi.stubGlobal('document', { cookie: '' });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }),
    ),
  );

  await expect(
    getGatewayKeyUsage({ from: new Date(0), to: new Date() }),
  ).resolves.toMatchObject({
    totals: { requests: 0, errors: 0, inputTokens: 0, outputTokens: 0, cachedTokens: 0 },
    keys: [],
  });
});

it('filters requests by gateway key', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);
  await getRequests({ from: new Date(0), to: new Date(), gatewayKey: 'alpha' });
  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url).toContain('key=alpha');
});

it('updates the capture policy', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetchMock);
  await putStatsCapture({ mode: 'header', sampleRate: 0.5, maxBytes: 1048576, retain: '24h', headerNames: ['x-corp-trace'] });
  expect(fetchMock).toHaveBeenCalledWith(
    '/api/stats/capture',
    expect.objectContaining({
      method: 'PUT',
      body: JSON.stringify({ mode: 'header', sampleRate: 0.5, maxBytes: 1048576, retain: '24h', headerNames: ['x-corp-trace'] }),
    }),
  );
});

it('addresses every entity mutation and lookup by id', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetchMock);

  await updateProvider('p_3k9x2m4q7a', { name: 'DeepSeek' });
  await deleteProvider('p_3k9x2m4q7a');
  await testProvider('p_3k9x2m4q7a');
  await getProviderModels('p_3k9x2m4q7a', true);
  await updateNode('n_3k9x2m4q7a', { name: 'fast' });
  await deleteNode('n_3k9x2m4q7a');
  await updateRoute('r_3k9x2m4q7a', { name: 'fast' });
  await deleteRoute('r_3k9x2m4q7a');
  await updateGatewayKey('gk_3k9x2m4q7a', { enabled: false });
  await rotateGatewayKey('gk_3k9x2m4q7a');
  await deleteGatewayKey('gk_3k9x2m4q7a');

  const calls = fetchMock.mock.calls.map((call) => {
    const [path, init] = call as unknown as [string, RequestInit];
    return `${init.method} ${path}`;
  });
  expect(calls).toEqual([
    'PUT /api/providers/p_3k9x2m4q7a',
    'DELETE /api/providers/p_3k9x2m4q7a',
    'POST /api/providers/p_3k9x2m4q7a/test',
    'GET /api/providers/p_3k9x2m4q7a/models?refresh=1',
    'PUT /api/nodes/n_3k9x2m4q7a',
    'DELETE /api/nodes/n_3k9x2m4q7a',
    'PUT /api/routes/r_3k9x2m4q7a',
    'DELETE /api/routes/r_3k9x2m4q7a',
    'PUT /api/gateway-keys/gk_3k9x2m4q7a',
    'POST /api/gateway-keys/gk_3k9x2m4q7a/rotate',
    'DELETE /api/gateway-keys/gk_3k9x2m4q7a',
  ]);
});

it('builds the attempts query from the present filters only', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);

  await getAttempts({
    from: new Date('2026-11-11T00:00:00Z'),
    to: new Date('2026-11-11T01:00:00Z'),
    limit: 50,
    node: 'n_0000000001',
    status: 429,
  });

  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url.startsWith('/api/attempts?')).toBe(true);
  const params = new URL(url, 'http://localhost').searchParams;
  expect(params.get('from')).toBe('2026-11-11T00:00:00.000Z');
  expect(params.get('to')).toBe('2026-11-11T01:00:00.000Z');
  expect(params.get('limit')).toBe('50');
  expect(params.get('node')).toBe('n_0000000001');
  expect(params.get('status')).toBe('429');
  expect(params.get('route')).toBeNull();
  expect(params.get('provider')).toBeNull();
  expect(params.get('errorClass')).toBeNull();
  expect(params.get('offset')).toBeNull();
});

it('omits the attempt status filter for 0, which means any status', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);

  await getAttempts({ from: new Date(0), to: new Date(0), status: 0 });

  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  const params = new URL(url, 'http://localhost').searchParams;
  expect(params.get('status')).toBeNull();
  expect(params.get('limit')).toBe('100');
});

it('sends entity ids as request filters', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('[]', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);

  await getRequests({
    from: new Date(0),
    to: new Date(0),
    provider: 'p_3k9x2m4q7a',
    route: 'r_3k9x2m4q7a',
    node: 'n_3k9x2m4q7a',
    entrypoint: 'e_3k9x2m4q7a',
    gatewayKey: 'gk_3k9x2m4q7a',
  });

  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  const params = new URL(url, 'http://localhost').searchParams;
  expect(params.get('provider')).toBe('p_3k9x2m4q7a');
  expect(params.get('route')).toBe('r_3k9x2m4q7a');
  expect(params.get('node')).toBe('n_3k9x2m4q7a');
  expect(params.get('entrypoint')).toBe('e_3k9x2m4q7a');
  expect(params.get('key')).toBe('gk_3k9x2m4q7a');
});

it('requests the entrypoint binding health and never returns null', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () => new Response('null', { status: 200, headers: { 'Content-Type': 'application/json' } }));
  vi.stubGlobal('fetch', fetchMock);

  await expect(getEntrypointHealth()).resolves.toEqual([]);
  expect(fetchMock).toHaveBeenCalledWith('/api/entrypoints/health', expect.objectContaining({ method: 'GET' }));
});

it('normalizes entrypoints without bindings to an empty list', async () => {
  vi.stubGlobal('document', { cookie: '' });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      new Response(
        JSON.stringify({
          gateway: { listen: ':8787' },
          admin: { listen: ':8788', sessionTTL: '12h' },
          entrypoints: [{ id: 'e_0000000001', name: 'draft', match: ['*'] }],
          providers: [],
          nodes: [],
          routes: [],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    ),
  );

  const cfg = await getConfig();
  expect(cfg.entrypoints[0].routes).toEqual([]);
});

it('passes the subagent filter and leaves it out when unset', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url));
      return new Response(JSON.stringify([]), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }),
  );

  const from = new Date('2026-11-19T00:00:00Z');
  const to = new Date('2026-11-19T01:00:00Z');
  await getRequests({ from, to, subagent: '1' });
  await getRequests({ from, to });
  await getRequests({ from, to, subagent: '0' });

  expect(urls[0]).toContain('subagent=1');
  expect(urls[1]).not.toContain('subagent=');
  expect(urls[2]).toContain('subagent=0');
});

it('applies the subagent filter to the series too', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url));
      return new Response(JSON.stringify({ bucket: '1h', points: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }),
  );

  const from = new Date('2026-11-19T00:00:00Z');
  const to = new Date('2026-11-19T01:00:00Z');
  await getSeries({ from, to, bucket: 3_600_000, subagent: '1' });
  await getSeries({ from, to, bucket: 3_600_000 });

  expect(urls[0]).toContain('subagent=1');
  expect(urls[1]).not.toContain('subagent=');
});

it('requests the per-client subagent marker health', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url));
      return new Response(
        JSON.stringify([
          { source: 'opencode', client: 'opencode', requests: 10, marked: 10, markedPct: 100, status: 'ok' },
        ]),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    }),
  );

  const from = new Date('2026-11-20T00:00:00Z');
  const to = new Date('2026-11-21T00:00:00Z');
  const rows = await getSubagentHealth({ from, to });
  expect(urls[0]).toContain('/api/subagent/health');
  expect(urls[0]).toContain('from=');
  expect(rows[0]).toEqual({
    source: 'opencode', client: 'opencode', requests: 10, marked: 10, markedPct: 100, status: 'ok',
  });
});

it('passes metric and quality filters to getSeries and getBreakdown', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url));
      return new Response(JSON.stringify({ bucket: '1m', points: [], groupBy: 'node', kpi: {}, items: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }),
  );

  const from = new Date('2026-11-19T00:00:00Z');
  const to = new Date('2026-11-19T01:00:00Z');
  await getSeries({
    from,
    to,
    bucket: 60_000,
    metric: 'latency',
    finish: 'length',
    truncated: '1',
    early: true,
  });
  await getBreakdown({
    from,
    to,
    groupBy: 'error_class',
    limit: 6,
    compare: true,
    finish: 'stop',
    early: true,
  });

  expect(urls[0]).toContain('/api/stats/series?');
  expect(urls[0]).toContain('metric=latency');
  expect(urls[0]).toContain('finish=length');
  expect(urls[0]).toContain('truncated=1');
  expect(urls[0]).toContain('early=1');

  expect(urls[1]).toContain('/api/stats/breakdown?');
  expect(urls[1]).toContain('groupBy=error_class');
  expect(urls[1]).toContain('limit=6');
  expect(urls[1]).toContain('compare=1');
  expect(urls[1]).toContain('finish=stop');
  expect(urls[1]).toContain('early=1');
});

it('requests tool calls with the URL-encoded conversation and limit', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({ calls: [], truncatedCalls: false }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);

  await expect(getToolCalls('conv 1', 1000)).resolves.toMatchObject({ calls: [], truncatedCalls: false });

  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url).toBe('/api/stats/tool-calls?conversation=conv+1&limit=1000');
});

it('omits the limit when unset and normalizes missing calls', async () => {
  vi.stubGlobal('document', { cookie: '' });
  const fetchMock = vi.fn(async () =>
    new Response(JSON.stringify({}), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fetchMock);

  await expect(getToolCalls('conv-1')).resolves.toMatchObject({
    calls: [],
    truncatedCalls: false,
    completeness: undefined,
    evidence: undefined,
  });

  const url = String((fetchMock.mock.calls[0] as unknown[])[0]);
  expect(url).toBe('/api/stats/tool-calls?conversation=conv-1');
});
