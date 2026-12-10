import { useEffect, useState } from 'react';
import { Drawer, Empty, Popconfirm, Space, Tag, Typography, message } from 'antd';
import { DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons';
import { IconAction } from '../components/IconAction';
import { deleteRoute, getRouteHealth } from '../api/client';
import { translate as t } from '../i18n';
import type { ConfigResponse, Route, RouteHealth } from '../api/types';
import { configLabels, entityLabel } from '../labels';
import { AddRouteModal, RouteForm } from './Edit';
import { ListCard } from '../components/ListCard';
import { ListPage } from '../components/ListPage';
import { useIsMobile } from '../components/useIsMobile';

export function RoutesPage({ config, onReload }: { config: ConfigResponse; onReload: () => Promise<void> }) {
  const isMobile = useIsMobile();
  const [editing, setEditing] = useState<Route | null>(null);
  const [adding, setAdding] = useState(false);
  const [health, setHealth] = useState<RouteHealth[]>([]);

  useEffect(() => {
    let cancelled = false;
    const load = () => {
      getRouteHealth()
        .then((rows) => {
          if (!cancelled) setHealth(rows);
        })
        .catch(() => {
          if (!cancelled) setHealth([]);
        });
    };
    load();
    const timer = window.setInterval(load, 10_000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [config]);

  const healthById = new Map(health.map((h) => [h.id, h]));
  const labels = configLabels(config);
  const nodeName = (id: string) => entityLabel(id, labels.nodes);

  const remove = async (id: string) => {
    try {
      await deleteRoute(id);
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
          {t('路由')}
        </Typography.Title>
        <IconAction type="primary" label={t('添加')} icon={<PlusOutlined />} onClick={() => setAdding(true)} />
      </Space>
      {config.routes.length === 0 ? <Empty /> : config.routes.map((r, i) => {
        const h = healthById.get(r.id);
        const dead = h?.nodes.filter((n) => n.dead).length ?? 0;
        const retries = r.retries ?? 0;
        const retrySuffix = retries > 0 ? ` · retries ${retries}` : '';
        return (
          <ListCard
            key={r.id}
            title={`${i + 1}. ${r.name}`}
            subtitle={`${r.strategy || 'round'} · maxFails ${r.maxFails ?? 1} / ${r.failTimeout ?? '10s'} · ${(r.nodes ?? []).map(nodeName).join(', ') || 'no nodes'}${retrySuffix}`}
            tags={h ? (
              <Tag color={dead > 0 ? 'red' : 'green'}>
                {dead > 0 ? t('{count} dead', { count: dead }) : t('正常')}
              </Tag>
            ) : null}
            actions={
              <>
                <IconAction size="small" label={t('编辑')} icon={<EditOutlined />} onClick={() => setEditing(r)} />
                <Popconfirm title={t('删除 {name}?', { name: r.name })} onConfirm={() => void remove(r.id)}>
                  <IconAction size="small" danger label={t('删除')} icon={<DeleteOutlined />} />
                </Popconfirm>
              </>
            }
          />
        );
      })}

      <Drawer width={isMobile ? '100%' : 420} title={editing ? t('编辑 {name}', { name: editing.name }) : ''} open={!!editing} onClose={() => setEditing(null)} destroyOnClose>
        {editing ? (
          <RouteForm
            route={editing}
            config={config}
            health={healthById.get(editing.id)}
            onSaved={async () => {
              setEditing(null);
              await onReload();
            }}
          />
        ) : null}
      </Drawer>
      <AddRouteModal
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
