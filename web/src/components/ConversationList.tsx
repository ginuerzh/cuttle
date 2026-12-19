import type { KeyboardEvent } from 'react';
import { Alert, Empty, Select, Space, Spin, Tag, Typography } from 'antd';
import { RightOutlined } from '@ant-design/icons';
import type { ConversationSort, ConversationSummary } from '../api/types';
import { shortConversationId } from '../charts/conversationCurve';
import { formatCount } from '../format';
import { translate as t } from '../i18n';
import { formatDateTime } from '../time';

export function ConversationList({
  conversations,
  ungroupedCount,
  loading,
  sort = 'last_ts',
  onSortChange,
  onSelectConversation,
  onJumpRequests,
}: {
  conversations: ConversationSummary[];
  ungroupedCount: number;
  loading?: boolean;
  sort?: ConversationSort;
  onSortChange?: (sort: ConversationSort) => void;
  onSelectConversation: (conversationId: string) => void;
  onJumpRequests?: () => void;
}) {
  const maxPeak = Math.max(1, ...conversations.map((c) => c.peakInput || 0));

  return (
    <div
      style={{
        border: '1px solid var(--gw-border)',
        borderRadius: 10,
        background: 'var(--gw-surface)',
        overflow: 'hidden',
      }}
    >
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          flexWrap: 'wrap',
          gap: 8,
          padding: '10px 14px',
          borderBottom: '1px solid var(--gw-border)',
        }}
      >
        <Space size={8} wrap>
          <Typography.Text strong style={{ fontSize: 13 }}>
            {t('多轮对话列表')}
          </Typography.Text>
          <Tag style={{ marginInlineEnd: 0, fontFamily: 'monospace' }}>{conversations.length}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('点击任意对话查看详情')}
          </Typography.Text>
        </Space>

        {onSortChange ? (
          <div style={{ display: 'flex', alignItems: 'center', gap: 6, flexShrink: 0 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
              {t('排序')}
            </Typography.Text>
            <Select<ConversationSort>
              size="small"
              value={sort}
              onChange={onSortChange}
              style={{ width: 132 }}
              options={[
                { value: 'last_ts', label: t('最近活跃') },
                { value: 'input_tokens', label: t('输入 Token') },
                { value: 'turns', label: t('轮次数') },
                { value: 'errors', label: t('错误数') },
              ]}
            />
          </div>
        ) : null}
      </div>

      {ungroupedCount > 0 ? (
        <Alert
          type="info"
          showIcon
          banner
          message={
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <span>{t('另有 {count} 条未携带会话标识的独立请求未归组', { count: formatCount(ungroupedCount) })}</span>
              {onJumpRequests ? (
                <Typography.Link
                  style={{ fontSize: 12, whiteSpace: 'nowrap', flexShrink: 0 }}
                  onClick={onJumpRequests}
                >
                  {t('去请求流查看 →')}
                </Typography.Link>
              ) : null}
            </div>
          }
        />
      ) : null}

      {loading ? (
        <div style={{ padding: 32, textAlign: 'center' }}>
          <Spin />
        </div>
      ) : conversations.length === 0 ? (
        <div style={{ padding: 32 }}>
          <Empty description={t('当前窗口内暂无多轮对话')} />
        </div>
      ) : (
        <div>
          {conversations.map((conv) => {
            const shortId = shortConversationId(conv.conversationId);
            const hasTitle = Boolean(conv.title && conv.title.trim());
            const displayTitle = hasTitle ? (conv.title as string) : shortId;
            const hitPct = Math.round((conv.cacheHitRate || 0) * 100);
            const peakPct = Math.min(100, Math.round(((conv.peakInput || 0) / maxPeak) * 100));
            const dotColor =
              conv.errors > 0
                ? 'var(--gw-danger, #dc2626)'
                : conv.compactions > 0
                  ? 'var(--gw-warning, #d97706)'
                  : 'var(--gw-success, #16a34a)';

            const handleKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
              if (e.key !== 'Enter' && e.key !== ' ') return;
              e.preventDefault();
              onSelectConversation(conv.conversationId);
            };

            return (
              <div
                key={conv.conversationId}
                role="button"
                tabIndex={0}
                className="gw-conv-row"
                onClick={() => onSelectConversation(conv.conversationId)}
                onKeyDown={handleKeyDown}
              >
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ display: 'flex', alignItems: 'flex-start', gap: 8 }}>
                    <span
                      aria-hidden="true"
                      style={{
                        width: 8,
                        height: 8,
                        borderRadius: '50%',
                        background: dotColor,
                        marginTop: 6,
                        flexShrink: 0,
                      }}
                    />
                    <div style={{ minWidth: 0, flex: 1 }}>
                      <div
                        className="gw-clamp-2"
                        title={displayTitle}
                        style={{
                          fontSize: 13.5,
                          fontWeight: 600,
                          lineHeight: 1.4,
                          color: 'var(--gw-text)',
                        }}
                      >
                        {displayTitle}
                      </div>
                      <div
                        style={{
                          marginTop: 6,
                          display: 'flex',
                          flexWrap: 'wrap',
                          alignItems: 'center',
                          gap: '4px 6px',
                          fontSize: 11,
                        }}
                      >
                        {hasTitle ? (
                          <Tag style={{ marginInlineEnd: 0, fontFamily: 'monospace', fontSize: 11 }}>{shortId}</Tag>
                        ) : null}
                        {conv.clientModel ? (
                          <Tag style={{ marginInlineEnd: 0, fontFamily: 'monospace', fontSize: 11 }}>
                            {conv.clientModel}
                          </Tag>
                        ) : null}
                        {conv.client ? (
                          <Tag style={{ marginInlineEnd: 0, fontSize: 11 }}>{conv.client}</Tag>
                        ) : null}
                        {conv.lastNodeName || conv.lastNode ? (
                          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                            {conv.lastNodeName || conv.lastNode}
                          </Typography.Text>
                        ) : null}
                        {conv.distinctNodes > 1 ? (
                          <Tag color="blue" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                            {`${t('多节点')} (${conv.distinctNodes})`}
                          </Tag>
                        ) : null}
                        {conv.compactions > 0 ? (
                          <Tag color="orange" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                            {`${t('压缩')} ×${conv.compactions}`}
                          </Tag>
                        ) : null}
                        {conv.errors > 0 ? (
                          <Tag color="red" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                            {`${t('错误')} ${conv.errors}`}
                          </Tag>
                        ) : null}
                      </div>
                    </div>
                  </div>
                </div>

                <div
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    flexWrap: 'wrap',
                    gap: '8px 20px',
                    flexShrink: 0,
                    paddingLeft: 16,
                  }}
                >
                  <div style={{ minWidth: 68 }}>
                    <div style={{ fontSize: 11, color: 'var(--gw-text-muted)' }}>{t('轮次')}</div>
                    <div style={{ fontSize: 12.5, fontWeight: 600, fontFamily: 'monospace', whiteSpace: 'nowrap' }}>
                      {`${conv.turns} ${t('轮')}`}
                      {conv.subagentTurns > 0 ? (
                        <span style={{ fontWeight: 400, fontSize: 11, color: 'var(--gw-text-muted)', marginLeft: 4 }}>
                          {`(${t('主')} ${conv.mainTurns} / ${t('子')} ${conv.subagentTurns})`}
                        </span>
                      ) : null}
                    </div>
                  </div>

                  <div style={{ minWidth: 108 }}>
                    <div style={{ fontSize: 11, color: 'var(--gw-text-muted)' }}>{`${t('峰值')} / ${t('输入')}`}</div>
                    <div style={{ fontSize: 12.5, fontWeight: 600, fontFamily: 'monospace', whiteSpace: 'nowrap' }}>
                      {formatCount(conv.peakInput)}
                      <span style={{ fontWeight: 400, fontSize: 11, color: 'var(--gw-text-muted)', marginLeft: 4 }}>
                        {`/ ${formatCount(conv.inputTokens)}`}
                      </span>
                    </div>
                    <div
                      aria-hidden="true"
                      style={{
                        width: '100%',
                        height: 4,
                        borderRadius: 999,
                        background: 'var(--gw-border)',
                        marginTop: 3,
                        overflow: 'hidden',
                      }}
                    >
                      <div
                        style={{
                          width: `${peakPct}%`,
                          height: '100%',
                          borderRadius: 999,
                          background: 'var(--gw-info, #2563eb)',
                        }}
                      />
                    </div>
                  </div>

                  <div style={{ minWidth: 56, textAlign: 'right' }}>
                    <div style={{ fontSize: 11, color: 'var(--gw-text-muted)' }}>{t('缓存命中')}</div>
                    <div style={{ fontSize: 12.5, fontWeight: 600, fontFamily: 'monospace', color: '#0891b2' }}>
                      {`${hitPct}%`}
                    </div>
                  </div>

                  <div style={{ minWidth: 96, textAlign: 'right' }}>
                    <div style={{ fontSize: 11, color: 'var(--gw-text-muted)' }}>{t('最近活跃')}</div>
                    <div style={{ fontSize: 11, color: 'var(--gw-text-muted)', whiteSpace: 'nowrap' }}>
                      {formatDateTime(conv.lastTs)}
                    </div>
                  </div>

                  <RightOutlined style={{ fontSize: 12, color: 'var(--gw-text-muted)' }} />
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
