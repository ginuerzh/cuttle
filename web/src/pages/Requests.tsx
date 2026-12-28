import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert as AntAlert,
  Badge,
  Button,
  Card,
  Input,
  InputNumber,
  Modal,
  Pagination,
  Popover,
  Segmented,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  ArrowLeftOutlined,
  CameraOutlined,
  CompressOutlined,
  CopyOutlined,
  DeleteOutlined,
  FilterOutlined,
  LeftOutlined,
  ReloadOutlined,
  RightOutlined,
  RollbackOutlined,
  SwapOutlined,
} from '@ant-design/icons';
import {
  createCaptureRule,
  deleteCaptureRule,
  getAlerts,
  getBreakdown,
  getConversationDetail,
  getConversations,
  getRequests,
  getSeries,
  getToolCalls,
  listCaptureRules,
  listGatewayKeys,
} from '../api/client';
import { translate as t } from '../i18n';
import type {
  Alert,
  BreakdownDimension,
  BreakdownResponse,
  CaptureRule,
  ConfigResponse,
  ConversationDetail,
  ConversationSort,
  ConversationSummary,
  ConversationTurn,
  GatewayKey,
  RequestRow,
  SeriesResponse,
  SessionChartMetric,
  TimeRange,
  ToolCallsResponse,
} from '../api/types';
import { BreakdownPanel } from '../components/BreakdownPanel';
import { ConversationCurve } from '../components/ConversationCurve';
import { ConversationList } from '../components/ConversationList';
import { inputBarWidths, shortConversationId } from '../charts/conversationCurve';
import { IconAction } from '../components/IconAction';
import { KpiStrip } from '../components/KpiStrip';
import { ListCard } from '../components/ListCard';
import { ListPage } from '../components/ListPage';
import { RequestDetailDrawer } from '../components/RequestDetail';
import { SessionChart } from '../components/SessionChart';
import { ToolChain } from '../components/ToolChain';
import { TruncatedHint } from '../components/statusIcons';
import { useIsMobile } from '../components/useIsMobile';
import { bucketFor } from '../charts/sessionBars';
import { formatCount } from '../format';
import { configLabels, entityLabel } from '../labels';
import {
  bodyCaptureLabel,
  errorClassLabel,
  errorClassText,
  gatewayKeyLabel,
  retryLabel,
  statusLabel,
} from '../requestLabels';
import { formatDateTime, formatDurationMs } from '../time';

export { bodyCaptureLabel, errorClassLabel, gatewayKeyLabel, retryLabel, statusLabel };

const RANGES = [
  { key: '15m', label: '15 分钟', value: 15 * 60_000 },
  { key: '1h', label: '1 小时', value: 60 * 60_000 },
  { key: '6h', label: '6 小时', value: 6 * 60 * 60_000 },
  { key: '24h', label: '24 小时', value: 24 * 60 * 60_000 },
  { key: '7d', label: '7 天', value: 7 * 24 * 60 * 60_000 },
];

const FINISH_OPTIONS = [
  { value: 'stop', label: 'stop' },
  { value: 'length', label: 'length' },
  { value: 'tool_calls', label: 'tool_calls' },
  { value: 'content_filter', label: 'content_filter' },
];

const VALID_GROUP_BY = new Set<BreakdownDimension>([
  'node',
  'provider',
  'route',
  'client_model',
  'gateway_key',
  'finish_reason',
  'error_class',
]);

const VALID_METRICS = new Set<SessionChartMetric>(['traffic', 'tokens', 'latency', 'quality']);

const URL_WHITELIST = [
  'range',
  'provider',
  'route',
  'node',
  'entrypoint',
  'key',
  'clientModel',
  'subagent',
  'finish',
  'truncated',
  'early',
  'errors',
  'captured',
  'errorClass',
  'groupBy',
  'metric',
  'view',
  'conversation',
] as const;

function readInitialQuery() {
  if (typeof window === 'undefined') {
    return {
      rangeMs: 60 * 60_000,
      provider: '',
      route: '',
      node: '',
      entrypoint: '',
      gatewayKey: '',
      clientModel: '',
      subagent: '',
      finish: '',
      truncated: '',
      early: false,
      errorsOnly: false,
      capturedOnly: false,
      errorClass: '',
      groupBy: 'node' as BreakdownDimension,
      metric: 'traffic' as SessionChartMetric,
      view: 'requests' as 'requests' | 'conversations',
      conversationId: '',
    };
  }
  const q = new URLSearchParams(window.location.search);
  const rangeParam = q.get('range');
  const matchedRange = RANGES.find((r) => r.key === rangeParam);
  const rawGroup = q.get('groupBy') as BreakdownDimension | null;
  const rawMetric = q.get('metric') as SessionChartMetric | null;
  return {
    rangeMs: matchedRange?.value ?? 60 * 60_000,
    provider: q.get('provider') ?? '',
    route: q.get('route') ?? '',
    node: q.get('node') ?? '',
    entrypoint: q.get('entrypoint') ?? '',
    gatewayKey: q.get('key') ?? '',
    clientModel: q.get('clientModel') ?? '',
    subagent: q.get('subagent') === '1' || q.get('subagent') === '0' ? (q.get('subagent') as string) : '',
    finish: q.get('finish') ?? '',
    truncated: q.get('truncated') === '1' || q.get('truncated') === '0' ? (q.get('truncated') as string) : '',
    early: q.get('early') === '1',
    errorsOnly: q.get('errors') === '1',
    capturedOnly: q.get('captured') === '1',
    errorClass: q.get('errorClass') ?? '',
    groupBy: rawGroup && VALID_GROUP_BY.has(rawGroup) ? rawGroup : ('node' as BreakdownDimension),
    metric: rawMetric && VALID_METRICS.has(rawMetric) ? rawMetric : ('traffic' as SessionChartMetric),
    view: q.get('view') === 'conversations' ? ('conversations' as const) : ('requests' as const),
    conversationId: q.get('conversation') ?? '',
  };
}

function FilterSwitch({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
      <Typography.Text style={{ fontSize: 12 }}>{label}</Typography.Text>
      <Switch size="small" checked={checked} onChange={onChange} aria-label={label} />
    </div>
  );
}

function turnToRequestRow(
  turn: ConversationTurn,
  conversationId: string,
  conversationTitle?: string,
): RequestRow {
  return {
    requestId: turn.requestId,
    sid: turn.requestId,
    ts: turn.ts,
    provider: turn.provider || '',
    providerName: turn.providerName || '',
    node: turn.node || '',
    nodeName: turn.nodeName || '',
    route: '',
    routeName: '',
    gatewayKey: '',
    gatewayKeyName: '',
    protocol: '',
    model: turn.model || '',
    clientModel: turn.clientModel || '',
    effort: '',
    status: turn.status,
    error: turn.error,
    errorClass: turn.errorClass,
    durationMs: turn.durationMs,
    ttftMs: turn.ttftMs,
    retries: turn.retries,
    subagent: turn.subagent,
    conversationId,
    conversationTitle,
    inputTokens: turn.inputTokens,
    outputTokens: turn.outputTokens,
    cachedTokens: turn.cachedTokens,
    stream: false,
    finishReason: turn.finishReason,
    truncated: turn.truncated,
    bytesIn: 0,
    bytesOut: 0,
  };
}

