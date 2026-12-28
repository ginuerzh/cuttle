import { useEffect, useState } from 'react';
import { CopyOutlined } from '@ant-design/icons';
import { Button, Collapse, Descriptions, Drawer, Segmented, Space, Table, Tag, Tree, Typography, message } from 'antd';
import type { DataNode } from 'antd/es/tree';
import { getRequest } from '../api/client';
import type { RequestRow } from '../api/types';
import { isTruncated } from '../capture';
import { shortConversationId } from '../charts/conversationCurve';
import { formatCount } from '../format';
import { initialExpandedKeys, lookupPathValue, parsePreview, STRING_PREVIEW_LENGTH, toTreeData } from '../jsonTree';
import { translate as t } from '../i18n';
import { errorClassLabel, statusLabel } from '../requestLabels';
import { formatDateTime, formatDurationMs } from '../time';
import { useIsMobile } from './useIsMobile';
import { IconAction } from './IconAction';
import { StatusHint, TruncatedHint } from './statusIcons';

type PreviewMode = 'raw' | 'tree';

const previewBox = {
  maxHeight: 220,
  overflow: 'auto' as const,
  background: 'var(--gw-surface)',
  border: '1px solid var(--gw-border)',
  borderRadius: 6,
  fontSize: 12,
};

function nodeTitle(node: DataNode, value: unknown): React.ReactNode {
  // DataNode.title is a ReactNode in antd's types, but jsonTree only ever
  // emits strings; a function title (not produced here) has no text to wrap.
  if (typeof node.title === 'function') return null;
  const path = String(node.key);
  if (path !== 'root' && !path.startsWith('$')) return node.title;
  // The `root` key wraps the whole value; child keys are escaped paths.
  const full = lookupPathValue(value, path === 'root' ? '$' : path);
  if (typeof full !== 'string' || full.length <= STRING_PREVIEW_LENGTH) return node.title;
  return <span title={full}>{node.title as string}</span>;
}

function Preview({
  label,
  text,
  truncated,
  isSSE,
}: {
  label: string;
  text?: string;
  truncated?: boolean;
  isSSE?: boolean;
}) {
  const [mode, setMode] = useState<PreviewMode>('tree');
  if (!text) return null;
  const parsed = parsePreview(text, !!isSSE);
  const parseable = parsed !== undefined;
  const effectiveMode = parseable ? mode : 'raw';

  const rawBody = (
    <pre
      style={{
        margin: 0,
        padding: 8,
        whiteSpace: 'pre-wrap',
        wordBreak: 'break-all',
        ...previewBox,
      }}
    >
      {text}
    </pre>
  );

  return (
    <Collapse
      style={{ marginBottom: 12 }}
      items={[
        {
          key: label,
          label: (
            <Space size={8}>
              <Typography.Text strong>{label}</Typography.Text>
              {truncated ? <TruncatedHint /> : null}
              {parseable ? (
                <Segmented
                  size="small"
                  value={mode}
                  onChange={(v) => setMode(v as PreviewMode)}
                  options={[
                    { value: 'raw', label: t('原文') },
                    { value: 'tree', label: t('结构') },
                  ]}
                />
              ) : null}
            </Space>
          ),
          children:
            effectiveMode === 'tree' && parsed !== undefined ? (
              <div
                style={{
                  padding: 8,
                  ...previewBox,
                }}
              >
                <Tree
                  showLine={false}
                  blockNode
                  treeData={toTreeData(parsed)}
                  defaultExpandedKeys={initialExpandedKeys(parsed)}
                  titleRender={(node) => nodeTitle(node, parsed)}
                />
              </div>
            ) : (
              rawBody
            ),
        },
      ]}
    />
  );
}

/**
 * One header direction (request or response) from a capture. Both sides are
 * rendered over the sorted union of keys as a single value column: a row whose
 * two sides agree costs one line, and a row that differs stacks the before
 * value above the after value, the second painted with the warning colour.
 * A missing side prints a dash instead of disappearing, so an injected or
 * stripped header reads as a change. With only one side populated the headers
 * render as a flat list, which keeps older captures (one map only) readable.
 * A direction with neither map, or with no keys at all, is hidden.
 */
