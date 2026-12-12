import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import {
  Button,
  Card,
  Descriptions,
  Drawer,
  Dropdown,
  Layout,
  Menu,
  Space,
  Switch,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  ApiOutlined,
  BarChartOutlined,
  BranchesOutlined,
  CloudServerOutlined,
  DatabaseOutlined,
  DesktopOutlined,
  GatewayOutlined,
  GlobalOutlined,
  KeyOutlined,
  LogoutOutlined,
  MenuOutlined,
  MoonOutlined,
  PartitionOutlined,
  SettingOutlined,
  SunOutlined,
} from '@ant-design/icons';
import { clearAuthFailures, createCaptureRule, deleteCaptureRule, getAttempts, getConfig, getEntrypointHealth, getHealth, getRequest, getRequests, getRouteHealth, listCaptureRules, logout, UnauthorizedError, type AttemptQuery, type RequestQuery } from './api/client';
import type { AttemptRow, AuthFailureSnapshot, CaptureRule, CaptureScope, ConfigResponse, EdgeMetrics, EntrypointHealth, GraphMetrics, Health, NodeMetrics, RequestRow, RouteHealth } from './api/types';
import type { SnapshotMessage } from './api/events';
import { authFailureNotifications, sameAuthFailures } from './notifications';
import { Login } from './pages/Login';
import { EntrypointsPage } from './pages/Entrypoints';
import { GatewayKeysPage } from './pages/GatewayKeys';
import { ProvidersPage } from './pages/Providers';
import { NodesPage } from './pages/Nodes';
import { RequestsPage, gatewayKeyLabel, statusLabel } from './pages/Requests';
import { RoutesPage } from './pages/Routes';
import { SettingsPage } from './pages/Settings';
import { Edit } from './pages/Edit';
import { RequestDetailDrawer } from './components/RequestDetail';
import { VersionFooter } from './components/VersionFooter';
import { OverviewToolbar } from './components/OverviewToolbar';
import { useIsMobile } from './components/useIsMobile';
import { Topology, type Selection } from './pages/Topology';
import { UsagePage } from './pages/Usage';
import { splitEdgeId, splitId } from './pages/selection';
import { edgeParams, entityParams } from './pages/entityParams';
import { nodeRouteHealth } from './pages/routeHealth';
import { configLabels, entityLabel, graphLabel, type ConfigLabels } from './labels';
import { useLiveGraph } from './useLiveGraph';
import { useTheme, type ThemeMode } from './theme';
import { LANGUAGES, translate, useI18n, type Lang } from './i18n';
import { NAV_LABELS, NAV_ORDER, type Page } from './nav';
import { loadAnimationEnabled, saveAnimationEnabled } from './animation';
import { formatCount } from './format';
import { captureScopeOf, capturingEntities, exactScopeRules } from './captureScope';
import { formatDateTime, formatDurationMs, formatTokenRate } from './time';
import { deadTitle, formatStatusCounts } from './graph/deadTitle';

const { Header, Content } = Layout;

const NAV_ICONS: Record<Page, ReactNode> = {
  topology: <PartitionOutlined />,
  usage: <BarChartOutlined />,
  providers: <CloudServerOutlined />,
  nodes: <ApiOutlined />,
  routes: <BranchesOutlined />,
  entrypoints: <GatewayOutlined />,
  'gateway-keys': <KeyOutlined />,
  requests: <DatabaseOutlined />,
  settings: <SettingOutlined />,
};

const NAV_ITEMS = NAV_ORDER.map((key) => ({ key, icon: NAV_ICONS[key], label: NAV_LABELS[key] }));

const THEME_ITEMS = [
  { key: 'system' as const, icon: <DesktopOutlined />, label: '跟随系统' },
  { key: 'light' as const, icon: <SunOutlined />, label: '浅色' },
  { key: 'dark' as const, icon: <MoonOutlined />, label: '深色' },
];

function themeIcon(mode: ThemeMode) {
  if (mode === 'light') return <SunOutlined />;
  if (mode === 'dark') return <MoonOutlined />;
  return <DesktopOutlined />;
}

type Mode = 'monitor' | 'edit';
type Session = 'unknown' | 'yes' | 'no';

const RANGES = [
  { label: '1m', value: '1m', ms: 60_000 },
  { label: '5m', value: '5m', ms: 5 * 60_000 },
  { label: '15m', value: '15m', ms: 15 * 60_000 },
  { label: '30m', value: '30m', ms: 30 * 60_000 },
  { label: '1h', value: '1h', ms: 60 * 60_000 },
  { label: '6h', value: '6h', ms: 6 * 60 * 60_000 },
  { label: '12h', value: '12h', ms: 12 * 60 * 60_000 },
  { label: '24h', value: '24h', ms: 24 * 60 * 60_000 },
];

function rate(m?: { requests: number; errors: number }): string {
  if (!m || m.requests === 0) return '—';
  return `${((m.errors / m.requests) * 100).toFixed(1)}%`;
}

