import type { ToolIndex, ToolCall } from './types';
import type { Alert, AttemptRow, CaptureRule, ConfigResponse, Entrypoint, EntrypointHealth, ErrorSummary, GatewayKey, GatewayKeySecret, GatewayKeyUsageResponse, GraphMetrics, Health, Node, Preset, ProbeResult, Provider, ProviderKeyInput, ProviderModel, ProviderUsageResponse, RequestRow, Route, RouteHealth, BreakdownDimension, BreakdownResponse, ConversationDetail, ConversationListResult, ConversationSort, SeriesResponse, SessionChartMetric, SubagentHealthRow, ToolCallsResponse, TopologyPosition } from './types';

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export class UnauthorizedError extends ApiError {
  constructor(message = 'unauthorized') {
    super(401, message);
  }
}

function csrfToken(): string {
  const match = document.cookie.match(/(?:^|;\s*)cuttle_csrf=([^;]+)/);
  return match ? decodeURIComponent(match[1]) : '';
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }
  if (method !== 'GET' && method !== 'HEAD') {
    headers['X-CSRF-Token'] = csrfToken();
  }

  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });

  if (res.status === 401) {
    throw new UnauthorizedError();
  }
  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data && typeof data.error === 'string') {
        message = data.error;
      }
    } catch {
      /* keep the status message */
    }
    throw new ApiError(res.status, message);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  const text = await res.text();
  if (!text.trim()) {
    return undefined as T;
  }
  return JSON.parse(text) as T;
}

export function getHealth(): Promise<Health> {
  return request<Health>('GET', '/api/health');
}

export async function getConfig(): Promise<ConfigResponse> {
  const cfg = await request<ConfigResponse>('GET', '/api/config');
  return {
    ...cfg,
    entrypoints: (cfg.entrypoints ?? []).map((e) => ({ ...e, routes: e.routes ?? [] })),
    providers: cfg.providers ?? [],
    nodes: cfg.nodes ?? [],
    routes: cfg.routes ?? [],
  };
}

export function putStatsCapture(input: {
  mode: string;
  sampleRate: number;
  maxBytes: number;
  retain: string;
  headerNames: string[];
}): Promise<void> {
  return request<void>('PUT', '/api/stats/capture', input);
}

export function getGraph(from: Date, to: Date): Promise<GraphMetrics> {
  const q = new URLSearchParams({
    from: from.toISOString(),
    to: to.toISOString(),
  });
  return request<GraphMetrics>('GET', `/api/stats/graph?${q.toString()}`);
}

export function getTopologyPositions(): Promise<Record<string, TopologyPosition>> {
  return request<{ positions?: Record<string, TopologyPosition> }>(
    'GET',
    '/api/topology/positions',
  ).then((data) => data.positions ?? {});
}

export function putTopologyPositions(
  positions: Record<string, TopologyPosition>,
): Promise<void> {
  return request<void>('PUT', '/api/topology/positions', { positions });
}

export async function login(password: string, remember = false): Promise<void> {
  await request<void>('POST', '/api/login', { password, remember });
}

export async function logout(): Promise<void> {
  await request<void>('POST', '/api/logout');
}

export function getPresets(): Promise<Preset[]> {
  return request<Preset[]>('GET', '/api/presets');
}

/** Provider create/update payload; keys are write-only inputs, never the view. */
export interface ProviderInput extends Omit<Partial<Provider>, 'keys'> {
  keys?: ProviderKeyInput[];
}

export function createProvider(p: ProviderInput): Promise<void> {
  return request<void>('POST', '/api/providers', p);
}

export function updateProvider(id: string, p: ProviderInput): Promise<void> {
  return request<void>('PUT', `/api/providers/${encodeURIComponent(id)}`, p);
}

export function deleteProvider(id: string): Promise<void> {
  return request<void>('DELETE', `/api/providers/${encodeURIComponent(id)}`);
}

export function listNodes(): Promise<Node[]> {
  return request<Node[]>('GET', '/api/nodes');
}

export function createNode(n: Partial<Node>): Promise<void> {
  return request<void>('POST', '/api/nodes', n);
}

