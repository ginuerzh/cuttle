import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert as AntAlert,
  Badge,
  Button,
  Checkbox,
  Input,
  InputNumber,
  Modal,
  Popover,
  Select,
  Space,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  CameraOutlined,
  CompressOutlined,
  DeleteOutlined,
  FilterOutlined,
  ReloadOutlined,
  RollbackOutlined,
} from '@ant-design/icons';
import {
  createCaptureRule,
  deleteCaptureRule,
  getAlerts,
  getBreakdown,
  getRequests,
  getSeries,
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
  GatewayKey,
  RequestRow,
  SeriesResponse,
  SessionChartMetric,
  TimeRange,
} from '../api/types';
import { BreakdownPanel } from '../components/BreakdownPanel';
import { IconAction } from '../components/IconAction';
import { KpiStrip } from '../components/KpiStrip';
import { ListCard } from '../components/ListCard';
import { ListPage } from '../components/ListPage';
import { RequestDetailDrawer } from '../components/RequestDetail';
import { SessionChart } from '../components/SessionChart';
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

  const [alerts, setAlerts] = useState<Alert[]>([]);
  const [rows, setRows] = useState<RequestRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<RequestRow | null>(null);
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
        placeholder={t('子代理')}
        aria-label={t('子代理')}
        value={subagent || undefined}
        onChange={(value?: string) => setSubagent(value ?? '')}
        options={[
          { value: '1', label: t('是') },
          { value: '0', label: t('否') },
        ]}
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
      <Select
        size="small"
        allowClear
        placeholder={t('截断')}
        aria-label={t('截断')}
        value={truncated || undefined}
        onChange={(value?: string) => setTruncated(value ?? '')}
        options={[
          { value: '1', label: t('是') },
          { value: '0', label: t('否') },
        ]}
        style={{ width: '100%' }}
      />
      <Space wrap>
        <Checkbox checked={errorsOnly} onChange={(e) => setErrorsOnly(e.target.checked)}>
          {t('仅错误')}
        </Checkbox>
        <Checkbox checked={capturedOnly} onChange={(e) => setCapturedOnly(e.target.checked)}>
          {t('仅捕获正文')}
        </Checkbox>
        <Checkbox checked={early} onChange={(e) => setEarly(e.target.checked)}>
          {t('仅早停')}
        </Checkbox>
      </Space>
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
          style={{ width: isMobile ? '100%' : 140 }}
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
          style={{ width: isMobile ? '100%' : 160 }}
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
          style={{ width: isMobile ? '100%' : 140 }}
        />
        <Input
          size="small"
          placeholder="client model"
          value={clientModelInput}
          onChange={(e) => setClientModelInput(e.target.value)}
          style={{ width: isMobile ? '100%' : 160 }}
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
        <Typography.Text type="secondary">{t('{count} 条', { count: rows.length })}</Typography.Text>
      </div>

      {activeChips.length > 0 ? (
        <div data-role="active-filter-chips" style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 12, alignItems: 'center' }}>
          {activeChips.map((chip) => (
            <Tag
              key={chip.id}
              data-chip={chip.id}
              closable
              color="blue"
              onClose={(e) => {
                e.preventDefault();
                chip.onClear();
              }}
            >
              {chip.label}
            </Tag>
          ))}
          <Button type="link" size="small" onClick={clearAllFilters} style={{ paddingInline: 4 }}>
            {t('清空全部')}
          </Button>
        </div>
      ) : null}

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

      <RequestDetailDrawer request={selected} onClose={() => setSelected(null)} />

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
