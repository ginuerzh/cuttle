import { useCallback, useEffect, useState } from 'react';
import { Alert, Card, Drawer, Empty, Popconfirm, Space, Switch, Typography, message } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined, EditOutlined, PlusOutlined } from '@ant-design/icons';
import { getEntrypointHealth, getSubagentHealth, putEntrypoints } from '../api/client';
import { translate as t } from '../i18n';
import type { ConfigResponse, Entrypoint, EntrypointHealth, SubagentHealthRow } from '../api/types';
import { entityLabel, labelMap, type LabelMap } from '../labels';
import { AddEntrypointModal, EntrypointForm } from './Edit';
import { ListCard } from '../components/ListCard';
import { ListPage } from '../components/ListPage';
import { IconAction } from '../components/IconAction';
import { StatusHint } from '../components/statusIcons';
import { useIsMobile } from '../components/useIsMobile';

/**
 * One entrypoint card's subtitle: its globs and every binding in configured
 * order. The binding that serves the next request is marked `●`, a binding
 * shows its eligibility once the data plane reports it, and the binding the
 * data plane falls back to is marked as such. Health is keyed by entrypoint id,
 * the same key the graph and stats use.
 */
export function entrypointSubtitle(
  entrypoint: Entrypoint,
  routeNames: LabelMap,
  health?: EntrypointHealth,
): string {
  const match = (entrypoint.match ?? []).join(', ');
  const bindings = entrypoint.routes ?? [];
  if (bindings.length === 0) {
    return `${match} → ${t('未连接')}`;
  }
  const reported = new Map((health?.bindings ?? []).map((b) => [b.routeId, b]));
  const active = health?.active;
  const parts = bindings.map((binding) => {
    const name = entityLabel(binding.route, routeNames) || binding.route;
    const row = reported.get(binding.route);
    const isActive = active?.routeId === binding.route;
    const state: string[] = [];
    if (row) {
      state.push(row.eligible ? t('可用') : t('未通过'));
    }
    if (isActive && active?.fallback) {
      state.push(t('回退'));
    }
    const marked = isActive ? `● ${name}` : name;
    return state.length > 0 ? `${marked}（${state.join(' · ')}）` : marked;
  });
  return `${match} → ${parts.join(', ')}`;
}

/** Moves one entrypoint to another index, leaving the rest in order. */
export function reorderEntrypoints<T>(list: readonly T[], from: number, to: number): T[] {
  const next = [...list];
  const [moved] = next.splice(from, 1);
  next.splice(to, 0, moved);
  return next;
}