export function HeaderDirection({
  beforeLabel,
  afterLabel,
  before,
  after,
}: {
  beforeLabel: string;
  afterLabel: string;
  before?: Record<string, string>;
  after?: Record<string, string>;
}) {
  const hasBefore = before !== undefined;
  const hasAfter = after !== undefined;
  if (!hasBefore && !hasAfter) return null;

  const keys = Array.from(new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})]));
  if (keys.length === 0) return null;

  const byKey = (a: [string, string], b: [string, string]) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0);

  if (!hasBefore || !hasAfter) {
    const single = (hasBefore ? before : after) ?? {};
    return (
      <Descriptions size="small" column={1} bordered>
        {Object.entries(single)
          .sort(byKey)
          .map(([key, value]) => (
            <Descriptions.Item key={key} label={key}>
              <Typography.Text code style={{ wordBreak: 'break-all' }}>{value}</Typography.Text>
            </Descriptions.Item>
          ))}
      </Descriptions>
    );
  }

  const rows = keys.sort().map((name) => ({ name, before: before?.[name], after: after?.[name] }));
  const line = (value: string | undefined, label: string, warn: boolean) => (
    <div title={label}>
      <Typography.Text
        code
        style={{ wordBreak: 'break-all', ...(warn ? { color: 'var(--gw-warning)' } : null) }}
      >
        {value ?? '—'}
      </Typography.Text>
    </div>
  );
  return (
    <Table
      size="small"
      bordered
      showHeader={false}
      pagination={false}
      rowKey="name"
      dataSource={rows}
      columns={[
        {
          title: '',
          dataIndex: 'name',
          key: 'name',
          render: (value: string) => (
            <Typography.Text code style={{ wordBreak: 'break-all' }}>{value}</Typography.Text>
          ),
        },
        {
          title: '',
          key: 'value',
          render: (_: unknown, row: (typeof rows)[number]) =>
            row.before === row.after
              ? line(row.after, afterLabel, false)
              : (
                  <>
                    {line(row.before, beforeLabel, false)}
                    {line(row.after, afterLabel, true)}
                  </>
                ),
        },
      ]}
    />
  );
}

async function copyID(id: string) {
  try {
    await navigator.clipboard.writeText(id);
    message.success(t('已复制'));
  } catch {
    message.error(t('复制失败'));
  }
}

/** How many rows a direction draws: the union of both maps' keys. */
const headerCount = (a?: Record<string, string>, b?: Record<string, string>) =>
  new Set([...Object.keys(a ?? {}), ...Object.keys(b ?? {})]).size;