export function updateNode(id: string, n: Partial<Node>): Promise<void> {
  return request<void>('PUT', `/api/nodes/${encodeURIComponent(id)}`, n);
}

export function deleteNode(id: string): Promise<void> {
  return request<void>('DELETE', `/api/nodes/${encodeURIComponent(id)}`);
}

export function createRoute(r: Partial<Route>): Promise<void> {
  return request<void>('POST', '/api/routes', r);
}

export function updateRoute(id: string, r: Partial<Route>): Promise<void> {
  return request<void>('PUT', `/api/routes/${encodeURIComponent(id)}`, r);
}

export function deleteRoute(id: string): Promise<void> {
  return request<void>('DELETE', `/api/routes/${encodeURIComponent(id)}`);
}

export function getRouteHealth(): Promise<RouteHealth[]> {
  return request<RouteHealth[]>('GET', '/api/routes/health');
}

/** Binding health of every compiled entrypoint; empty when no data plane is running. */
export function getEntrypointHealth(): Promise<EntrypointHealth[]> {
  return request<EntrypointHealth[] | null>('GET', '/api/entrypoints/health').then((rows) => rows ?? []);
}

/**
 * One entry in the full entrypoint replacement. Order breaks ties between
 * equally specific entries; an entry without an id is new and gets one from
 * the admin API (an id-less entry matched by name adopts the stored id).
 */
export type EntrypointInput = Omit<Entrypoint, 'id'> & { id?: string };

export function putEntrypoints(entrypoints: EntrypointInput[]): Promise<void> {
  return request<void>('PUT', '/api/entrypoints', entrypoints);
}

export function testProvider(id: string): Promise<ProbeResult> {
  return request<ProbeResult>('POST', `/api/providers/${encodeURIComponent(id)}/test`);
}

export function getProviderModels(id: string, refresh = false): Promise<ProviderModel[]> {
  const query = refresh ? '?refresh=1' : '';
  return request<ProviderModel[] | null>('GET', `/api/providers/${encodeURIComponent(id)}/models${query}`).then(
    (models) => models ?? [],
  );
}

/** Every entity filter takes the id; the admin API never matches a display name. */
export interface RequestQuery {
  from: Date;
  to: Date;
  provider?: string;
  route?: string;
  node?: string;
  entrypoint?: string;
  clientModel?: string;
  gatewayKey?: string;
  errorsOnly?: boolean;
  capturedOnly?: boolean;
  errorClass?: string;
  /** '' means either class; '1' and '0' select one. */
  subagent?: string;
  finish?: string;
  /** '' means either; '1' and '0' select one. */
  truncated?: string;
  early?: boolean;
  conversation?: string;
  limit?: number;
}

function appendRequestFilters(params: URLSearchParams, q: Omit<RequestQuery, 'limit'>): void {
  if (q.provider) params.set('provider', q.provider);
  if (q.route) params.set('route', q.route);
  if (q.node) params.set('node', q.node);
  if (q.entrypoint) params.set('entrypoint', q.entrypoint);
  if (q.clientModel) params.set('clientModel', q.clientModel);
  if (q.gatewayKey) params.set('key', q.gatewayKey);
  if (q.errorsOnly) params.set('errors', '1');
  if (q.capturedOnly) params.set('captured', '1');
  if (q.errorClass) params.set('errorClass', q.errorClass);
  if (q.subagent) params.set('subagent', q.subagent);
  if (q.finish) params.set('finish', q.finish);
  if (q.truncated) params.set('truncated', q.truncated);
  if (q.early) params.set('early', '1');
  if (q.conversation) params.set('conversation', q.conversation);
}

export function getRequests(q: RequestQuery): Promise<RequestRow[]> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
    limit: String(q.limit ?? 100),
  });
  appendRequestFilters(params, q);
  return request<RequestRow[] | null>('GET', `/api/requests?${params.toString()}`).then((rows) => rows ?? []);
}

/** Every attempt filter takes the id; an attempt carries no client model, so no entrypoint. */
export interface AttemptQuery {
  from: Date;
  to: Date;
  route?: string;
  node?: string;
  provider?: string;
  /** Upstream status; 0 means any status, matching the admin API. */
  status?: number;
  errorClass?: string;
  limit?: number;
  offset?: number;
}