const SESSION_LIMIT = 100;

export function sessionQuery(id: string, from: Date, to: Date, errorsOnly: boolean): RequestQuery {
  const [kind, entityId] = splitId(id);
  const query: RequestQuery = { from, to, limit: SESSION_LIMIT, errorsOnly };
  if (kind === 'node') query.node = entityId;
  else if (kind === 'route') query.route = entityId;
  else if (kind === 'provider') query.provider = entityId;
  else if (kind === 'entrypoint') query.entrypoint = entityId;
  return query;
}

function useNodeSessions(id: string, since: string, rangeMs: number, errorsOnly: boolean, refreshKey: number) {
  const [rows, setRows] = useState<RequestRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let active = true;
    const to = new Date();
    const from = since ? new Date(since) : new Date(to.getTime() - rangeMs);
    setLoading(true);
    setFailed(false);
    void getRequests(sessionQuery(id, from, to, errorsOnly))
      .then((list) => {
        if (active) setRows(list);
      })
      .catch(() => {
        if (active) setFailed(true);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [id, since, rangeMs, errorsOnly, refreshKey]);

  return { rows, loading, failed };
}

/**
 * The attempts filter for one graph id. An attempt carries no client model, so
 * the admin API cannot filter attempts by entrypoint; an entrypoint panel shows
 * no discarded attempts instead of every attempt in the window.
 */
function attemptQuery(id: string, from: Date, to: Date): AttemptQuery | null {
  const [kind, entityId] = splitId(id);
  const query: AttemptQuery = { from, to, limit: SESSION_LIMIT };
  if (kind === 'node') query.node = entityId;
  else if (kind === 'route') query.route = entityId;
  else if (kind === 'provider') query.provider = entityId;
  else return null;
  return query;
}

function useNodeAttempts(id: string, since: string, rangeMs: number, refreshKey: number) {
  const [rows, setRows] = useState<AttemptRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const to = new Date();
    const from = since ? new Date(since) : new Date(to.getTime() - rangeMs);
    const query = attemptQuery(id, from, to);
    if (!query) {
      setRows([]);
      setLoading(false);
      setFailed(false);
      return;
    }
    let active = true;
    setLoading(true);
    setFailed(false);
    void getAttempts(query)
      .then((list) => {
        if (active) setRows(list);
      })
      .catch(() => {
        if (active) setFailed(true);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [id, since, rangeMs, refreshKey]);

  return { rows, loading, failed };
}

/** One row of the node panel's activity list: a request or a discarded attempt. */
export type NodeActivity =
  | { kind: 'request'; ts: string; request: RequestRow }
  | { kind: 'attempt'; ts: string; attempt: AttemptRow };

/**
 * Merge the request list with the discarded attempts newest first. An attempt
 * keeps its parent's timestamp, so the parent is listed before its attempts.
 */
export function mergeNodeActivity(requests: RequestRow[], attempts: AttemptRow[]): NodeActivity[] {
  const merged: NodeActivity[] = [
    ...requests.map((row) => ({ kind: 'request' as const, ts: row.ts, request: row })),
    ...attempts.map((row) => ({ kind: 'attempt' as const, ts: row.ts, attempt: row })),
  ];
  return merged.sort((a, b) => {
    const byTime = (Date.parse(b.ts) || 0) - (Date.parse(a.ts) || 0);
    if (byTime !== 0) return byTime;
    return a.kind === b.kind ? 0 : a.kind === 'request' ? -1 : 1;
  });
}

/** `429×2, 503×1` in numeric order; an empty input gives an empty string. */
/**
 * One discarded upstream attempt: the response asked for a retry, so the client
 * never saw it. It opens the parent request's detail, which owns the row.
 */
export function AttemptCard({ row, onOpen }: { row: AttemptRow; onOpen?: (row: AttemptRow) => void }) {
  const failed = row.status === 0 || row.status >= 400 || !!row.error;

  return (
    <Card
      size="small"
      hoverable={!!onOpen}
      onClick={onOpen ? () => onOpen(row) : undefined}
      style={{
        cursor: onOpen ? 'pointer' : undefined,
        borderInlineStart: '3px dashed #d97706',
      }}
      styles={{ body: { padding: '8px 10px' } }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 4 }}>
        <Tag color="orange" style={{ marginInlineEnd: 0 }}>
          {translate('重试尝试')}
        </Tag>
        <Tag
          color={failed ? 'red' : row.status >= 300 ? 'orange' : 'green'}
          style={{ marginInlineEnd: 0 }}
        >
          {row.status === 0 ? translate('连接失败') : row.status}
        </Tag>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          {formatDateTime(row.ts)}
        </Typography.Text>
        <Typography.Text type="secondary" style={{ fontSize: 11, marginInlineStart: 'auto' }}>
          {formatDurationMs(row.durationMs)}
        </Typography.Text>
      </div>
      <Typography.Text
        type="secondary"
        style={{ display: 'block', fontSize: 11, wordBreak: 'break-all' }}
      >
        {translate('上游尝试')} #{row.attempt + 1} ·{' '}
        {row.route ? row.routeName || row.route : 'unrouted'} ·{' '}
        {row.providerName || row.provider}
        {row.node ? `/${row.nodeName || row.node}` : ''}
      </Typography.Text>
      {row.error ? (
        <Typography.Text
          type="danger"
          style={{ display: 'block', fontSize: 12, marginTop: 4, wordBreak: 'break-word' }}
        >
          {row.error}
        </Typography.Text>
      ) : null}
    </Card>
  );
}

export function SessionCard({ row, onOpen }: { row: RequestRow; onOpen?: (row: RequestRow) => void }) {
  const failed = row.status === 0 || row.status >= 400 || !!row.error;
  const model =
    row.clientModel && row.model && row.clientModel !== row.model
      ? `${row.clientModel} → ${row.model}`
      : row.clientModel || row.model || row.requestId;
  const keyLabel = gatewayKeyLabel(row);

  return (
    <Card
      size="small"
      hoverable={!!onOpen}
      onClick={onOpen ? () => onOpen(row) : undefined}
      style={{
        cursor: onOpen ? 'pointer' : undefined,
        ...(failed ? { borderInlineStart: '3px solid #dc2626' } : {}),
      }}
      styles={{ body: { padding: '8px 10px' } }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 4 }}>
        <Tag
          color={failed ? 'red' : row.status >= 300 ? 'orange' : 'green'}
          style={{ marginInlineEnd: 0 }}
        >
          {statusLabel(row)}
        </Tag>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          {formatDateTime(row.ts)}
        </Typography.Text>
        <Typography.Text type="secondary" style={{ fontSize: 11, marginInlineStart: 'auto' }}>
          {formatDurationMs(row.durationMs)}
        </Typography.Text>
      </div>
      <Typography.Text strong style={{ display: 'block', fontSize: 12, wordBreak: 'break-all' }}>
        {model}
      </Typography.Text>
      <Typography.Text
        type="secondary"
        style={{ display: 'block', fontSize: 11, marginTop: 2, wordBreak: 'break-all' }}
      >
        {row.route ? row.routeName || row.route : 'unrouted'} ·{' '}
        {row.providerName || row.provider}
        {row.node ? `/${row.nodeName || row.node}` : ''} · {formatCount(row.inputTokens)}/
        {formatCount(row.outputTokens)} tok
        {row.effort && row.effort !== 'none' ? ` · effort ${row.effort}` : ''}
        {keyLabel ? ` · ${keyLabel}` : ''}
      </Typography.Text>
      {row.error ? (
        <Typography.Text
          type="danger"
          style={{ display: 'block', fontSize: 12, marginTop: 4, wordBreak: 'break-word' }}
        >
          {row.error}
        </Typography.Text>
      ) : null}
    </Card>
  );
}