/** One request's full detail; shared by the Sessions page and the monitor panel. */
export function RequestDetail({ request, onFocusConversation }: { request: RequestRow; onFocusConversation?: (conversationId: string) => void }) {
  const cap = request.capture;
  const requestCount = headerCount(cap?.requestHeaders, cap?.requestHeadersForwarded);
  const responseCount = headerCount(cap?.responseHeadersOriginal, cap?.responseHeaders);
  const headerPanels = [
    ...(requestCount > 0
      ? [{
          key: 'request',
          label: `${t('请求头')} (${requestCount})`,
          extra: isTruncated(cap, 'headerSnapshot') ? <TruncatedHint /> : null,
          children: (
            <HeaderDirection
              beforeLabel={t('客户端发送')}
              afterLabel={t('转发到上游')}
              before={cap?.requestHeaders}
              after={cap?.requestHeadersForwarded}
            />
          ),
        }]
      : []),
    ...(responseCount > 0
      ? [{
          key: 'response',
          label: `${t('响应头')} (${responseCount})`,
          extra: isTruncated(cap, 'headerSnapshot') ? <TruncatedHint /> : null,
          children: (
            <HeaderDirection
              beforeLabel={t('上游返回')}
              afterLabel={t('返回客户端')}
              before={cap?.responseHeadersOriginal}
              after={cap?.responseHeaders}
            />
          ),
        }]
      : []),
  ];
  const attempts = request.attempts ?? [];
  const hasPreview = !!(
    cap?.requestOriginal ||
    cap?.requestRewritten ||
    cap?.responseOriginal ||
    cap?.responseRewritten ||
    cap?.sseFirstOriginal ||
    cap?.sseFirstRewritten ||
    cap?.sseLastOriginal ||
    cap?.sseLastRewritten
  );

  return (
    <>
      <Descriptions size="small" column={1} bordered>
        <Descriptions.Item label="requestId">
          <Space>
            <span>{request.requestId}</span>
            <IconAction size="small" label={t('复制')} icon={<CopyOutlined />} onClick={() => void copyID(request.requestId)} />
          </Space>
        </Descriptions.Item>
        <Descriptions.Item label="sid">{request.sid}</Descriptions.Item>
        {request.conversationId ? (
          <Descriptions.Item label={t('所属对话')}>
            <Space wrap size={6}>
              {request.conversationTitle ? (
                <Typography.Text strong>{request.conversationTitle}</Typography.Text>
              ) : null}
              <Typography.Text code>{shortConversationId(request.conversationId)}</Typography.Text>
              {onFocusConversation ? (
                <Button
                  type="link"
                  size="small"
                  style={{ paddingInline: 0 }}
                  onClick={() => onFocusConversation(request.conversationId!)}
                >
                  {t('查看整段对话')}
                </Button>
              ) : null}
            </Space>
          </Descriptions.Item>
        ) : null}
        <Descriptions.Item label={t('时间')}>{formatDateTime(request.ts)}</Descriptions.Item>
        <Descriptions.Item label="route">{request.routeName || request.route || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('请求密钥')}>
          {request.gatewayKeyName || request.gatewayKey || '—'}
        </Descriptions.Item>
        <Descriptions.Item label="provider">{request.providerName || request.provider || '—'}</Descriptions.Item>
        <Descriptions.Item label="node">{request.nodeName || request.node || '—'}</Descriptions.Item>
        <Descriptions.Item label="client model">{request.clientModel || '—'}</Descriptions.Item>
        <Descriptions.Item label="provider model">{request.model}</Descriptions.Item>
        {request.subagent ? (
          <Descriptions.Item label={t('标记来源')}>
            <Space size={6}>
              <StatusHint name="subagent" />
              {request.subagentSource ? (
                <Typography.Text type="secondary">{request.subagentSource}</Typography.Text>
              ) : null}
            </Space>
          </Descriptions.Item>
        ) : null}
        <Descriptions.Item label="effort">
          {request.effort && request.effort !== 'none' ? request.effort : '—'}
        </Descriptions.Item>
        <Descriptions.Item label={t('入站协议')}>{request.inboundProtocol || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('上游协议')}>{request.protocol || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('请求路径')}>
          {`${request.method || '—'} ${request.uri || '—'}`}
        </Descriptions.Item>
        <Descriptions.Item label="client ip">{request.clientIp || '—'}</Descriptions.Item>
        <Descriptions.Item label="user agent">{request.userAgent || '—'}</Descriptions.Item>
        <Descriptions.Item label="upstream">{request.upstream || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('错误阶段')}>{request.errorStage || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('错误方向')}>{request.errorDirection || '—'}</Descriptions.Item>
        <Descriptions.Item label={t('错误分类')}>{errorClassLabel(request) || '—'}</Descriptions.Item>
        <Descriptions.Item label="SSE phase / index">
          {request.ssePhase ? `${request.ssePhase} / ${request.eventIndex ?? 0}` : '— / —'}
        </Descriptions.Item>
        <Descriptions.Item label="status / error">
          <Typography.Text type={request.error || request.status >= 400 ? 'danger' : undefined}>
            {`${statusLabel(request)}${request.clientStatus && request.clientStatus !== request.status ? ` (client ${request.clientStatus})` : ''} ${request.error || ''}`}
          </Typography.Text>
        </Descriptions.Item>
        <Descriptions.Item label={t('耗时')}>{`${request.durationMs} ms`}</Descriptions.Item>
        <Descriptions.Item label="retries">{request.retries ?? 0}</Descriptions.Item>
        <Descriptions.Item label="tokens">
          {t('入 {input} · 出 {output} · 缓存 {cached}', {
            input: formatCount(request.inputTokens),
            output: formatCount(request.outputTokens),
            cached: formatCount(request.cachedTokens),
          })}
        </Descriptions.Item>
        <Descriptions.Item label="bytes">
          {`${request.bytesIn} in / ${request.bytesOut} out`}
        </Descriptions.Item>
        <Descriptions.Item label="stream">{request.stream ? t('是') : t('否')}</Descriptions.Item>
        <Descriptions.Item label={t('流式终止')}>
          {request.stream ? (
            <Space size={4}>
              <span>{`${request.finishReason || '—'} / done=${request.sawDone ? t('是') : t('否')}`}</span>
              {request.truncated ? <TruncatedHint /> : null}
            </Space>
          ) : (
            '—'
          )}
        </Descriptions.Item>
      </Descriptions>

      {attempts.length > 0 ? (
        <>
          <Typography.Title level={5} style={{ marginTop: 20 }}>
            {t('上游尝试')}
          </Typography.Title>
          <Descriptions size="small" column={1} bordered style={{ marginBottom: 12 }}>
            {attempts.map((attempt) => (
              <Descriptions.Item
                key={`${attempt.requestId}:${attempt.attempt}`}
                label={`#${attempt.attempt + 1}`}
              >
                <div style={{ wordBreak: 'break-word' }}>
                  <Tag color={attempt.status === 0 || attempt.status >= 400 ? 'red' : attempt.status >= 300 ? 'orange' : 'green'}>
                    {attempt.status === 0 ? t('连接失败') : attempt.status}
                  </Tag>
                  {attempt.error || '—'}
                </div>
                <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12 }}>
                  {`${formatDurationMs(attempt.durationMs)} · ${attempt.routeName || attempt.route || 'unrouted'} · ${attempt.providerName || attempt.provider || '—'}${attempt.node ? `/${attempt.nodeName || attempt.node}` : ''}`}
                </Typography.Text>
              </Descriptions.Item>
            ))}
          </Descriptions>
        </>
      ) : null}

      <Typography.Title level={5} style={{ marginTop: 20 }}>
        {t('捕获详情')}
      </Typography.Title>
      {cap ? (
        <>
          <Descriptions size="small" column={1} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item label={t('原因')}>{cap.reason || '—'}</Descriptions.Item>
            {cap.captureOrigin ? (
              <Descriptions.Item label={t('捕获来源')}>
                <Typography.Text code>{cap.captureOrigin}</Typography.Text>
              </Descriptions.Item>
            ) : null}
            {cap.sseRetention ? (
              <Descriptions.Item label={t('SSE 留存')}>
                <Typography.Text code>{cap.sseRetention}</Typography.Text>
              </Descriptions.Item>
            ) : null}
            <Descriptions.Item label={t('创建时间')}>{formatDateTime(cap.createdAt)}</Descriptions.Item>
            <Descriptions.Item label={t('事件数')}>{cap.sseEvents ?? 0}</Descriptions.Item>
            <Descriptions.Item label="sha256">
              <Typography.Text code>{`${cap.requestSha256 || '—'} / ${cap.responseSha256 || '—'}`}</Typography.Text>
            </Descriptions.Item>
          </Descriptions>
          {headerPanels.length > 0 ? (
            <Collapse style={{ marginBottom: 12 }} items={headerPanels} />
          ) : null}
          {hasPreview ? (
            <>
              <Preview key={`${request.requestId}:requestOriginal`} label={t('原始请求')} text={cap.requestOriginal} truncated={isTruncated(cap, 'requestOriginal')} />
              <Preview key={`${request.requestId}:requestRewritten`} label={t('改写后请求')} text={cap.requestRewritten} truncated={isTruncated(cap, 'requestRewritten')} />
              <Preview key={`${request.requestId}:responseOriginal`} label={t('原始响应')} text={cap.responseOriginal} truncated={isTruncated(cap, 'responseOriginal')} />
              <Preview key={`${request.requestId}:responseRewritten`} label={t('改写后响应')} text={cap.responseRewritten} truncated={isTruncated(cap, 'responseRewritten')} />
              <Preview key={`${request.requestId}:sseFirstOriginal`} label={t('SSE 首事件（原始）')} text={cap.sseFirstOriginal} truncated={isTruncated(cap, 'sseFirstOriginal')} isSSE />
              <Preview key={`${request.requestId}:sseFirstRewritten`} label={t('SSE 首事件（改写后）')} text={cap.sseFirstRewritten} truncated={isTruncated(cap, 'sseFirstRewritten')} isSSE />
              <Preview key={`${request.requestId}:sseLastOriginal`} label={t('SSE 末事件（原始）')} text={cap.sseLastOriginal} truncated={isTruncated(cap, 'sseLastOriginal')} isSSE />
              <Preview key={`${request.requestId}:sseLastRewritten`} label={t('SSE 末事件（改写后）')} text={cap.sseLastRewritten} truncated={isTruncated(cap, 'sseLastRewritten')} isSSE />
            </>
          ) : (
            <Typography.Text type="secondary">{t('预览为空')}</Typography.Text>
          )}
        </>
      ) : (
        <Typography.Text type="secondary">{t('无捕获数据')}</Typography.Text>
      )}
    </>
  );
}