export function getAttempts(q: AttemptQuery): Promise<AttemptRow[]> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
    limit: String(q.limit ?? 100),
  });
  if (q.route) params.set('route', q.route);
  if (q.node) params.set('node', q.node);
  if (q.provider) params.set('provider', q.provider);
  if (q.status) params.set('status', String(q.status));
  if (q.errorClass) params.set('errorClass', q.errorClass);
  if (q.offset) params.set('offset', String(q.offset));
  return request<AttemptRow[] | null>('GET', `/api/attempts?${params.toString()}`).then((rows) => rows ?? []);
}

export interface SeriesQuery extends Omit<RequestQuery, 'limit'> {
  /** Bucket width in milliseconds; the server clamps it to [1s, 24h]. */
  bucket: number;
  metric?: SessionChartMetric;
}

export function getSeries(q: SeriesQuery): Promise<SeriesResponse> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
    bucket: `${Math.max(1000, Math.round(q.bucket))}ms`,
  });
  if (q.metric) params.set('metric', q.metric);
  appendRequestFilters(params, q);
  return request<SeriesResponse>('GET', `/api/stats/series?${params.toString()}`);
}

export interface BreakdownQuery extends Omit<RequestQuery, 'limit'> {
  groupBy: BreakdownDimension;
  limit?: number;
  compare?: boolean;
}

export function getBreakdown(q: BreakdownQuery): Promise<BreakdownResponse> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
    groupBy: q.groupBy,
  });
  if (q.limit != null) params.set('limit', String(q.limit));
  if (q.compare) params.set('compare', '1');
  appendRequestFilters(params, q);
  return request<BreakdownResponse>('GET', `/api/stats/breakdown?${params.toString()}`);
}

export function getErrorSummary(q: { from: Date; to: Date }): Promise<ErrorSummary> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
  });
  return request<ErrorSummary>('GET', `/api/stats/errors?${params.toString()}`);
}

export function getAlerts(): Promise<Alert[]> {
  return request<Alert[] | null>('GET', '/api/alerts').then((alerts) => alerts ?? []);
}

export function getRequest(id: string): Promise<RequestRow> {
  return request<RequestRow>('GET', `/api/requests/${encodeURIComponent(id)}`);
}

export function getProviderUsage(q: { from: Date; to: Date; refresh?: boolean }): Promise<ProviderUsageResponse> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
  });
  if (q.refresh) params.set('refresh', '1');
  return request<ProviderUsageResponse>('GET', `/api/provider-usage?${params.toString()}`).then((r) => ({
    ...r,
    providers: (r.providers ?? []).map((p) => ({ ...p, accounts: p.accounts ?? [] })),
  }));
}

export function listGatewayKeys(): Promise<GatewayKey[]> {
  return request<GatewayKey[] | null>('GET', '/api/gateway-keys').then((keys) => keys ?? []);
}

export function createGatewayKey(input: {
  name: string;
  enabled?: boolean;
}): Promise<GatewayKeySecret> {
  return request<GatewayKeySecret>('POST', '/api/gateway-keys', input);
}

export function updateGatewayKey(
  id: string,
  input: { enabled?: boolean; name?: string },
): Promise<void> {
  return request<void>('PUT', `/api/gateway-keys/${encodeURIComponent(id)}`, input);
}

export function rotateGatewayKey(id: string): Promise<GatewayKeySecret> {
  return request<GatewayKeySecret>(
    'POST',
    `/api/gateway-keys/${encodeURIComponent(id)}/rotate`,
  );
}

export function deleteGatewayKey(id: string): Promise<void> {
  return request<void>('DELETE', `/api/gateway-keys/${encodeURIComponent(id)}`);
}

export function getGatewayKeyUsage(q: { from: Date; to: Date }): Promise<GatewayKeyUsageResponse> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
  });
  return request<GatewayKeyUsageResponse>('GET', `/api/gateway-key-usage?${params.toString()}`).then(
    (r) => ({
      ...r,
      totals: r.totals ?? {
        requests: 0,
        errors: 0,
        inputTokens: 0,
        outputTokens: 0,
        cachedTokens: 0,
      },
      keys: r.keys ?? [],
    }),
  );
}