export function EntrypointsPage({
  config,
  onReload,
  health: latestHealth = [],
}: {
  config: ConfigResponse;
  onReload: () => Promise<void>;
  /**
   * Binding health from the last snapshot or poll, used for the first paint.
   * The page fetches its own rows on mount and after every save, so it never
   * depends on a prior topology visit for fresh eligibility.
   */
  health?: EntrypointHealth[];
}) {
  const isMobile = useIsMobile();
  const [editing, setEditing] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const [saving, setSaving] = useState(false);
  const [health, setHealth] = useState<EntrypointHealth[]>(latestHealth);
  const [markerHealth, setMarkerHealth] = useState<SubagentHealthRow[]>([]);
  const routeNames = labelMap(config.routes);
  const healthById = new Map(health.map((h) => [h.entrypointId, h]));

  const refreshHealth = useCallback(async () => {
    try {
      setHealth(await getEntrypointHealth());
    } catch {
      setHealth([]);
    }
  }, []);

  // Marker coverage is observation only: it says whether each client still
  // sends its subagent header, not what any binding should do about it.
  const refreshMarkerHealth = useCallback(async () => {
    const to = new Date();
    const from = new Date(to.getTime() - 24 * 3600_000);
    try {
      setMarkerHealth(await getSubagentHealth({ from, to }));
    } catch {
      setMarkerHealth([]);
    }
  }, []);

  useEffect(() => {
    void refreshHealth();
    void refreshMarkerHealth();
  }, [refreshHealth, refreshMarkerHealth]);

  // Every save reloads the config; the eligibility rows must reload too, or a
  // just-saved binding keeps the verdict of the binding it replaced.
  const reload = useCallback(async () => {
    await onReload();
    await refreshHealth();
    await refreshMarkerHealth();
  }, [onReload, refreshHealth, refreshMarkerHealth]);

  const move = async (from: number, to: number) => {
    if (from === to) return;
    const next = reorderEntrypoints(config.entrypoints, from, to);
    try {
      await putEntrypoints(next);
      await reload();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    }
  };

  const toggle = async (index: number, enabled: boolean) => {
    const target = config.entrypoints[index];
    if (!target) return;
    setSaving(true);
    try {
      const next = config.entrypoints.map((e, i) => (i === index ? { ...e, enabled } : e));
      await putEntrypoints(next);
      await reload();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const remove = async (index: number) => {
    try {
      await putEntrypoints(config.entrypoints.filter((_, i) => i !== index));
      message.success(t('已删除'));
      await reload();
    } catch (err) {
      message.error(err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <ListPage>
      <Space style={{ width: '100%', justifyContent: 'space-between' }}>
        <Typography.Title level={4} style={{ margin: 0 }}>
          {t('入口')}
        </Typography.Title>
        <IconAction type="primary" label={t('添加')} icon={<PlusOutlined />} onClick={() => setAdding(true)} />
      </Space>
      <Typography.Paragraph type="secondary" style={{ marginTop: 12 }}>
        {t('用 ↑ ↓ 调整顺序。具体匹配的入口优先进入路由决策；顺序仅在特异度相同时决胜。')}
      </Typography.Paragraph>
      {config.entrypoints.length > 0 && config.entrypoints.every((e) => e.enabled === false) ? (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message={t('所有入口均已禁用，所有数据面请求都会失败')}
        />
      ) : null}
      {config.entrypoints.length === 0 ? <Empty /> : config.entrypoints.map((e, i) => (
        <ListCard
          key={e.id}
          title={`${i + 1}. ${e.name}`}
          subtitle={entrypointSubtitle(e, routeNames, healthById.get(e.id))}
          tags={
            <Switch
              size="small"
              checked={e.enabled !== false}
              // One save at a time: the replacement list is built from the
              // rendered config, so a second save started before the first
              // reload lands would re-enable what that one just disabled.
              disabled={saving}
              onChange={(checked) => void toggle(i, checked)}
              aria-label={t('切换 {name}', { name: e.name })}
            />
          }
          actions={
            <>
              <IconAction size="small" label={t('上移')} icon={<ArrowUpOutlined />} disabled={i === 0} onClick={() => void move(i, i - 1)} />
              <IconAction size="small" label={t('下移')} icon={<ArrowDownOutlined />} disabled={i === config.entrypoints.length - 1} onClick={() => void move(i, i + 1)} />
              <IconAction size="small" label={t('编辑')} icon={<EditOutlined />} onClick={() => setEditing(i)} />
              <Popconfirm title={t('删除入口 {name}?', { name: e.name })} onConfirm={() => void remove(i)}>
                <IconAction size="small" danger label={t('删除')} icon={<DeleteOutlined />} />
              </Popconfirm>
            </>
          }
        />
      ))}

      {markerHealth.length > 0 ? (
        <Card size="small" style={{ marginBottom: 8 }}>
          <Space direction="vertical" size={2} style={{ width: '100%' }}>
            <Typography.Text strong>{t('标记健康')}</Typography.Text>
            <Typography.Text type="secondary">{t('标记仅对 agent 客户端预期')}</Typography.Text>
            {markerHealth.map((row) => (
              <div key={row.client} style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', padding: '2px 0' }}>
                <Typography.Text style={{ minWidth: 120 }}>{row.client}</Typography.Text>
                <Typography.Text type="secondary">
                  {row.marked} / {row.requests}
                </Typography.Text>
                {row.status === 'regressed' ? <StatusHint name="noMarker" focusable /> : null}
                {row.status === 'absent' ? <StatusHint name="noTraffic" focusable /> : null}
              </div>
            ))}
          </Space>
        </Card>
      ) : null}

      <Drawer width={isMobile ? '100%' : 380} title={editing !== null ? t('编辑入口 #{index}', { index: editing }) : ''} open={editing !== null} onClose={() => setEditing(null)} destroyOnClose>
        {editing !== null && config.entrypoints[editing] ? (
          <EntrypointForm
            key={editing}
            entrypoint={config.entrypoints[editing]}
            index={editing}
            config={config}
            onSaved={async () => {
              setEditing(null);
              await reload();
            }}
          />
        ) : null}
      </Drawer>

      <AddEntrypointModal
        open={adding}
        config={config}
        onClose={() => setAdding(false)}
        onDone={async () => {
          message.success(t('已添加'));
          setAdding(false);
          await reload();
        }}
        onError={(s) => message.error(s)}
      />
    </ListPage>
  );
}