export function NodePanel({
  config,
  id,
  label,
  metrics,
  since = '',
  rangeMs,
  dead = false,
  deadRoutes = [],
  captureRules,
  onCaptureRulesChange,
}: {
  config: ConfigResponse;
  id: string;
  /** Display label from the loaded config; the graph id is the fallback. */
  label?: string;
  metrics?: NodeMetrics;
  since?: string;
  rangeMs: number;
  dead?: boolean;
  deadRoutes?: readonly string[];
  /** Active capture rules from the overview; the panel loads its own until the overview has been seeded. */
  captureRules?: CaptureRule[];
  onCaptureRulesChange?: (rules: CaptureRule[]) => void;
}) {
  const [errorsOnly, setErrorsOnly] = useState(false);
  const [detail, setDetail] = useState<RequestRow | null>(null);
  const [localRules, setLocalRules] = useState<CaptureRule[]>([]);
  const [loadedFor, setLoadedFor] = useState<string>();
  const [captureBusy, setCaptureBusy] = useState(false);
  const scope = captureScopeOf(id);
  // Once the panel has loaded for this id, its own (or toggle-refreshed) list
  // is authoritative: a passed list may be the overview's unloaded `[]`, which
  // must not shadow the server's rules and read the switch off wrongly.
  const rules = loadedFor === id ? localRules : (captureRules ?? localRules);

  // The toggle reads the server's rule list for the selected entity; a rule
  // that expired on its own flips back off the next time the panel loads. The
  // loaded rules are also reported back so the overview badges follow.
  useEffect(() => {
    if (!scope) return;
    let active = true;
    setLocalRules([]);
    setLoadedFor(undefined);
    void listCaptureRules()
      .then((next) => {
        if (!active) return;
        setLocalRules(next);
        setLoadedFor(id);
        onCaptureRulesChange?.(next);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  const params = entityParams(config, id);
  const { rows, loading, failed } = useNodeSessions(
    id,
    since,
    rangeMs,
    errorsOnly,
    metrics?.requests ?? 0,
  );
  const {
    rows: attempts,
    loading: attemptsLoading,
    failed: attemptsFailed,
  } = useNodeAttempts(id, since, rangeMs, metrics?.attempts ?? 0);
  const activity = useMemo(() => mergeNodeActivity(rows, attempts), [rows, attempts]);
  const attemptStatuses = formatStatusCounts(metrics?.attemptStatus);

  // Selecting another graph node must not keep the previous node's open detail.
  useEffect(() => {
    setDetail(null);
  }, [id]);

  const toggleCapture = async (on: boolean) => {
    if (!scope) return;
    setCaptureBusy(true);
    let failure: unknown;
    try {
      if (on) {
        await createCaptureRule({ [scope.kind]: scope.id, reason: 'panel:quick', limit: 200, ttlSeconds: 300 });
        message.success(translate('捕获已开启'));
      } else {
        // Delete every exact rule before giving up: a rule that expired between
        // the panel load and this click must not wedge the already-deleted ids
        // in a stale list and block the remaining deletes on retry.
        const settled = await Promise.allSettled(
          exactScopeRules(rules, scope.kind, scope.id).map((rule) => deleteCaptureRule(rule.id)),
        );
        const failed = settled.find((r) => r.status === 'rejected');
        if (failed?.status === 'rejected') failure = failed.reason;
      }
    } catch (err) {
      failure = err;
    }
    try {
      const next = await listCaptureRules();
      setLocalRules(next);
      setLoadedFor(id);
      onCaptureRulesChange?.(next);
    } catch (err) {
      failure ??= err;
    } finally {
      setCaptureBusy(false);
    }
    if (failure !== undefined) {
      message.error(failure instanceof Error ? failure.message : String(failure));
    }
  };

  // A discarded attempt has no row of its own: its detail is the parent request.
  const openAttempt = (row: AttemptRow) => {
    void getRequest(row.requestId)
      .then((request) => setDetail(request))
      .catch(() => undefined);
  };

  return (
    <div>
      <Typography.Title level={5} style={{ marginTop: 0 }}>
        {label || id}
        {dead ? (
          <ApiOutlined
            aria-label="dead"
            title={deadTitle(metrics)}
            style={{ color: 'var(--gw-text-muted)', marginInlineStart: 8, fontSize: 16 }}
          />
        ) : null}
      </Typography.Title>
      {params.length > 0 ? (
        <>
          <Typography.Text strong style={{ display: 'block', marginBottom: 8 }}>
            {translate('参数')}
          </Typography.Text>
          <Descriptions size="small" column={1} bordered style={{ marginBottom: 16 }}>
            {params.map((row) => (
              <Descriptions.Item key={row.label} label={row.label}>
                {row.value}
              </Descriptions.Item>
            ))}
          </Descriptions>
        </>
      ) : null}
      <Descriptions size="small" column={1} bordered>
        <Descriptions.Item label={translate('会话')}>{formatCount(metrics?.requests ?? 0)}</Descriptions.Item>
        {deadRoutes.length > 0 ? (
          <Descriptions.Item label={translate('dead 路由')}>{deadRoutes.join(', ')}</Descriptions.Item>
        ) : null}
        {metrics && metrics.errors > 0 ? (
          <Descriptions.Item label={translate('错误率')}>
            <span style={{ color: '#dc2626' }}>{rate(metrics)}</span>
          </Descriptions.Item>
        ) : null}
        {(metrics?.attempts ?? 0) > 0 ? (
          <Descriptions.Item label={translate('重试尝试')}>
            {attemptStatuses
              ? translate('{count} 次（{statuses}）', {
                  count: formatCount(metrics!.attempts),
                  statuses: attemptStatuses,
                })
              : translate('{count} 次', { count: formatCount(metrics!.attempts) })}
          </Descriptions.Item>
        ) : null}
        {(metrics?.retriedRequests ?? 0) > 0 ? (
          <Descriptions.Item label={translate('重试请求')}>
            {formatCount(metrics!.retriedRequests)}
          </Descriptions.Item>
        ) : null}
        <Descriptions.Item label="P50 / P95">
          {formatDurationMs(metrics?.p50Ms)} / {formatDurationMs(metrics?.p95Ms)}
        </Descriptions.Item>
        {id.startsWith('node:') && (metrics?.outputTokensPerSecond ?? 0) > 0 ? (
          <Descriptions.Item label={translate('输出速度')}>
            {formatTokenRate(metrics!.outputTokensPerSecond)}
          </Descriptions.Item>
        ) : null}
        <Descriptions.Item label="tokens">
          {translate('入 {input} · 出 {output} · 缓存 {cached}', {
            input: formatCount(metrics?.inputTokens ?? 0),
            output: formatCount(metrics?.outputTokens ?? 0),
            cached: formatCount(metrics?.cachedTokens ?? 0),
          })}
        </Descriptions.Item>
      </Descriptions>

      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 8,
          marginTop: 16,
          marginBottom: 8,
        }}
      >
        <Typography.Text strong>{translate('最近会话')}</Typography.Text>
        <Space size={8}>
          {scope ? (
            <Space size={6}>
              <Typography.Text>{translate('捕获')}</Typography.Text>
              <Switch
                size="small"
                checked={exactScopeRules(rules, scope.kind, scope.id).length > 0}
                loading={captureBusy}
                aria-label={translate('捕获')}
                title={translate('捕获')}
                onChange={(on) => void toggleCapture(on)}
              />
            </Space>
          ) : null}
          <Button
            size="small"
            type={errorsOnly ? 'primary' : 'default'}
            aria-pressed={errorsOnly}
            onClick={() => setErrorsOnly((value) => !value)}
          >
            {translate('仅错误')}
          </Button>
        </Space>
      </div>
      {activity.length === 0 ? (
        failed || attemptsFailed ? (
          <Typography.Text type="secondary">{translate('加载失败')}</Typography.Text>
        ) : (
          <Typography.Text type="secondary">
            {loading || attemptsLoading
              ? translate('加载中…')
              : errorsOnly
                ? translate('最近窗口内没有错误')
                : translate('没有会话')}
          </Typography.Text>
        )
      ) : (
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          {activity.map((item) =>
            item.kind === 'request' ? (
              <SessionCard key={`request:${item.request.requestId}`} row={item.request} onOpen={setDetail} />
            ) : (
              <AttemptCard
                key={`attempt:${item.attempt.requestId}:${item.attempt.attempt}`}
                row={item.attempt}
                onOpen={openAttempt}
              />
            ),
          )}
        </Space>
      )}
      <RequestDetailDrawer request={detail} onClose={() => setDetail(null)} />
    </div>
  );
}

export function EdgePanel({
  id,
  metrics,
  labels,
  config,
  entrypointHealth = [],
}: {
  id: string;
  metrics?: EdgeMetrics;
  labels?: ConfigLabels;
  config?: ConfigResponse;
  entrypointHealth?: readonly EntrypointHealth[];
}) {
  const { source, target } = splitEdgeId(id);
  const parts = target ? [source, target] : [source];
  const params = config ? edgeParams(config, id, entrypointHealth) : [];
  return (
    <div>
      <Typography.Title level={5} style={{ marginTop: 0 }}>
        {translate('连线')}
      </Typography.Title>
      {params.length > 0 ? (
        <>
          <Typography.Text strong style={{ display: 'block', marginBottom: 8 }}>
            {translate('参数')}
          </Typography.Text>
          <Descriptions size="small" column={1} bordered style={{ marginBottom: 16 }}>
            {params.map((row) => (
              <Descriptions.Item key={row.label} label={row.label}>
                {row.value}
              </Descriptions.Item>
            ))}
          </Descriptions>
        </>
      ) : null}
      <Descriptions size="small" column={1} bordered>
        <Descriptions.Item label={translate('路径')}>
          {parts.map((part) => (labels ? graphLabel(part, labels) : part)).join(' → ')}
        </Descriptions.Item>
        <Descriptions.Item label={translate('会话')}>{formatCount(metrics?.requests ?? 0)}</Descriptions.Item>
        {metrics && metrics.errors > 0 ? (
          <Descriptions.Item label={translate('错误')}>
            <span style={{ color: '#dc2626' }}>{formatCount(metrics.errors)}（{rate(metrics)}）</span>
          </Descriptions.Item>
        ) : null}
        {metrics && (metrics.attempts ?? 0) > 0 ? (
          <Descriptions.Item label={translate('重试尝试')}>
            {formatCount(metrics.attempts)} · {translate('重试请求')} {formatCount(metrics.retriedRequests ?? 0)}
          </Descriptions.Item>
        ) : null}
      </Descriptions>
    </div>
  );
}

export function Sidebar({
  page,
  onPage,
  themeMode,
  onThemeMode,
  onLogout,
  health,
}: {
  page: Page;
  onPage: (page: Page) => void;
  themeMode: ThemeMode;
  onThemeMode: (mode: ThemeMode) => void;
  onLogout: () => void;
  health: Health | null;
}) {
  const { t, lang, setLang } = useI18n();
  const themeLabel = t(THEME_ITEMS.find((item) => item.key === themeMode)?.label ?? '跟随系统');
  const themeItems = THEME_ITEMS.map((item) => ({ ...item, label: t(item.label) }));
  const navItems = NAV_ITEMS.map((item) => ({ ...item, label: t(item.label) }));
  const languageLabel = LANGUAGES.find((item) => item.id === lang)?.label ?? 'English';
  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <div style={{ flex: 1, minHeight: 0, overflowY: 'auto' }}>
        <Menu
          mode="inline"
          selectedKeys={[page]}
          style={{ borderInlineEnd: 'none', background: 'transparent' }}
          onClick={(e) => onPage(e.key as Page)}
          items={navItems}
        />
      </div>
      <div style={{ borderTop: '1px solid var(--gw-border)', padding: 12 }}>
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Dropdown
            trigger={['click']}
            placement="topLeft"
            menu={{ items: themeItems, selectable: true, selectedKeys: [themeMode], onClick: ({ key }) => onThemeMode(key as ThemeMode) }}
          >
            <Button block icon={themeIcon(themeMode)} style={{ justifyContent: 'center' }}>
              {themeLabel}
            </Button>
          </Dropdown>
          <Dropdown
            trigger={['click']}
            placement="topLeft"
            menu={{
              items: LANGUAGES.map((item) => ({ key: item.id, label: item.label })),
              selectable: true,
              selectedKeys: [lang],
              onClick: ({ key }) => setLang(key as Lang),
            }}
          >
            <Button block icon={<GlobalOutlined />} style={{ justifyContent: 'center' }}>
              {languageLabel}
            </Button>
          </Dropdown>
          <Button block icon={<LogoutOutlined />} onClick={onLogout} style={{ justifyContent: 'center' }}>
            {t('退出')}
          </Button>
          <VersionFooter health={health} />
        </Space>
      </div>
    </div>
  );
}

export default function App() {
  const [session, setSession] = useState<Session>('unknown');
  const [config, setConfig] = useState<ConfigResponse | null>(null);
  const [health, setHealth] = useState<Health | null>(null);
  const [metrics, setMetrics] = useState<GraphMetrics | null>(null);
  const [authFailures, setAuthFailures] = useState<AuthFailureSnapshot | null>(null);
  const notifications = useMemo(() => authFailureNotifications(authFailures), [authFailures]);
  const [mode, setMode] = useState<Mode>('monitor');
  const [range, setRange] = useState('1h');
  const [animate, setAnimateState] = useState(loadAnimationEnabled);
  const setAnimate = useCallback((next: boolean) => {
    saveAnimationEnabled(next);
    setAnimateState(next);
  }, []);
  const { mode: themeMode, setMode: setThemeMode } = useTheme();
  const { t } = useI18n();
  const isMobile = useIsMobile();
  const [navOpen, setNavOpen] = useState(false);
  const [page, setPage] = useState<Page>('topology');
  const [selection, setSelection] = useState<Selection>(null);
  const [stale, setStale] = useState(false);
  const [updatedAt, setUpdatedAt] = useState<string>('');
  const [since, setSince] = useState<string>('');
  const [resetKey, setResetKey] = useState(0);
  const [sessionKey, setSessionKey] = useState(0);
  const [routeHealth, setRouteHealth] = useState<RouteHealth[]>([]);
  const [entrypointHealth, setEntrypointHealth] = useState<EntrypointHealth[]>([]);
  // Undefined until the first seeded load: an empty list would shadow the
  // panel's own load in the monitor path and show the switch off wrongly.
  const [captureRules, setCaptureRules] = useState<CaptureRule[] | undefined>(undefined);
  const [captureScopes, setCaptureScopes] = useState<CaptureScope[]>([]);
  const capturedEntities = useMemo(() => capturingEntities(captureScopes), [captureScopes]);
  const rangeMs = RANGES.find((item) => item.value === range)?.ms ?? 60 * 60_000;
  const nodeHealth = useMemo(() => nodeRouteHealth(routeHealth), [routeHealth]);
  const labels = useMemo(() => (config ? configLabels(config) : null), [config]);
  // Panels are keyed by graph id; the title and the dead-route list are display
  // labels from the loaded config, with the raw id as the fallback.
  const panelLabel = (id: string) => (labels ? graphLabel(id, labels) : id);
  const deadRouteLabels = (id: string) => {
    if (!id.startsWith('node:')) return undefined;
    const routeIds = nodeHealth.partial.get(id.slice('node:'.length));
    if (!routeIds) return undefined;
    return routeIds.map((routeId) => (labels ? entityLabel(routeId, labels.routes) : routeId));
  };
  // The parameter block reads the config, and monitor mode only renders the
  // topology (and therefore a selection) once the config has loaded.
  const renderNodePanel = (id: string) =>
    config ? (
      <NodePanel
        config={config}
        id={id}
        label={panelLabel(id)}
        metrics={metrics?.nodes[id]}
        since={since}
        rangeMs={rangeMs}
        dead={id.startsWith('node:') && nodeHealth.dead.has(id.slice('node:'.length))}
        deadRoutes={deadRouteLabels(id)}
        captureRules={captureRules}
        onCaptureRulesChange={(next) => {
          setCaptureRules(next);
          setCaptureScopes(
            next
              .filter((r) => !r.clientModel)
              .filter((r) => [r.route, r.node, r.provider].filter(Boolean).length === 1)
              .map((r) => ({ route: r.route, node: r.node, provider: r.provider, used: r.used, limit: r.limit })),
          );
        }}
      />
    ) : null;

  const loadConfig = useCallback(async () => {
    try {
      const cfg = await getConfig();
      setConfig(cfg);
      setSession('yes');
    } catch (err) {
      if (err instanceof UnauthorizedError) {
        setSession('no');
      } else {
        message.error(err instanceof Error ? err.message : t('加载配置失败'));
      }
    }
  }, []);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  useEffect(() => {
    let cancelled = false;
    void getHealth()
      .then((next) => {
        if (!cancelled) setHealth(next);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);

  const handleLogout = useCallback(async () => {
    await logout().catch(() => undefined);
    setSession('no');
    setConfig(null);
    setMetrics(null);
    setCaptureScopes([]);
    setCaptureRules(undefined);
    setAuthFailures(null);
    setSince('');
    setUpdatedAt('');
    setStale(false);
    setSessionKey((key) => key + 1);
  }, []);

  useEffect(() => {
    if (session !== 'yes') setNavOpen(false);
  }, [session]);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const locked = session === 'yes' && page === 'topology';
    document.body.classList.toggle('gw-viewport-locked', locked);
    return () => document.body.classList.remove('gw-viewport-locked');
  }, [session, page]);

  const handleSnapshot = useCallback((msg: SnapshotMessage) => {
    const nextFailures = msg.authFailures;
    if (nextFailures) {
      setAuthFailures((prev) => (sameAuthFailures(prev, nextFailures) ? prev : nextFailures));
    }
    // The bell stays live in edit mode, but the paused monitor must not keep
    // re-rendering the editor with graph state.
    if (mode === 'edit') return;
    setMetrics(msg.metrics);
    setSince(msg.since);
    setUpdatedAt(formatDateTime(msg.to));
    setStale(false);
    if (msg.health) setRouteHealth(msg.health);
    // The server omits entrypointHealth when the build has none, so an absent
    // field keeps the previous rows instead of clearing them.
    if (msg.entrypointHealth) setEntrypointHealth(msg.entrypointHealth);
    // The server omits captures when no exact-scope rule is active, so an
    // absent field clears the badges instead of keeping stale ones.
    setCaptureScopes(msg.captures ?? []);
  }, [mode]);

  const handleStatus = useCallback((connected: boolean) => {
    setStale(!connected);
  }, []);

  const handleAuthError = useCallback(() => {
    setSession('no');
    setMetrics(null);
    setCaptureScopes([]);
    setCaptureRules(undefined);
    setAuthFailures(null);
    setSince('');
    setUpdatedAt('');
    setStale(false);
    setSessionKey((key) => key + 1);
  }, []);

  const handleReset = useCallback(() => {
    setMetrics({ nodes: {}, edges: {}, errors: [] });
    setCaptureScopes([]);
    setAuthFailures(null);
    setSince('');
    setUpdatedAt('');
    setResetKey((key) => key + 1);
  }, []);

  const handleClearNotifications = useCallback(async () => {
    try {
      await clearAuthFailures();
      setAuthFailures({ recent: [] });
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('清除通知失败'));
    }
  }, []);

  useLiveGraph({
    enabled: session === 'yes' && page === 'topology',
    range,
    resetKey,
    sessionKey,
    onSnapshot: handleSnapshot,
    onStatus: handleStatus,
    onAuthError: handleAuthError,
  });

  useEffect(() => {
    // Monitor mode receives route health with every 1s WebSocket snapshot.
    // Edit mode has no live graph, so keep a slower fallback poll.
    if (session !== 'yes' || page !== 'topology' || mode !== 'edit') return;
    let cancelled = false;
    const load = () => {
      getRouteHealth()
        .then((rows) => {
          if (!cancelled) setRouteHealth(rows);
        })
        .catch(() => {
          if (!cancelled) setRouteHealth([]);
        });
      getEntrypointHealth()
        .then((rows) => {
          if (!cancelled) setEntrypointHealth(rows);
        })
        .catch(() => {
          if (!cancelled) setEntrypointHealth([]);
        });
    };
    load();
    const timer = window.setInterval(load, 5_000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [session, page, mode, config]);

  useEffect(() => {
    if (mode === 'edit') {
      setMetrics(null);
      setSelection(null);
    }
  }, [mode]);

  if (session === 'unknown') {
    return <div style={{ padding: 48 }}>{t('加载中…')}</div>;
  }
  if (session === 'no') {
    return (
      <Login
        onSuccess={() => {
          void loadConfig();
        }}
      />
    );
  }

  return (
    <Layout className="gw-shell" style={{ background: 'var(--gw-bg)' }}>
      <Header
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: isMobile ? 8 : 16,
          height: 'auto',
          lineHeight: 'normal',
          paddingBlock: 8,
          background: 'var(--gw-surface)',
          borderBottom: '1px solid var(--gw-border)',
          paddingInline: isMobile ? 12 : 20,
          position: 'sticky',
          top: 0,
          zIndex: 10,
        }}
      >
        <Button
          icon={<MenuOutlined />}
          onClick={() => setNavOpen(true)}
          aria-label="menu"
          aria-expanded={navOpen}
        />
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <img src="/logo.png" alt="Cuttle" width={24} height={24} style={{ display: 'block' }} />
          <Typography.Text strong style={{ fontSize: 16 }}>
            Cuttle
          </Typography.Text>
        </div>
      </Header>

      <Layout style={{ background: 'var(--gw-bg)', minHeight: 0 }}>
        <Drawer
          placement="left"
          open={navOpen}
          onClose={() => setNavOpen(false)}
          width={230}
          styles={{ body: { padding: 0 } }}
        >
          <Sidebar
            page={page}
            onPage={(next) => {
              setPage(next);
              setNavOpen(false);
            }}
            themeMode={themeMode}
            onThemeMode={setThemeMode}
            onLogout={() => void handleLogout()}
            health={health}
          />
        </Drawer>

        <Content style={{ display: 'flex', minWidth: 0, minHeight: 0 }}>
          <div
            style={{
              flex: 1,
              minWidth: 0,
              minHeight: 0,
              height: page === 'topology' ? '100%' : 'auto',
              display: 'flex',
              flexDirection: 'column',
              overflowY: page === 'topology' ? 'hidden' : 'visible',
            }}
          >
            {page === 'topology' ? (
              <div style={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
                <OverviewToolbar
                  mode={mode}
                  onMode={setMode}
                  range={range}
                  onRange={setRange}
                  ranges={RANGES}
                  stale={stale}
                  updatedAt={updatedAt}
                  sinceAt={since ? formatDateTime(since) : ''}
                  onReset={handleReset}
                  isMobile={isMobile}
                  animate={animate}
                  onAnimate={setAnimate}
                  notifications={notifications}
                  onClearNotifications={handleClearNotifications}
                />
                <div style={{ flex: 1, minHeight: 0, position: 'relative' }}>
                  {mode === 'edit' ? (
                    config ? (
                      <Edit config={config} onReload={loadConfig} nodeHealth={nodeHealth} />
                    ) : null
                  ) : config ? (
                    <Topology
                      config={config}
                      metrics={metrics}
                      onSelect={setSelection}
                      nodeHealth={nodeHealth}
                      entrypointHealth={entrypointHealth}
                      capturedEntities={capturedEntities}
                      since={since}
                      animate={animate}
                    />
                  ) : null}
                </div>
              </div>
            ) : page === 'usage' ? (
              <UsagePage />
            ) : page === 'providers' ? (
              config ? <ProvidersPage config={config} onReload={loadConfig} /> : null
            ) : page === 'nodes' ? (
              config ? <NodesPage config={config} onReload={loadConfig} /> : null
            ) : page === 'routes' ? (
              config ? <RoutesPage config={config} onReload={loadConfig} /> : null
            ) : page === 'entrypoints' ? (
              config ? <EntrypointsPage config={config} onReload={loadConfig} health={entrypointHealth} /> : null
            ) : page === 'gateway-keys' ? (
              <GatewayKeysPage />
            ) : page === 'requests' ? (
              config ? <RequestsPage config={config} /> : null
            ) : (
              config ? (
                <SettingsPage
                  config={config}
                  onLogout={() => void handleLogout()}
                  onConfigSaved={() => void loadConfig()}
                />
              ) : null
            )}
          </div>

          {page === 'topology' && mode === 'monitor' && selection ? (
            isMobile ? (
              <Drawer
                placement="right"
                open
                onClose={() => setSelection(null)}
                width="92%"
                styles={{ body: { padding: 16 } }}
              >
                {selection.kind === 'node' ? (
                  renderNodePanel(selection.id)
                ) : (
                  <EdgePanel
                    id={selection.id}
                    metrics={metrics?.edges[selection.id]}
                    labels={labels ?? undefined}
                    config={config ?? undefined}
                    entrypointHealth={entrypointHealth}
                  />
                )}
              </Drawer>
            ) : (
              <aside
                style={{
                  width: 320,
                  borderLeft: '1px solid var(--gw-border)',
                  background: 'var(--gw-surface)',
                  padding: 16,
                  overflow: 'auto',
                }}
              >
                {selection.kind === 'node' ? (
                  renderNodePanel(selection.id)
                ) : (
                  <EdgePanel
                    id={selection.id}
                    metrics={metrics?.edges[selection.id]}
                    labels={labels ?? undefined}
                    config={config ?? undefined}
                    entrypointHealth={entrypointHealth}
                  />
                )}
              </aside>
            )
          ) : null}
        </Content>
      </Layout>
    </Layout>
  );
}