export function listCaptureRules(): Promise<CaptureRule[]> {
  return request<CaptureRule[] | null>('GET', '/api/captures').then((rules) => rules ?? []);
}

export function createCaptureRule(input: {
  route?: string;
  node?: string;
  provider?: string;
  clientModel?: string;
  reason: string;
  limit: number;
  ttlSeconds: number;
}): Promise<CaptureRule> {
  return request<CaptureRule>('POST', '/api/captures', input);
}

export function deleteCaptureRule(id: string): Promise<void> {
  return request<void>('DELETE', `/api/captures/${encodeURIComponent(id)}`);
}

/** Clear the in-memory gateway-key auth failure notifications. */
export function clearAuthFailures(): Promise<void> {
  return request<void>('DELETE', '/api/auth-failures');
}

export function changePassword(oldPassword: string, newPassword: string): Promise<void> {
  return request<void>('PUT', '/api/admin/password', { oldPassword, newPassword });
}

/** Per-client subagent marker coverage; observation only, never a routing input. */
export function getSubagentHealth(q: { from: Date; to: Date }): Promise<SubagentHealthRow[]> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
  });
  return request<SubagentHealthRow[] | null>('GET', `/api/subagent/health?${params.toString()}`).then(
    (rows) => rows ?? [],
  );
}

export interface ConversationsQuery extends Omit<RequestQuery, 'limit'> {
  sort?: ConversationSort;
  limit?: number;
  offset?: number;
}

export function getConversations(q: ConversationsQuery): Promise<ConversationListResult> {
  const params = new URLSearchParams({
    from: q.from.toISOString(),
    to: q.to.toISOString(),
  });
  if (q.sort) params.set('sort', q.sort);
  if (q.limit != null) params.set('limit', String(q.limit));
  if (q.offset != null && q.offset > 0) params.set('offset', String(q.offset));
  appendRequestFilters(params, q);
  return request<ConversationListResult>('GET', `/api/stats/conversations?${params.toString()}`).then((res) => ({
    conversations: res?.conversations ?? [],
    ungroupedCount: res?.ungroupedCount ?? 0,
  }));
}

/** One conversation's tool chain: attributed calls, completeness and evidence. */
export function getToolCalls(conversationId: string, limit?: number | 'timeline'): Promise<ToolCallsResponse> {
  const params = new URLSearchParams({ conversation: conversationId });
  if (limit === 'timeline') {
    params.set('view', 'timeline');
    return request<ToolCallsResponse & ToolIndex>('GET', `/api/stats/tool-calls?${params}`).then((res) => ({
      ...res, calls: res.calls ?? [], timeline: res.density ? res : undefined,
    }));
  }
  if (limit != null) params.set('limit', String(limit));
  return request<ToolCallsResponse>('GET', `/api/stats/tool-calls?${params.toString()}`).then((res) => ({
    calls: res?.calls ?? [],
    truncatedCalls: res?.truncatedCalls ?? false,
    completeness: res?.completeness,
    evidence: res?.evidence,
  }));
}

export function getToolPayloads(conversation: string, ids: string[]) {
  return request<ToolCall[]>('POST', '/api/stats/tool-calls/lookup', { conversation, ids });
}

export function searchToolCalls(conversation: string, query: string) {
  return request<string[]>('POST', '/api/stats/tool-calls/lookup', { conversation, query });
}

export function getConversationDetail(
  id: string,
  window?: { from?: Date; to?: Date; turnOffset?: number; turnLimit?: number },
): Promise<ConversationDetail> {
  const params = new URLSearchParams();
  if (window?.from) params.set('from', window.from.toISOString());
  if (window?.to) params.set('to', window.to.toISOString());
  if (window?.turnOffset) params.set('turnOffset', String(window.turnOffset));
  if (window?.turnLimit) params.set('turnLimit', String(window.turnLimit));
  const qs = params.toString();
  const path = `/api/stats/conversations/${encodeURIComponent(id)}${qs ? `?${qs}` : ''}`;
  return request<ConversationDetail>('GET', path).then((detail) => ({
    ...detail,
    turnsList: detail?.turnsList ?? [],
  }));
}
