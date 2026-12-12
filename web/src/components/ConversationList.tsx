import { Alert, Empty, Select, Space, Spin, Tag, Typography } from 'antd';
import type { ConversationSort, ConversationSummary } from '../api/types';
import { shortConversationId } from '../charts/conversationCurve';
import { formatCount } from '../format';
import { translate as t } from '../i18n';
import { formatDateTime } from '../time';
import { ListCard } from './ListCard';

export function ConversationList({
  conversations,
  ungroupedCount,
  loading,
  sort = 'last_ts',
  onSortChange,
  onSelectConversation,
}: {
  conversations: ConversationSummary[];
  ungroupedCount: number;
  loading?: boolean;
  sort?: ConversationSort;
  onSortChange?: (sort: ConversationSort) => void;
  onSelectConversation: (conversationId: string) => void;
}) {
  return (
    <div>
      {onSortChange ? (
        <div style={{ display: 'flex', justifyContent: 'flex-end', alignItems: 'center', marginBottom: 8, gap: 8 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t('排序')}
          </Typography.Text>
          <Select<ConversationSort>
            size="small"
            value={sort}
            onChange={onSortChange}
            style={{ width: 140 }}
            options={[
              { value: 'last_ts', label: t('最近活跃') },
              { value: 'input_tokens', label: t('输入 Token') },
              { value: 'turns', label: t('轮次数') },
              { value: 'errors', label: t('错误数') },
            ]}
          />
        </div>
      ) : null}

      {ungroupedCount > 0 ? (
        <Alert
          type="info"
          showIcon
          banner
          style={{ marginBottom: 8 }}
          message={t('另有 {count} 条未携带会话标识的独立请求未归组', { count: formatCount(ungroupedCount) })}
        />
      ) : null}

      {loading ? (
        <div style={{ padding: 24, textAlign: 'center' }}>
          <Spin />
        </div>
      ) : conversations.length === 0 ? (
        <Empty description={t('当前窗口内暂无多轮对话')} />
      ) : (
        conversations.map((conv) => {
          const shortId = shortConversationId(conv.conversationId);
          const hasTitle = Boolean(conv.title && conv.title.trim());
          const hitPct = `${Math.round((conv.cacheHitRate || 0) * 100)}%`;
          const metaParts: string[] = [
            `${conv.turns} ${t('轮')}${conv.subagentTurns > 0 ? ` (${t('主')} ${conv.mainTurns} / ${t('子')} ${conv.subagentTurns})` : ''}`,
            `${t('输入')} ${formatCount(conv.inputTokens)}`,
            `${t('峰值')} ${formatCount(conv.peakInput)}`,
            `${t('缓存命中')} ${hitPct}`,
          ];
          if (conv.client) metaParts.push(conv.client);
          if (conv.clientModel) metaParts.push(conv.clientModel);
          if (conv.lastNodeName || conv.lastNode) metaParts.push(conv.lastNodeName || conv.lastNode || '');
          metaParts.push(formatDateTime(conv.lastTs));

          return (
            <ListCard
              key={conv.conversationId}
              onClick={() => onSelectConversation(conv.conversationId)}
              title={
                <Space size={6} wrap>
                  <span>{hasTitle ? conv.title : shortId}</span>
                  {hasTitle ? (
                    <Tag style={{ marginInlineEnd: 0, fontFamily: 'monospace' }}>{shortId}</Tag>
                  ) : null}
                </Space>
              }
              subtitle={metaParts.join(' · ')}
              tags={
                <Space size={4} wrap>
                  {conv.distinctNodes > 1 ? (
                    <Tag color="blue">{`${t('多节点')} (${conv.distinctNodes})`}</Tag>
                  ) : null}
                  {conv.compactions > 0 ? (
                    <Tag color="orange">{`${t('压缩')} ×${conv.compactions}`}</Tag>
                  ) : null}
                  {conv.errors > 0 ? (
                    <Tag color="red">{`${t('错误')} ${conv.errors}`}</Tag>
                  ) : null}
                </Space>
              }
            />
          );
        })
      )}
    </div>
  );
}