export function RequestsPage({ config }: { config: ConfigResponse }) {
  const isMobile = useIsMobile();
  const labels = configLabels(config);
  const initial = useMemo(() => readInitialQuery(), []);

  const [rangeMs, setRangeMs] = useState(initial.rangeMs);
  const [provider, setProvider] = useState(initial.provider);
  const [route, setRoute] = useState(initial.route);
  const [node, setNode] = useState(initial.node);
  const [entrypoint, setEntrypoint] = useState(initial.entrypoint);
  const [gatewayKey, setGatewayKey] = useState(initial.gatewayKey);
  const [subagent, setSubagent] = useState(initial.subagent);
  const [finish, setFinish] = useState(initial.finish);
  const [truncated, setTruncated] = useState(initial.truncated);
  const [early, setEarly] = useState(initial.early);
  const [gatewayKeys, setGatewayKeys] = useState<GatewayKey[]>([]);
  const [clientModelInput, setClientModelInput] = useState(initial.clientModel);
  const [clientModel, setClientModel] = useState(initial.clientModel);
  const [errorsOnly, setErrorsOnly] = useState(initial.errorsOnly);
  const [capturedOnly, setCapturedOnly] = useState(initial.capturedOnly);
  const [errorClass, setErrorClass] = useState(initial.errorClass);

  const [groupBy, setGroupBy] = useState<BreakdownDimension>(initial.groupBy);
  const [metric, setMetric] = useState<SessionChartMetric>(initial.metric);
  const [view, setView] = useState<'requests' | 'conversations'>(initial.view);
  const [conversationId, setConversationId] = useState(initial.conversationId);
  const [conversationSort, setConversationSort] = useState<ConversationSort>('last_ts');
  const [conversations, setConversations] = useState<ConversationSummary[]>([]);
  const [ungroupedCount, setUngroupedCount] = useState(0);
  const [convDetail, setConvDetail] = useState<ConversationDetail | null>(null);
  const [turnPage, setTurnPage] = useState({ id: '', page: 1 });
  const page = turnPage.id === conversationId ? turnPage.page : 1;
  const turnLimit = 200;
  const [convLoading, setConvLoading] = useState(false);
  const [convMode, setConvMode] = useState<'turns' | 'tools'>('turns');
  const [titleExpanded, setTitleExpanded] = useState(false);
  const [turnFilter, setTurnFilter] = useState<'all' | 'main' | 'subagent' | 'anomaly'>('all');
  const [turnDesc, setTurnDesc] = useState(false);
  const [turnDense, setTurnDense] = useState(false);
  const [toolCalls, setToolCalls] = useState<ToolCallsResponse | null>(null);
  const [toolLoading, setToolLoading] = useState(false);
  const [toolFailed, setToolFailed] = useState(false);
  const [toolReload, setToolReload] = useState(0);
  const conversationIdRef = useRef(conversationId);
  conversationIdRef.current = conversationId;
  const prevConversationIdRef = useRef(conversationId);
  const loadedConvIdRef = useRef('');
  const hasOverviewRef = useRef(false);

  const [alerts, setAlerts] = useState<Alert[]>([]);
  const [rows, setRows] = useState<RequestRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<RequestRow | Pick<RequestRow, 'requestId'> | null>(null);
  const [series, setSeries] = useState<SeriesResponse | null>(null);
  const [seriesFailed, setSeriesFailed] = useState(false);
  const [breakdown, setBreakdown] = useState<BreakdownResponse | null>(null);
  const [breakdownFailed, setBreakdownFailed] = useState(false);

  const [zoomStack, setZoomStack] = useState<Array<{ from: number; to: number }>>([]);
  const zoom = zoomStack.length > 0 ? zoomStack[zoomStack.length - 1] : null;
  const [chartWindow, setChartWindow] = useState<{ from: number; to: number; bucket: number } | null>(null);
  const [tick, setTick] = useState(0);

  const [moreOpen, setMoreOpen] = useState(false);
  const [captureOpen, setCaptureOpen] = useState(false);
  const [rules, setRules] = useState<CaptureRule[]>([]);
  const [captureBusy, setCaptureBusy] = useState(false);
  const [captureRoute, setCaptureRoute] = useState('');
  const [captureModel, setCaptureModel] = useState('');
  const [captureLimit, setCaptureLimit] = useState(10);
  const [captureTTL, setCaptureTTL] = useState(300);
  const [captureReason, setCaptureReason] = useState('investigate');

  const metricRef = useRef<SessionChartMetric>(metric);
  metricRef.current = metric;
  const groupByRef = useRef<BreakdownDimension>(groupBy);
  groupByRef.current = groupBy;
  const lastLoadedGroupByRef = useRef<BreakdownDimension>(groupBy);
  const hasLatencyRef = useRef(false);
  const loadSeqRef = useRef(0);
  const seriesSeqRef = useRef(0);
  const breakdownSeqRef = useRef(0);

  const applyClientModel = useCallback((next: string) => {
    setClientModelInput(next);
    setClientModel(next);
  }, []);

  useEffect(() => {
    if (clientModelInput === clientModel) return;
    const timer = window.setTimeout(() => {
      setClientModel(clientModelInput);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [clientModelInput, clientModel]);

  // Sync whitelisted filter parameters to URL query string without clobbering
  // unrelated query params.
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const params = new URLSearchParams(window.location.search);
    for (const k of URL_WHITELIST) params.delete(k);

    const rangeKey = RANGES.find((r) => r.value === rangeMs)?.key;
    if (rangeKey && rangeKey !== '1h') params.set('range', rangeKey);
    if (provider) params.set('provider', provider);
    if (route) params.set('route', route);
    if (node) params.set('node', node);
    if (entrypoint) params.set('entrypoint', entrypoint);
    if (gatewayKey) params.set('key', gatewayKey);
    if (clientModel.trim()) params.set('clientModel', clientModel.trim());
    if (subagent) params.set('subagent', subagent);
    if (finish) params.set('finish', finish);
    if (truncated) params.set('truncated', truncated);
    if (early) params.set('early', '1');
    if (errorsOnly) params.set('errors', '1');
    if (capturedOnly) params.set('captured', '1');
    if (errorClass) params.set('errorClass', errorClass);
    if (groupBy !== 'node') params.set('groupBy', groupBy);
    if (metric !== 'traffic') params.set('metric', metric);
    if (view === 'conversations') params.set('view', 'conversations');
    if (conversationId) params.set('conversation', conversationId);

    const search = params.toString();
    const nextUrl = `${window.location.pathname}${search ? `?${search}` : ''}${window.location.hash}`;
    const curUrl = `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (nextUrl !== curUrl) {
      window.history.replaceState(null, '', nextUrl);
    }
  }, [
    rangeMs,
    provider,
    route,
    node,
    entrypoint,
    gatewayKey,
    clientModel,
    subagent,
    finish,
    truncated,
    early,
    errorsOnly,
    capturedOnly,
    errorClass,
    groupBy,
    metric,
    view,
    conversationId,
  ]);

  const filters = useMemo(
    () => ({
      provider: provider || undefined,
      route: route || undefined,
      node: node || undefined,
      entrypoint: entrypoint || undefined,
      gatewayKey: gatewayKey || undefined,
      clientModel: clientModel.trim() || undefined,
      errorsOnly,
      capturedOnly,
      errorClass: errorClass || undefined,
      subagent: subagent || undefined,
      finish: finish || undefined,
      truncated: truncated || undefined,
      early: early || undefined,
    }),
    [
      provider,
      route,
      node,
      entrypoint,
      gatewayKey,
      clientModel,
      errorsOnly,
      capturedOnly,
      errorClass,
      subagent,
      finish,
      truncated,
      early,
    ],
  );

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    const sSeq = ++seriesSeqRef.current;
    const bSeq = ++breakdownSeqRef.current;
    setLoading(true);
    setSeriesFailed(false);
    setBreakdownFailed(false);
    try {
      const to = zoom ? new Date(zoom.to) : new Date();
      const from = zoom ? new Date(zoom.from) : new Date(to.getTime() - rangeMs);
      const bucket = bucketFor(to.getTime() - from.getTime());
      setChartWindow({ from: from.getTime(), to: to.getTime(), bucket });

      if (conversationIdRef.current) {
        return;
      }

      const activeMetric = metricRef.current;
      const activeGroupBy = groupByRef.current;
      lastLoadedGroupByRef.current = activeGroupBy;
      hasLatencyRef.current = activeMetric === 'latency';

      const [list, bd, activeAlerts, trend] = await Promise.all([
        getRequests({ from, to, ...filters, limit: 200 }),
        getBreakdown({ from, to, groupBy: activeGroupBy, limit: 6, compare: true, ...filters }).catch(() => null),
        getAlerts().catch(() => [] as Alert[]),
        getSeries({ from, to, bucket, metric: activeMetric, ...filters }).catch(() => null),
      ]);
      if (seq !== loadSeqRef.current) return;
      hasOverviewRef.current = true;
      setRows(list);
      setAlerts(activeAlerts);
      if (bSeq === breakdownSeqRef.current) {
        setBreakdown(bd);
        setBreakdownFailed(bd === null);
      }
      if (sSeq === seriesSeqRef.current) {
        setSeries(trend);
        setSeriesFailed(trend === null);
        hasLatencyRef.current = activeMetric === 'latency' && trend !== null;
      }
    } catch (err) {
      if (seq !== loadSeqRef.current) return;
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      if (seq === loadSeqRef.current) {
        setLoading(false);
      }
    }
  }, [rangeMs, filters, zoom]);

  useEffect(() => {
    void load();
  }, [load, tick]);

  // Switching breakdown dimension on an already-loaded window fetches only the
  // breakdown endpoint for the current chartWindow without drifting the range
  // or reloading requests/series/alerts.
  useEffect(() => {
    if (!chartWindow || groupBy === lastLoadedGroupByRef.current) return;
    let cancelled = false;
    const bSeq = ++breakdownSeqRef.current;
    lastLoadedGroupByRef.current = groupBy;
    setBreakdownFailed(false);
    void getBreakdown({
      from: new Date(chartWindow.from),
      to: new Date(chartWindow.to),
      groupBy,
      limit: 6,
      compare: true,
      ...filters,
    })
      .then((bd) => {
        if (!cancelled && bSeq === breakdownSeqRef.current) {
          setBreakdown(bd);
          setBreakdownFailed(false);
        }
      })
      .catch(() => {
        if (!cancelled && bSeq === breakdownSeqRef.current) {
          setBreakdownFailed(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [groupBy, chartWindow, filters]);

  useEffect(() => {
    if (view !== 'conversations' || conversationId || !chartWindow) return;
    let active = true;
    setConvLoading(true);
    void getConversations({
      from: new Date(chartWindow.from),
      to: new Date(chartWindow.to),
      sort: conversationSort,
      limit: 50,
      ...filters,
    })
      .then((res) => {
        if (!active) return;
        setConversations(res.conversations);
        setUngroupedCount(res.ungroupedCount);
      })
      .catch((err) => {
        if (active) message.error(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (active) setConvLoading(false);
      });
    return () => {
      active = false;
    };
  }, [view, conversationId, chartWindow, conversationSort, filters, tick]);

  useEffect(() => {
    const prev = prevConversationIdRef.current;
    prevConversationIdRef.current = conversationId;
    if (prev && !conversationId && !hasOverviewRef.current) {
      void load();
    }
  }, [conversationId, load]);

  useEffect(() => {
    if (!conversationId) {
      loadedConvIdRef.current = '';
      setConvDetail(null);
      setConvMode('turns');
      setTitleExpanded(false);
      setTurnFilter('all');
      setToolCalls(null);
      setToolFailed(false);
      setToolLoading(false);
      return;
    }
    const switched = loadedConvIdRef.current !== conversationId;
    if (switched) {
      setTitleExpanded(false);
      setTurnFilter('all');
      setConvDetail(null);
      setToolCalls(null);
      setToolFailed(false);
      setToolLoading(false);
    }
    let active = true;
    setConvLoading(true);
    void getConversationDetail(
      conversationId,
      { from: chartWindow ? new Date(chartWindow.from) : undefined, to: chartWindow ? new Date(chartWindow.to) : undefined,
        turnOffset: (page - 1) * turnLimit, turnLimit },
    )
      .then((detail) => {
        if (!active) return;
        loadedConvIdRef.current = conversationId;
        if (page > 1 && !detail.turnsList.length) setTurnPage({ id: conversationId, page: 1 });
        setConvDetail(detail);
      })
      .catch((err) => {
        if (!active) return;
        if (switched) {
          setConvDetail(null);
        }
        message.error(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (active) setConvLoading(false);
      });
    return () => {
      active = false;
    };
  }, [conversationId, chartWindow, tick, page]);

  useEffect(() => {
    if (!conversationId || convMode !== 'tools') return;
    let active = true;
    setToolLoading(true);
    setToolFailed(false);
    void getToolCalls(conversationId, 'timeline')
      .then((data) => {
        if (!active) return;
        setToolCalls(data);
        setToolFailed(false);
      })
      .catch(() => {
        if (!active) return;
        setToolCalls(null);
        setToolFailed(true);
      })
      .finally(() => {
        if (active) setToolLoading(false);
      });
    return () => {
      active = false;
    };
  }, [conversationId, convMode, tick, toolReload]);

  // Switching to latency on an already-loaded window fetches only the latency
  // series (never re-querying requests or breakdown). Switching among
  // traffic/tokens/quality reuses the loaded series with zero requests.
  useEffect(() => {
    if (metric !== 'latency' || hasLatencyRef.current || !chartWindow) return;
    let cancelled = false;
    const sSeq = ++seriesSeqRef.current;
    hasLatencyRef.current = true;
    void getSeries({
      from: new Date(chartWindow.from),
      to: new Date(chartWindow.to),
      bucket: chartWindow.bucket,
      metric: 'latency',
      ...filters,
    })
      .then((trend) => {
        if (!cancelled && sSeq === seriesSeqRef.current) {
          setSeries(trend);
          setSeriesFailed(false);
        }
      })
      .catch(() => {
        if (!cancelled && sSeq === seriesSeqRef.current) {
          hasLatencyRef.current = false;
          setSeriesFailed(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [metric, chartWindow, filters]);

  const loadCaptures = useCallback(async () => {
    try {
      setRules(await listCaptureRules());
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    }
  }, []);

  useEffect(() => {
    let active = true;
    listGatewayKeys()
      .then((keys) => {
        if (active) setGatewayKeys(keys);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);

  const pushZoom = (next: { from: number; to: number }) => {
    setZoomStack((stack) => [...stack, next]);
  };

  const handleBrushRange = (range: TimeRange) => {
    pushZoom({ from: range.from.getTime(), to: range.to.getTime() });
  };

  const handleBreakdownSelect = (dim: BreakdownDimension, key: string) => {
    switch (dim) {
      case 'node':
        setNode((cur) => (cur === key ? '' : key));
        break;
      case 'provider':
        setProvider((cur) => (cur === key ? '' : key));
        break;
      case 'route':
        setRoute((cur) => (cur === key ? '' : key));
        break;
      case 'client_model':
        applyClientModel(clientModel === key ? '' : key);
        break;
      case 'gateway_key':
        setGatewayKey((cur) => (cur === key ? '' : key));
        break;
      case 'finish_reason':
        setFinish((cur) => (cur === key ? '' : key));
        break;
      case 'error_class':
        setErrorClass((cur) => (cur === key ? '' : key));
        break;
    }
  };

  const activeBreakdownKey = (() => {
    switch (groupBy) {
      case 'node':
        return node;
      case 'provider':
        return provider;
      case 'route':
        return route;
      case 'client_model':
        return clientModel.trim();
      case 'gateway_key':
        return gatewayKey;
      case 'finish_reason':
        return finish;
      case 'error_class':
        return errorClass;
    }
  })();

  const secondaryFilterCount =
    (route ? 1 : 0) +
    (provider ? 1 : 0) +
    (node ? 1 : 0) +
    (clientModel.trim() ? 1 : 0) +
    (entrypoint ? 1 : 0) +
    (gatewayKey ? 1 : 0) +
    (subagent ? 1 : 0) +
    (finish ? 1 : 0) +
    (truncated ? 1 : 0) +
    (early ? 1 : 0) +
    (errorsOnly ? 1 : 0) +
    (capturedOnly ? 1 : 0);

  const keyNameMap = useMemo(
    () => Object.fromEntries(gatewayKeys.map((k) => [k.id, k.name])),
    [gatewayKeys],
  );

  const activeChips: Array<{ id: string; label: string; onClear: () => void }> = [];
  if (provider) {
    activeChips.push({
      id: 'provider',
      label: `${t('提供商')}: ${entityLabel(provider, labels.providers)}`,
      onClear: () => setProvider(''),
    });
  }
  if (route) {
    activeChips.push({
      id: 'route',
      label: `${t('路由')}: ${entityLabel(route, labels.routes)}`,
      onClear: () => setRoute(''),
    });
  }
  if (node) {
    activeChips.push({
      id: 'node',
      label: `${t('节点')}: ${entityLabel(node, labels.nodes)}`,
      onClear: () => setNode(''),
    });
  }
  if (entrypoint) {
    activeChips.push({
      id: 'entrypoint',
      label: `${t('入口')}: ${entityLabel(entrypoint, labels.entrypoints)}`,
      onClear: () => setEntrypoint(''),
    });
  }
  if (gatewayKey) {
    activeChips.push({
      id: 'gatewayKey',
      label: `${t('网关密钥')}: ${keyNameMap[gatewayKey] || gatewayKey}`,
      onClear: () => setGatewayKey(''),
    });
  }
  if (clientModel.trim()) {
    activeChips.push({
      id: 'clientModel',
      label: `${t('请求模型')}: ${clientModel.trim()}`,
      onClear: () => applyClientModel(''),
    });
  }
  if (subagent) {
    activeChips.push({
      id: 'subagent',
      label: `${t('子代理')}: ${subagent === '1' ? t('是') : t('否')}`,
      onClear: () => setSubagent(''),
    });
  }
  if (finish) {
    activeChips.push({
      id: 'finish',
      label: `${t('结束原因')}: ${finish}`,
      onClear: () => setFinish(''),
    });
  }
  if (truncated) {
    activeChips.push({
      id: 'truncated',
      label: `${t('截断')}: ${truncated === '1' ? t('是') : t('否')}`,
      onClear: () => setTruncated(''),
    });
  }
  if (early) {
    activeChips.push({
      id: 'early',
      label: t('仅早停'),
      onClear: () => setEarly(false),
    });
  }
  if (errorsOnly) {
    activeChips.push({
      id: 'errorsOnly',
      label: t('仅错误'),
      onClear: () => setErrorsOnly(false),
    });
  }
  if (capturedOnly) {
    activeChips.push({
      id: 'capturedOnly',
      label: t('仅捕获正文'),
      onClear: () => setCapturedOnly(false),
    });
  }
  if (errorClass) {
    activeChips.push({
      id: 'errorClass',
      label: `${t('错误分类')}: ${errorClassText(errorClass)}`,
      onClear: () => setErrorClass(''),
    });
  }
  if (conversationId) {
    activeChips.push({
      id: 'conversation',
      label: `${t('对话')}: ${convDetail?.title || shortConversationId(conversationId)}`,
      onClear: () => setConversationId(''),
    });
  }

  const clearAllFilters = () => {
    setProvider('');
    setRoute('');
    setNode('');
    setEntrypoint('');
    setGatewayKey('');
    applyClientModel('');
    setSubagent('');
    setFinish('');
    setTruncated('');
    setEarly(false);
    setErrorsOnly(false);
    setCapturedOnly(false);
    setErrorClass('');
    setConversationId('');
    setZoomStack([]);
  };

  const startCapture = async () => {
    setCaptureBusy(true);
    try {
      await createCaptureRule({
        route: captureRoute || undefined,
        clientModel: captureModel.trim() || undefined,
        reason: captureReason.trim() || 'investigate',
        limit: captureLimit,
        ttlSeconds: captureTTL,
      });
      message.success(t('捕获已开启'));
      await loadCaptures();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCaptureBusy(false);
    }
  };

  const removeRule = async (id: string) => {
    try {
      await deleteCaptureRule(id);
      await loadCaptures();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    }
  };

  const moreFiltersContent = (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10, width: 260 }}>
      <Select
        size="small"
        allowClear
        showSearch
        optionFilterProp="label"
        placeholder={t('路由')}
        aria-label={t('路由')}
        value={route || undefined}
        onChange={(value?: string) => setRoute(value ?? '')}
        options={config.routes.map((r) => ({ value: r.id, label: r.name }))}
        style={{ width: '100%' }}
      />
      <Select
        size="small"
        allowClear
        showSearch
        optionFilterProp="label"
        placeholder={t('提供商')}
        aria-label={t('提供商')}
        value={provider || undefined}
        onChange={(value?: string) => setProvider(value ?? '')}
        options={config.providers.map((p) => ({ value: p.id, label: p.name }))}
        style={{ width: '100%' }}
      />
      <Select
        size="small"
        allowClear
        showSearch
        optionFilterProp="label"
        placeholder={t('节点')}
        aria-label={t('节点')}
        value={node || undefined}
        onChange={(value?: string) => setNode(value ?? '')}
        options={config.nodes.map((n) => ({ value: n.id, label: n.name }))}
        style={{ width: '100%' }}
      />
      <Input
        size="small"
        placeholder="client model"
        aria-label={t('请求模型')}
        value={clientModelInput}
        onChange={(e) => setClientModelInput(e.target.value)}
        style={{ width: '100%' }}
      />
      <Select
        size="small"
        allowClear
        showSearch
        optionFilterProp="label"
        placeholder={t('入口')}
        aria-label={t('入口')}
        value={entrypoint || undefined}
        onChange={(value?: string) => setEntrypoint(value ?? '')}
        options={config.entrypoints.map((e) => ({ value: e.id, label: e.name }))}
        style={{ width: '100%' }}
      />
      <Select
        size="small"
        allowClear
        showSearch
        optionFilterProp="label"
        placeholder={t('网关密钥')}
        aria-label={t('网关密钥')}
        value={gatewayKey || undefined}
        onChange={(value?: string) => setGatewayKey(value ?? '')}
        options={gatewayKeys.map((k) => ({ value: k.id, label: k.name }))}
        style={{ width: '100%' }}
      />
      <Select
        size="small"
        allowClear
        placeholder={t('结束原因')}
        aria-label={t('结束原因')}
        value={finish || undefined}
        onChange={(value?: string) => setFinish(value ?? '')}
        options={FINISH_OPTIONS}
        style={{ width: '100%' }}
      />
      <div
        style={{
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
          paddingTop: 10,
          borderTop: '1px solid var(--gw-border)',
        }}
      >
        <FilterSwitch
          label={t('仅子代理')}
          checked={subagent === '1'}
          onChange={(checked) => setSubagent(checked ? '1' : '')}
        />
        <FilterSwitch
          label={t('仅截断')}
          checked={truncated === '1'}
          onChange={(checked) => setTruncated(checked ? '1' : '')}
        />
        <FilterSwitch label={t('仅错误')} checked={errorsOnly} onChange={setErrorsOnly} />
        <FilterSwitch label={t('仅捕获正文')} checked={capturedOnly} onChange={setCapturedOnly} />
        <FilterSwitch label={t('仅早停')} checked={early} onChange={setEarly} />
      </div>
    </div>
  );

  return (
    <ListPage>
      <Typography.Title level={4} style={{ marginTop: 0 }}>
        {t('会话')}
      </Typography.Title>
      {alerts.map((a) => (
        <AntAlert
          key={a.id}
          type={a.severity === 'critical' ? 'error' : 'warning'}
          showIcon
          message={a.title}
          description={a.detail}
          style={{ marginBottom: 8 }}
        />
      ))}

      {!conversationId ? (
      <>
      <div
        style={
          isMobile
            ? {
                display: 'grid',
                gridTemplateColumns: 'repeat(2, minmax(0, 1fr))',
                gap: 8,
                alignItems: 'center',
                marginBottom: 10,
              }
            : {
                display: 'flex',
                flexWrap: 'wrap',
                gap: 8,
                alignItems: 'center',
                marginBottom: 10,
              }
        }
      >
        <Select
          size="small"
          value={rangeMs}
          onChange={(value: number) => {
            setZoomStack([]);
            setRangeMs(value);
          }}
          options={RANGES.map((r) => ({ value: r.value, label: t(r.label) }))}
          style={{ width: isMobile ? '100%' : 110 }}
        />
        <Popover
          trigger="click"
          placement="bottomLeft"
          open={moreOpen}
          onOpenChange={setMoreOpen}
          content={moreFiltersContent}
        >
          <Badge count={secondaryFilterCount} size="small">
            <Button size="small" icon={<FilterOutlined />}>
              {t('更多筛选')}
            </Button>
          </Badge>
        </Popover>
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            ...(isMobile ? { gridColumn: '1 / -1', justifyContent: 'space-between' } : {}),
          }}
        >
          <Space size={6}>
            <IconAction
              size="small"
              label={t('刷新')}
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => setTick((n) => n + 1)}
            />
            <IconAction
              size="small"
              label={t('捕获')}
              icon={<CameraOutlined />}
              onClick={() => {
                setCaptureOpen(true);
                void loadCaptures();
              }}
            />
          </Space>
          <Typography.Text type="secondary" style={{ whiteSpace: 'nowrap', fontSize: 12 }}>
            {t('{count} 条', { count: rows.length })}
          </Typography.Text>
        </div>
      </div>

      {activeChips.length > 0 ? (
        <div data-role="active-filter-chips" style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12, alignItems: 'center' }}>
          {activeChips.map((chip) => (
            <Tag
              key={chip.id}
              data-chip={chip.id}
              className="gw-filter-chip"
              closable
              color="blue"
              title={chip.label}
              onClose={(e) => {
                e.preventDefault();
                chip.onClear();
              }}
            >
              <span className="gw-filter-chip-text">{chip.label}</span>
            </Tag>
          ))}
          <Button type="link" size="small" onClick={clearAllFilters} style={{ paddingInline: 4, whiteSpace: 'nowrap' }}>
            {t('清空全部')}
          </Button>
        </div>
      ) : null}
      </>
      ) : null}

      {conversationId ? (
        (() => {
          const convIndex = conversations.findIndex((c) => c.conversationId === conversationId);
          const canStepPrev = convIndex > 0;
          const canStepNext = convIndex >= 0 && convIndex < conversations.length - 1;
          const fullTitle = convDetail?.title || shortConversationId(conversationId);
          const isLongTitle = fullTitle.length > 48;
          const allTurns = convDetail?.turnsList ?? [];
          const maxTurnInput = Math.max(1, ...allTurns.map((item) => item.inputTokens || 0));
          const filteredTurns = allTurns.filter((item) => {
            if (turnFilter === 'main' && item.subagent) return false;
            if (turnFilter === 'subagent' && !item.subagent) return false;
            if (turnFilter === 'anomaly' && !item.compactionDrop && item.status < 400 && !item.error && !item.truncated) return false;
            return true;
          });
          const orderedTurns = turnDesc ? [...filteredTurns].reverse() : filteredTurns;

          const copyConversationId = () => {
            if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
              void navigator.clipboard.writeText(conversationId).then(
                () => message.success(t('已复制会话 ID')),
                () => message.info(conversationId),
              );
            } else {
              message.info(conversationId);
            }
          };

          return (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
              {/* Level 2 Sub-page Breadcrumb & Prev/Next Bar */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
                <Space size={8} wrap>
                  <Button
                    size="small"
                    icon={<ArrowLeftOutlined />}
                    onClick={() => {
                      setView('conversations');
                      setConversationId('');
                    }}
                    style={{ whiteSpace: 'nowrap' }}
                  >
                    {t('返回对话列表')}
                  </Button>
                  <Typography.Text type="secondary" style={{ fontSize: 12, fontFamily: 'monospace' }}>
                    {shortConversationId(conversationId)}
                  </Typography.Text>
                </Space>
                <Space size={6}>
                  <IconAction
                    size="small"
                    label={t('刷新')}
                    icon={<ReloadOutlined />}
                    loading={convLoading || toolLoading}
                    onClick={() => setTick((n) => n + 1)}
                  />
                  {convIndex >= 0 ? (
                    <>
                      <Typography.Text type="secondary" style={{ fontSize: 12, fontFamily: 'monospace' }}>
                        {`${convIndex + 1} / ${conversations.length}`}
                      </Typography.Text>
                      <Button
                        size="small"
                        icon={<LeftOutlined />}
                        disabled={!canStepPrev}
                        onClick={() => {
                          if (canStepPrev) setConversationId(conversations[convIndex - 1].conversationId);
                        }}
                        style={{ whiteSpace: 'nowrap' }}
                      >
                        {isMobile ? null : t('上一条')}
                      </Button>
                      <Button
                        size="small"
                        icon={<RightOutlined />}
                        iconPosition="end"
                        disabled={!canStepNext}
                        onClick={() => {
                          if (canStepNext) setConversationId(conversations[convIndex + 1].conversationId);
                        }}
                        style={{ whiteSpace: 'nowrap' }}
                      >
                        {isMobile ? null : t('下一条')}
                      </Button>
                    </>
                  ) : null}
                </Space>
              </div>

              {/* Conversation Header + Integrated 4-KPI Strip */}
              <Card size="small" styles={{ body: { padding: 14 } }}>
                <div
                  style={{
                    display: 'flex',
                    flexDirection: isMobile ? 'column' : 'row',
                    justifyContent: 'space-between',
                    alignItems: isMobile ? 'stretch' : 'flex-start',
                    gap: 12,
                  }}
                >
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <Typography.Text
                      strong
                      className={titleExpanded ? undefined : 'gw-clamp-2'}
                      title={fullTitle}
                      onClick={isLongTitle ? () => setTitleExpanded((v) => !v) : undefined}
                      style={{
                        fontSize: 16,
                        lineHeight: 1.4,
                        display: titleExpanded ? 'block' : undefined,
                        wordBreak: 'break-word',
                        cursor: isLongTitle ? 'pointer' : undefined,
                      }}
                    >
                      {fullTitle}
                    </Typography.Text>
                    <div style={{ marginTop: 6, display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <Tag
                        onClick={copyConversationId}
                        title={t('复制会话 ID')}
                        style={{
                          marginInlineEnd: 0,
                          fontFamily: 'monospace',
                          cursor: 'pointer',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        <CopyOutlined style={{ marginRight: 4 }} />
                        {shortConversationId(conversationId)}
                      </Tag>
                      {isLongTitle ? (
                        <Button
                          type="link"
                          size="small"
                          onClick={() => setTitleExpanded((v) => !v)}
                          style={{ paddingInline: 2, height: 'auto', fontSize: 12, whiteSpace: 'nowrap' }}
                        >
                          {titleExpanded ? t('收起标题') : t('展开完整标题')}
                        </Button>
                      ) : null}
                      {convDetail?.client ? (
                        <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                          {convDetail.client}
                        </Typography.Text>
                      ) : null}
                      {convDetail?.clientModel ? (
                        <Typography.Text type="secondary" style={{ fontSize: 12, fontFamily: 'monospace', whiteSpace: 'nowrap' }}>
                          {convDetail.clientModel}
                        </Typography.Text>
                      ) : null}
                      {convDetail?.lastTs ? (
                        <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                          {formatDateTime(convDetail.lastTs)}
                        </Typography.Text>
                      ) : null}
                    </div>
                  </div>

                  <div style={{ flexShrink: 0 }}>
                    <Segmented
                      className="gw-segmented gw-segmented-prominent"
                      block={isMobile}
                      value={convMode}
                      onChange={(val) => setConvMode(val as 'turns' | 'tools')}
                      options={[
                        { value: 'turns', label: t('对话时间线') },
                        { value: 'tools', label: t('工具链') },
                      ]}
                    />
                  </div>
                </div>

                {convMode === 'turns' && <div
                  data-role="conversation-focus-kpis"
                  style={{
                    marginTop: 12,
                    paddingTop: 12,
                    borderTop: '1px solid var(--gw-border)',
                    display: 'grid',
                    gridTemplateColumns: isMobile ? 'repeat(2, minmax(0, 1fr))' : 'repeat(4, minmax(0, 1fr))',
                    gap: 12,
                  }}
                >
                  <div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('对话轮次')}</Typography.Text>
                    <div style={{ fontSize: 18, fontWeight: 600, fontFamily: 'monospace' }}>
                      {convDetail ? `${convDetail.turns}` : '—'}
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {convDetail ? `${t('主')} ${convDetail.mainTurns} / ${t('子')} ${convDetail.subagentTurns}` : ''}
                    </Typography.Text>
                  </div>
                  <div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('峰值输入')}</Typography.Text>
                    <div style={{ fontSize: 18, fontWeight: 600, fontFamily: 'monospace' }}>
                      {convDetail ? formatCount(convDetail.peakInput) : '—'}
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {convDetail ? `${t('累计')} ${formatCount(convDetail.inputTokens)}` : ''}
                    </Typography.Text>
                  </div>
                  <div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('缓存命中')}</Typography.Text>
                    <div style={{ fontSize: 18, fontWeight: 600, fontFamily: 'monospace', color: '#0891b2' }}>
                      {convDetail ? `${Math.round((convDetail.cacheHitRate || 0) * 100)}%` : '—'}
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {convDetail ? `${formatCount(convDetail.cachedTokens)} tok` : ''}
                    </Typography.Text>
                  </div>
                  <div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>{t('压缩 / 错误')}</Typography.Text>
                    <div style={{ fontSize: 18, fontWeight: 600, fontFamily: 'monospace' }}>
                      {convDetail ? `${convDetail.compactions} / ${convDetail.errors}` : '—'}
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {convDetail ? `${t('节点')} ${convDetail.distinctNodes}` : ''}
                    </Typography.Text>
                  </div>
                </div>}
              </Card>

              {convMode === 'turns' ? (
                <>
                {convDetail && convDetail.turns > turnLimit && (
                  <Space wrap>
                    {allTurns.length > 0 && (
                      <Typography.Text type="secondary">T{allTurns[0].turn} – T{allTurns[allTurns.length - 1].turn} / {convDetail.turns}</Typography.Text>
                    )}
                    <Pagination simple={isMobile} size="small" current={page} total={convDetail.turns} pageSize={turnLimit}
                      disabled={convLoading} showSizeChanger={false} onChange={n => setTurnPage({ id: conversationId, page: n })} />
                  </Space>
                )}
                <ConversationCurve
                  turns={allTurns}
                  selectedRequestId={selected?.requestId}
                  onSelectTurn={(reqId) => {
                    const turn = allTurns.find((item) => item.requestId === reqId);
                    if (!turn) return;
                    setSelected(turnToRequestRow(turn, conversationId, convDetail?.title));
                  }}
                />
                </>
              ) : null}

              {convMode === 'tools' ? (
                <ToolChain key={conversationId} conversationId={conversationId}
                  data={toolCalls}
                  turns={allTurns}
                  loading={toolLoading}
                  failed={toolFailed}
                  onRetry={() => setToolReload((n) => n + 1)}
                  onOpenRequest={(rid) => {
                    const turn = allTurns.find((item) => item.requestId === rid);
                    setSelected(turn ? turnToRequestRow(turn, conversationId, convDetail?.title) : { requestId: rid });
                  }}
                />
              ) : null}

              {convMode === 'turns' ? (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 8 }}>
                    <Segmented
                      className="gw-segmented"
                      size="small"
                      value={turnFilter}
                      onChange={(v) => setTurnFilter(v as 'all' | 'main' | 'subagent' | 'anomaly')}
                      options={[
                        { value: 'all', label: t('全部轮次') },
                        { value: 'main', label: t('仅主对话') },
                        { value: 'subagent', label: t('仅子代理') },
                        { value: 'anomaly', label: t('压缩 / 错误') },
                      ]}
                    />
                    <Space size={6}>
                      <Button
                        size="small"
                        icon={<SwapOutlined rotate={90} />}
                        onClick={() => setTurnDesc((v) => !v)}
                        style={{ whiteSpace: 'nowrap' }}
                      >
                        {turnDesc ? t('倒序') : t('正序')}
                      </Button>
                      <Button
                        size="small"
                        onClick={() => setTurnDense((v) => !v)}
                        style={{ whiteSpace: 'nowrap' }}
                      >
                        {turnDense ? t('紧凑视图') : t('标准视图')}
                      </Button>
                    </Space>
                  </div>

                  {orderedTurns.map((turn) => {
                    const failed = turn.status >= 400 || !!turn.error;
                    const nodeLabel = turn.nodeName || turn.node || '';
                    const providerLabel = turn.providerName || turn.provider || '';
                    const isSelected = selected?.requestId === turn.requestId;
                    const inputBar = inputBarWidths(turn.inputTokens, turn.cachedTokens, maxTurnInput);

                    return (
                      <div key={turn.requestId} className={turn.subagent ? 'gw-turn-subagent' : undefined}>
                        <div
                          role="button"
                          tabIndex={0}
                          className={`gw-turn-card${isSelected ? ' gw-turn-card-selected' : ''}`}
                          onClick={() => setSelected(turnToRequestRow(turn, conversationId, convDetail?.title))}
                          onKeyDown={(e) => {
                            if (e.key !== 'Enter' && e.key !== ' ') return;
                            e.preventDefault();
                            setSelected(turnToRequestRow(turn, conversationId, convDetail?.title));
                          }}
                          style={{ padding: turnDense ? '8px 10px' : '10px 12px' }}
                        >
                          <div className="gw-turn-head">
                            <div className="gw-turn-head-left">
                              <Tag
                                color={turn.subagent ? 'purple' : 'blue'}
                                style={{ marginInlineEnd: 0, fontFamily: 'monospace', fontWeight: 600, flexShrink: 0 }}
                              >
                                {`T${turn.turn}`}
                              </Tag>
                              {turn.subagent ? (
                                <Tag color="purple" style={{ marginInlineEnd: 0, flexShrink: 0 }}>{t('子代理')}</Tag>
                              ) : null}
                              <Typography.Text strong className="gw-ellipsis" style={{ fontSize: 12.5, fontFamily: 'monospace' }}>
                                {turn.clientModel || turn.model || turn.requestId}
                              </Typography.Text>
                            </div>

                            <div className="gw-turn-head-right">
                              {turn.compactionDrop ? <Tag color="orange" style={{ marginInlineEnd: 0 }}>{t('压缩')}</Tag> : null}
                              {turn.truncated ? <TruncatedHint /> : null}
                              <Typography.Text type="secondary" style={{ fontSize: 11.5, fontFamily: 'monospace', whiteSpace: 'nowrap' }}>
                                {formatDurationMs(turn.durationMs)}
                              </Typography.Text>
                              <Tag color={failed ? 'red' : turn.status >= 300 ? 'orange' : 'green'} style={{ marginInlineEnd: 0, fontFamily: 'monospace' }}>
                                {turn.status || 'ERR'}
                              </Tag>
                            </div>
                          </div>

                          <div className="gw-turn-submeta">
                            {providerLabel || nodeLabel ? (
                              <span className="gw-ellipsis">{`${providerLabel}${providerLabel && nodeLabel ? '/' : ''}${nodeLabel}`}</span>
                            ) : null}
                            <span style={{ fontFamily: 'monospace', whiteSpace: 'nowrap' }}>{formatDateTime(turn.ts)}</span>
                            {turn.ttftMs ? (
                              <span style={{ fontFamily: 'monospace', whiteSpace: 'nowrap' }}>{`TTFT ${formatDurationMs(turn.ttftMs)}`}</span>
                            ) : null}
                            {turn.inWindow === false ? <Tag style={{ marginInlineEnd: 0, fontSize: 10 }}>{t('窗口外')}</Tag> : null}
                          </div>

                          {!turnDense ? (
                            <div className="gw-turn-foot">
                              <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap', fontFamily: 'monospace' }}>
                                <div
                                  aria-hidden="true"
                                  style={{
                                    width: 64,
                                    height: 5,
                                    borderRadius: 999,
                                    background: 'var(--gw-border)',
                                    overflow: 'hidden',
                                    display: 'flex',
                                    flexShrink: 0,
                                  }}
                                >
                                  {inputBar.total > 0 ? (
                                    <>
                                      {inputBar.cache > 0 ? (
                                        <div style={{ width: `${inputBar.cache}%`, background: '#13c2c2' }} />
                                      ) : null}
                                      {inputBar.fresh > 0 ? (
                                        <div style={{ width: `${inputBar.fresh}%`, background: '#1677ff' }} />
                                      ) : null}
                                    </>
                                  ) : null}
                                </div>
                                <span style={{ whiteSpace: 'nowrap' }}>{`${formatCount(turn.inputTokens)}/${formatCount(turn.outputTokens)} tok`}</span>
                                {turn.cachedTokens > 0 ? (
                                  <span style={{ color: '#0891b2', whiteSpace: 'nowrap' }}>{`${t('缓存')} ${formatCount(turn.cachedTokens)} (${inputBar.cachePct}%)`}</span>
                                ) : null}
                              </div>
                              {turn.error ? (
                                <Typography.Text type="danger" style={{ fontSize: 11.5 }}>
                                  {turn.error}
                                </Typography.Text>
                              ) : null}
                            </div>
                          ) : null}
                        </div>
                      </div>
                    );
                  })}

                  {!convLoading && allTurns.length === 0 ? (
                    <Typography.Text type="secondary">{t('暂无轮次数据')}</Typography.Text>
                  ) : null}
                  {!convLoading && allTurns.length > 0 && orderedTurns.length === 0 ? (
                    <Typography.Text type="secondary">{t('当前筛选下无匹配轮次')}</Typography.Text>
                  ) : null}
                </div>
              ) : null}
            </div>
          );
        })()
      ) : (
        <>
          <div
            data-role="requests-view-switch"
            style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}
          >
            <Segmented
              className="gw-segmented gw-segmented-prominent"
              block={isMobile}
              value={view}
              onChange={(val) => setView(val as 'requests' | 'conversations')}
              options={[
                { value: 'requests', label: t('请求') },
                { value: 'conversations', label: t('对话') },
              ]}
            />
          </div>

          {view === 'requests' ? (
            <>
              <div style={{ marginBottom: 12 }}>
                <KpiStrip
                  kpi={breakdown?.kpi}
                  previous={breakdown?.previous}
                  loading={loading}
                  failed={breakdownFailed}
                  onPivotErrors={() => setErrorsOnly(true)}
                  onPivotTruncated={() => setTruncated('1')}
                  onPivotEarlyFinish={() => setEarly(true)}
                />
              </div>

              {chartWindow ? (
                <div style={{ marginBottom: 12 }}>
                  <Space wrap style={{ marginBottom: 4 }}>
                    <Typography.Text strong>{t('会话趋势')}</Typography.Text>
                    {zoomStack.length > 1 ? (
                      <Button
                        size="small"
                        type="link"
                        icon={<RollbackOutlined />}
                        onClick={() => setZoomStack((stack) => stack.slice(0, -1))}
                      >
                        {t('返回上级视图')}
                      </Button>
                    ) : null}
                    {zoomStack.length > 0 ? (
                      <IconAction
                        size="small"
                        type="link"
                        label={t('清除缩放')}
                        icon={<CompressOutlined />}
                        onClick={() => setZoomStack([])}
                      />
                    ) : null}
                  </Space>
                  <SessionChart
                    points={series?.points ?? []}
                    from={chartWindow.from}
                    to={chartWindow.to}
                    bucket={chartWindow.bucket}
                    metric={metric}
                    onMetricChange={setMetric}
                    failed={seriesFailed}
                    onSelect={(b) => {
                      if (b === undefined) {
                        setZoomStack([]);
                      } else {
                        pushZoom({ from: b, to: b + chartWindow.bucket });
                      }
                    }}
                    onBrushRange={handleBrushRange}
                  />
                </div>
              ) : null}

              <div style={{ marginBottom: 12 }}>
                <BreakdownPanel
                  groupBy={groupBy}
                  onGroupByChange={setGroupBy}
                  data={breakdown ?? undefined}
                  loading={loading}
                  failed={breakdownFailed}
                  activeKey={activeBreakdownKey}
                  onSelectKey={handleBreakdownSelect}
                />
              </div>
            </>
          ) : null}

          {view === 'conversations' ? (
            <ConversationList
              conversations={conversations}
              ungroupedCount={ungroupedCount}
              loading={convLoading}
              sort={conversationSort}
              onSortChange={setConversationSort}
              onSelectConversation={(id) => setConversationId(id)}
              onJumpRequests={() => setView('requests')}
            />
          ) : (
            <>
              {rows.map((r) => {
                const failed = r.status >= 400 || !!r.error;
                const classLabel = errorClassLabel(r);
                const keyLabel = gatewayKeyLabel(r);
                const retry = retryLabel(r);
                const captureLabel = bodyCaptureLabel(r);
                const routeLabel = r.route ? r.routeName || r.route : 'unrouted';
                const providerLabel = r.providerName || r.provider;
                const nodeLabel = r.node ? `/${r.nodeName || r.node}` : '';
                const ttftLabel = r.ttftMs && r.ttftMs > 0 ? ` · TTFT ${formatDurationMs(r.ttftMs)}` : '';
                const cachePct =
                  r.inputTokens > 0 && r.cachedTokens > 0
                    ? ` · Cache ${Math.min(100, Math.round((r.cachedTokens / r.inputTokens) * 100))}%`
                    : '';
                return (
                  <ListCard
                    key={r.requestId}
                    title={r.clientModel || r.model || r.requestId}
                    subtitle={`${formatDateTime(r.ts)} · ${routeLabel} · ${providerLabel}${nodeLabel} · ${r.durationMs}ms${ttftLabel} · ${formatCount(r.inputTokens)}/${formatCount(r.outputTokens)} tok${cachePct}${r.effort && r.effort !== 'none' ? ` · effort ${r.effort}` : ''}${keyLabel ? ` · ${keyLabel}` : ''}${classLabel ? ` · ${classLabel}` : ''}${r.error ? ` · ${r.error}` : ''}`}
                    tags={
                      <Space size={4}>
                        {r.truncated ? <TruncatedHint /> : null}
                        {captureLabel ? <Tag color="blue">{captureLabel}</Tag> : null}
                        {retry ? <Tag color="geekblue">{retry}</Tag> : null}
                        <Tag color={failed ? 'red' : r.status >= 300 ? 'orange' : 'green'}>{statusLabel(r)}</Tag>
                      </Space>
                    }
                    onClick={() => setSelected(r)}
                  />
                );
              })}
              {rows.length === 0 && !loading ? (
                <Typography.Text type="secondary">{t('没有会话')}</Typography.Text>
              ) : null}
            </>
          )}
        </>
      )}

      <RequestDetailDrawer
        request={selected}
        onClose={() => setSelected(null)}
        onFocusConversation={(id) => {
          setSelected(null);
          setConversationId(id);
        }}
      />

      <Modal
        title={t('捕获规则')}
        open={captureOpen}
        onCancel={() => setCaptureOpen(false)}
        footer={null}
        width={640}
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <Select
            allowClear
            showSearch
            optionFilterProp="label"
            placeholder={t('路由（留空表示全部）')}
            value={captureRoute || undefined}
            onChange={(value?: string) => setCaptureRoute(value ?? '')}
            options={config.routes.map((r) => ({ value: r.id, label: r.name }))}
            style={{ width: '100%' }}
          />
          <Input
            placeholder={t('客户端模型 glob（留空表示全部）')}
            value={captureModel}
            onChange={(e) => setCaptureModel(e.target.value)}
          />
          <Space wrap>
            <InputNumber
              min={1}
              max={1000}
              value={captureLimit}
              onChange={(v) => setCaptureLimit(Number(v ?? 1))}
              addonBefore={t('数量上限')}
            />
            <InputNumber
              min={1}
              max={3600}
              value={captureTTL}
              onChange={(v) => setCaptureTTL(Number(v ?? 1))}
              addonBefore={t('有效期（秒）')}
            />
          </Space>
          <Input
            placeholder={t('原因')}
            value={captureReason}
            onChange={(e) => setCaptureReason(e.target.value)}
          />
          <Button type="primary" loading={captureBusy} onClick={() => void startCapture()}>
            {t('开始捕获')}
          </Button>

          <Typography.Title level={5}>{t('活动规则')}</Typography.Title>
          {rules.length === 0 ? (
            <Typography.Text type="secondary">{t('没有活动规则')}</Typography.Text>
          ) : (
            rules.map((r) => (
              <Space key={r.id} style={{ display: 'flex', justifyContent: 'space-between' }}>
                <span>{`${entityLabel(r.route, labels.routes) || '*'} · ${entityLabel(r.node, labels.nodes) || '*'} · ${entityLabel(r.provider, labels.providers) || '*'} · ${r.clientModel || '*'} · ${r.reason} · ${r.used}/${r.limit}`}</span>
                <IconAction
                  size="small"
                  danger
                  label={t('删除')}
                  icon={<DeleteOutlined />}
                  onClick={() => void removeRule(r.id)}
                />
              </Space>
            ))
          )}
        </Space>
      </Modal>
    </ListPage>
  );
}
