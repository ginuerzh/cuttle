import { useState } from 'react';
import { Drawer, Empty, Popconfirm, Space, Switch, Tag, Typography, message } from 'antd';
import { DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons';
import { IconAction } from '../components/IconAction';
import { deleteNode, updateNode } from '../api/client';
import { translate as t } from '../i18n';
import type { ConfigResponse, Node } from '../api/types';
import { configLabels, entityLabel } from '../labels';
import { AddNodeModal, NodeForm } from './Edit';
import { ListCard } from '../components/ListCard';
import { ListPage } from '../components/ListPage';
import { useIsMobile } from '../components/useIsMobile';

export function NodesPage({
  config,
  onReload,
}: {
  config: ConfigResponse;
  onReload: () => Promise<void>;
}) {
  const isMobile = useIsMobile();
  const [editing, setEditing] = useState<Node | null>(null);
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);

  const labels = configLabels(config);
  const providerName = (id: string) => entityLabel(id, labels.providers);
  const keyName = (id: string) => entityLabel(id, labels.providerKeys);

  const toggle = async (n: Node, enabled: boolean) => {
    setBusy(n.id);
    try {
      await updateNode(n.id, {
        name: n.name,
        provider: n.provider,
        model: n.model,
        api: n.api,
        backup: n.backup,
        weight: n.weight,
        enabled,
      });
      await onReload();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(null);
    }
  };

  const remove = async (id: string) => {
    try {
      await deleteNode(id);
      message.success(t('已删除'));
      await onReload();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    }
  };



  return (
    <ListPage>
      <Space style={{ width: '100%', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          {t('节点')}
        </Typography.Title>
        <IconAction type="primary" label={t('添加')} icon={<PlusOutlined />} onClick={() => setAdding(true)} />
      </Space>
      <div style={{ marginTop: 12 }}>
        {config.nodes.length === 0 ? <Empty /> : config.nodes.map((n) => {
          return (
            <ListCard
              key={n.id}
              title={n.name}
              subtitle={[providerName(n.provider) || t('未连接'), n.model].filter(Boolean).join(' · ')}
              tags={
                <Space direction="vertical" align="end" size={2}>
                  <Tag>{n.api || 'auto'}</Tag>
                  {n.key ? <Tag color="blue">{keyName(n.key)}</Tag> : null}
                  {n.backup ? <Tag color="purple">backup</Tag> : null}
                  <Switch
                    size="small"
                    checked={n.enabled !== false}
                    disabled={busy === n.id}
                    onChange={(checked) => void toggle(n, checked)}
                    aria-label={t('切换 {name}', { name: n.name })}
                  />
                </Space>
              }
              actions={
                <>
                  <IconAction size="small" label={t('编辑')} icon={<EditOutlined />} onClick={() => setEditing(n)} />
                  <Popconfirm title={t('删除 {name}?', { name: n.name })} onConfirm={() => void remove(n.id)}>
                    <IconAction size="small" danger label={t('删除')} icon={<DeleteOutlined />} />
                  </Popconfirm>
                </>
              }
            />
          );
        })}
      </div>
      <Drawer
        open={!!editing}
        width={isMobile ? '100%' : 420}
        title={editing ? t('节点 · {name}', { name: editing.name }) : t('节点')}
        onClose={() => setEditing(null)}
        destroyOnClose
      >
        {editing ? (
          <NodeForm
            key={editing.id}
            node={editing}
            config={config}
            onSaved={async () => {
              setEditing(null);
              await onReload();
            }}
          />
        ) : null}
      </Drawer>
      <AddNodeModal
        open={adding}
        config={config}
        onClose={() => setAdding(false)}
        onDone={async () => {
          setAdding(false);
          await onReload();
        }}
        onError={(s) => message.error(s)}
      />
    </ListPage>
  );
}