/**
 * Detail drawer that loads the full row (including capture data) on open. The
 * list row is shown immediately so switching requests never flashes empty.
 */
export function RequestDetailDrawer({
  request,
  onClose,
  onFocusConversation,
}: {
  request: RequestRow | Pick<RequestRow, 'requestId'> | null;
  onClose: () => void;
  onFocusConversation?: (conversationId: string) => void;
}) {
  const isMobile = useIsMobile();
  const preview = request && 'ts' in request ? request : null;
  const [detail, setDetail] = useState<RequestRow | null>(preview);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setDetail(preview);
    setFailed(false);
    if (!request) return;
    let active = true;
    getRequest(request.requestId)
      .then((full) => {
        if (active) setDetail(full);
      })
      .catch((err) => {
        if (!active) return;
        setFailed(true);
        message.error(err instanceof Error ? err.message : String(err));
      });
    return () => {
      active = false;
    };
  }, [request, preview]);

  return (
    <Drawer
      width={isMobile ? '100%' : 560}
      title={t('会话详情')}
      open={!!request}
      onClose={onClose}
      destroyOnClose
    >
      {detail ? <RequestDetail request={detail} onFocusConversation={onFocusConversation} /> :
        <Typography.Text type="secondary">{failed ? t('请求详情加载失败') : t('加载中…')}</Typography.Text>}
    </Drawer>
  );
}
