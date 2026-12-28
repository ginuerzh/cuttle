import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Input, Pagination, Select, Tag, message } from 'antd';
import {
  CopyOutlined,
  LeftOutlined,
  RightOutlined,
  MinusOutlined,
  PlusOutlined,
  SearchOutlined,
  CodeOutlined,
  FileTextOutlined,
  BranchesOutlined,
} from '@ant-design/icons';
import type { ToolCall, ToolIndex } from '../api/types';
import { getToolPayloads, searchToolCalls } from '../api/client';
import { translate as t } from '../i18n';
import { IconAction } from './IconAction';
import { useIsMobile } from './useIsMobile';
import {
  bounds,
  buildTimeline,
  groupRows,
  laneName,
  state,
  statusText,
  target,
  thread,
  type Model,
  type Span,
} from './timeline';
import { LocalTracks, Overview } from './ToolTracks';
import './ToolTimeline.css';

const PAGE = 24;
type Open = ((id: string) => void) | undefined;
const toolIcon = (c: ToolCall) =>
  /bash|shell|command/i.test(c.toolName) ? (
    <CodeOutlined />
  ) : /agent|task/i.test(c.toolName) ? (
    <BranchesOutlined />
  ) : (
    <FileTextOutlined />
  );
const status = (c: ToolCall) => <span className={'tt-status ' + state(c)}>{t(statusText[state(c)])}</span>;
function Payload({ label, text, truncated }: { label: string; text?: string; truncated?: boolean }) {
  return (
    <section>
      <div className="tt-line">
        <b>{label}</b>
        {truncated && <Tag color="orange">{t('已截断（上限 8 KiB）')}</Tag>}
        {text && (
          <IconAction
            size="small"
            label={t('复制')}
            icon={<CopyOutlined />}
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(text);
                message.success(t('已复制'));
              } catch {
                message.error(t('复制失败'));
              }
            }}
          />
        )}
      </div>
      <pre dir="auto">{text || t('空内容')}</pre>
    </section>
  );
}

function Inspector({
  model,
  call,
  rows,
  open,
  choose,
  scope,
  focus,
}: {
  model: Model;
  call: ToolCall;
  rows: Map<string, ToolCall>;
  open: Open;
  choose: (c: ToolCall) => void;
  scope: string;
  focus: (id: string) => void;
}) {
  const run = model.relation.get(call.callId);
  const parent = run && model.ids.get(run.callId);
  const later = call.laterSuccessId && model.ids.get(call.laterSuccessId);
  const payload = rows.get(call.callId);
  const result = call.resultCallId ? rows.get(call.resultCallId) : payload;
  const link = (id?: string, turn?: number) =>
    id && (
      <Button type="link" size="small" disabled={!open} onClick={() => open?.(id)}>
        {turn ? 'T' + turn : t('请求详情')}
      </Button>
    );
  return (
    <>
      <div className="tt-line tt-title">
        {toolIcon(call)}
        <b>{call.toolName || t('未知工具调用')}</b>
        {status(call)}
      </div>
      <div className="tt-line tt-meta">
        {laneName(thread(call))}
        {call.source === 'response' ? t(' · 模型提议') : call.source === 'request' ? t(' · 历史补录') : null}
        {link(call.originRequestId || call.requestId, call.turn)}
        {call.resultRequestId && <>→ {link(call.resultRequestId, call.resultTurn)}</>}
      </div>
      <code className="tt-id">{call.callId}</code>
      <div>
        {call.orphan && <Tag>{t('孤立结果')}</Tag>}
        {call.originUnknown && <Tag>{t('来源未知')}</Tag>}
        {call.pairing === 'heuristic' && <Tag>{t('启发式配对')}</Tag>}
      </div>
      {!payload || !result ? (
        <p>{t('暂无调用正文')}</p>
      ) : (
        <>
          {!call.orphan && (
            <Payload label={t('调用参数')} text={payload.arguments} truncated={call.argumentsTruncated} />
          )}
          {call.resultRequestId && (
            <Payload label={t('工具结果')} text={result.result} truncated={call.resultTruncated} />
          )}
        </>
      )}
      {later && (
        <Button size="small" type="link" onClick={() => choose(later)}>
          T{later.turn} · {t('同线程相同参数再次调用成功')}
        </Button>
      )}
      {run && parent && (
        <div className="tt-path">
          <b>
            {laneName(run.lane)} #{run.number}
          </b>
          <div>
            <Button type="link" size="small" onClick={() => choose(parent)}>
              {run.start ? 'T' + run.start : t('来源未知')}
            </Button>
            {laneName(run.parent)} · {t('派发')} {parent.toolName}
          </div>
          {call !== parent && (
            <div>
              {link(call.originRequestId || call.requestId, call.turn)}
              {call.toolName} · {status(call)}
            </div>
          )}
          <div>
            {link(parent.resultRequestId, run.end)}
            {parent.resultRequestId ? t('派发结果回传') : t('未记录结果')}
          </div>
          {run.child && run.start && run.end && model.members.has(run.callId) ? (
            <Button block size="small" onClick={() => focus(scope === run.callId ? '' : run.callId)}>
              {scope === run.callId ? t('查看同时段全部线程') : t('聚焦本次派发')}
            </Button>
          ) : (
            <small>{t('缺少明确的代理身份或起止轮次，仅展示派发证据')}</small>
          )}
        </div>
      )}
    </>
  );
}

function Search({
  conversation,
  calls,
  choose,
  move,
  total,
}: {
  conversation: string;
  calls: ToolCall[];
  choose: (c: ToolCall) => void;
  move: (range: Span) => void;
  total: number;
}) {
  const [query, setQuery] = useState('');
  const [matches, setMatches] = useState<ToolCall[]>([]);
  const [at, setAt] = useState(0);
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  function update(value: string) {
    seq.current++;
    setBusy(false);
    setMatches([]);
    setQuery(value);
  }
  async function submit() {
    const q = query.trim();
    if (!q) return;
    const token = ++seq.current;
    setBusy(true);
    try {
      const turn = /^t\d+$/i.test(q) ? Number(q.slice(1)) : null;
      let found: ToolCall[];
      if (turn !== null) {
        found = calls.filter((c) => c.turn === turn);
        if (!found.length && turn > 0 && turn <= total) move(bounds(turn, 60, total));
      } else {
        const ids = new Set(await searchToolCalls(conversation, q));
        found = calls.filter((c) => ids.has(c.callId) || (!!c.resultCallId && ids.has(c.resultCallId)));
      }
      if (token !== seq.current) return;
      setMatches(found);
      setAt(0);
      if (found.length) choose(found[0]);
      else message.info(t('没有匹配的调用'));
    } catch {
      if (token === seq.current) message.error(t('工具调用加载失败'));
    } finally {
      if (token === seq.current) setBusy(false);
    }
  }
  useEffect(() => {
    setMatches([]);
    setBusy(false);
    return () => {
      seq.current++;
    };
  }, [calls]);
  return (
    <div className="tt-line tt-search">
      <Input
        size="small"
        allowClear
        placeholder={t('搜索轮次、工具、命令或文件')}
        value={query}
        onChange={(e) => update(e.target.value)}
        onPressEnter={submit}
        suffix={
          <IconAction size="small" label={t('搜索')} icon={<SearchOutlined />} loading={busy} onClick={submit} />
        }
      />
      {matches.length > 0 && (
        <>
          <span>
            {at + 1}/{matches.length}
          </span>
          <IconAction
            size="small"
            label={t('下一个匹配')}
            icon={<RightOutlined />}
            onClick={() => {
              const next = (at + 1) % matches.length;
              setAt(next);
              choose(matches[next]);
            }}
          />
        </>
      )}
    </div>
  );
}

export function ToolTimeline({
  index,
  calls,
  conversation,
  open,
}: {
  index: ToolIndex;
  calls: ToolCall[];
  conversation: string;
  open?: Open;
}) {
  const model = useMemo(() => buildTimeline(index, calls), [index, calls]);
  const total = Math.max(1, index.turns);
  const [id, setId] = useState<string>();
  const [range, setRange] = useState<Span>();
  const [lane, setLane] = useState('');
  const [scope, setScope] = useState('');
  const [collapse, setCollapse] = useState(true);
  const [expanded, setExpanded] = useState('');
  const [reload, setReload] = useState(0);
  const [data, setData] = useState<{ key: string; map: Map<string, ToolCall> }>();
  const [error, setError] = useState(false);
  const mobile = useIsMobile();
  const detail = useRef<HTMLElement>(null);
  const initial = model.errors[0] ?? calls[0];
  const span = range && range.end <= total ? range : bounds(initial?.turn || 1, 60, total);
  const { start, end } = span;
  const spanSize = end - start + 1;
  const visible = useMemo(
    () => calls.filter((c) => (c.turn ? c.turn >= start && c.turn <= end : start === 1)),
    [calls, start, end],
  );
  const filtered = useMemo(() => {
    if (scope && model.members.has(scope)) {
      const keys = new Set((model.members.get(scope) ?? []).map((c) => c.callId));
      return visible.filter((c) => keys.has(c.callId));
    }
    return lane && model.lanes.includes(lane) ? visible.filter((c) => thread(c) === lane) : visible;
  }, [visible, lane, scope, model]);
  const groups = useMemo(() => groupRows(filtered, collapse, expanded), [filtered, collapse, expanded]);
  const row = Math.max(
    0,
    groups.findIndex((g) => g.some((c) => c.callId === (id ?? initial?.callId))),
  );
  const current = groups[row]?.find((c) => c.callId === (id ?? initial?.callId)) ?? groups[row]?.[0];
  const offset = Math.floor(row / PAGE) * PAGE;
  const page = groups.slice(offset, offset + PAGE);
  const ids = Array.from(
    new Set(
      page.flatMap((g) => {
        const c = g.find((v) => v === current) ?? g[0];
        return c.resultCallId ? [c.callId, c.resultCallId] : [c.callId];
      }),
    ),
  );
  const key = JSON.stringify(ids);
  useEffect(() => {
    let active = true;
    setError(false);
    setData(undefined);
    const selection: string[] = JSON.parse(key);
    if (selection.length)
      getToolPayloads(conversation, selection)
        .then((rows) => {
          if (active) setData({ key, map: new Map(rows.map((c) => [c.callId, c])) });
        })
        .catch(() => {
          if (active) setError(true);
        });
    return () => {
      active = false;
    };
  }, [conversation, key, index, reload]);
  const rows = data?.key === key ? data.map : undefined;
  const move = (r: Span) => {
    setRange(r);
    setLane('');
    setScope('');
    setId(calls.find((c) => c.turn && c.turn >= r.start && c.turn <= r.end)?.callId);
  };
  const choose = (c: ToolCall) => {
    setId(c.callId);
    setExpanded(String(c.turn));
    if (!filtered.includes(c)) {
      setLane('');
      setScope('');
    }
    if (!visible.includes(c)) setRange(bounds(c.turn || 1, spanSize, total));
  };
  const focus = (callId: string) => {
    setLane('');
    setScope(callId);
    const r = model.relation.get(callId);
    if (r?.start && r.end) {
      setRange({ start: r.start, end: r.end });
      if (id === callId || !id) setId(model.members.get(callId)?.[0]?.callId);
    }
  };
  const scrollDetail = () => {
    if (mobile) detail.current?.scrollIntoView?.({ behavior: 'smooth', block: 'start' });
  };
  const prevErr = model.errors.filter((c) => (c.turn ?? 0) < (current?.turn ?? start)).length - 1;
  const nextErr = model.errors.findIndex((c) => (c.turn ?? 0) > (current?.turn ?? end));
  const errIndex = current ? model.errors.indexOf(current) : -1;
  const stepError = (by: number) => {
    const n = model.errors.length;
    const target = errIndex >= 0 ? (errIndex + by + n) % n : by < 0 ? (prevErr + n) % n : Math.max(0, nextErr);
    choose(model.errors[target]);
  };
  const shift = (by: number) => move(bounds((start + end) / 2 + spanSize * by, spanSize, total));
  const zoom = (factor: number) => {
    const r = bounds(current?.turn ?? (start + end) / 2, Math.ceil(spanSize * factor), total);
    setRange(r);
    setScope('');
    setLane('');
  };
  const props = { index, model, span, choose, move };
  const filter = (k: string) => {
    setLane(k);
    setScope('');
  };
  const counts = Object.keys(index.activity).filter((k) => k.startsWith('agent:')).length;
  return (
    <div className="tt">
      <section className="tt-panel">
        <div className="tt-head">
          <h3>
            <em>L1</em>
            {t('会话全览')}
          </h3>
          <span>
            {t('{turns} 轮 · {calls} 次调用 · {agents} 个已识别子代理 · {runs} 次派发', {
              turns: index.turns,
              calls: calls.length,
              agents: counts,
              runs: model.runs.length,
            })}
          </span>
          <div className="tt-space" />
          <Search conversation={conversation} calls={calls} choose={choose} move={move} total={total} />
          {model.errors.length > 0 && (
            <div className="tt-line tt-errors">
              {t('错误')} {errIndex >= 0 ? `${errIndex + 1} / ` : ''}
              {model.errors.length}
              <IconAction
                size="small"
                label={t('上一个错误')}
                icon={<LeftOutlined />}
                onClick={() => stepError(-1)}
              />
              <IconAction
                size="small"
                label={t('下一个错误')}
                icon={<RightOutlined />}
                onClick={() => stepError(1)}
              />
            </div>
          )}
        </div>
        {index.turns > 0 && <Overview {...props} />}
      </section>
      <div className="tt-split">
        <section className="tt-panel">
          <div className="tt-head">
            <h3>
              <em>L2</em>
              {t('局部工具链')}
            </h3>
            <b>
              T{start} – T{end}
            </b>
            <div className="tt-space" />
            <div className="tt-line tt-zoom">
              <IconAction
                size="small"
                label={t('向前平移')}
                disabled={start === 1}
                icon={<LeftOutlined />}
                onClick={() => shift(-1)}
              />
              <IconAction
                size="small"
                label={t('缩小')}
                disabled={spanSize === total}
                icon={<MinusOutlined />}
                onClick={() => zoom(2)}
              />
              {t('{size} 轮', { size: spanSize })}
              <IconAction
                size="small"
                label={t('放大')}
                disabled={spanSize === 1}
                icon={<PlusOutlined />}
                onClick={() => zoom(0.5)}
              />
              <IconAction
                size="small"
                label={t('向后平移')}
                disabled={end === total}
                icon={<RightOutlined />}
                onClick={() => shift(1)}
              />
            </div>
          </div>
          <LocalTracks {...props} visible={visible} current={current} filter={filter} />
          <div className="tt-key">
            {t('◆ 派发　○ 回传　▏调用')}　<span>× {t('错误')}</span>
            {model.byLane.has('unlinked') && <small> · {t('未关联派发仅显示工具记录')}</small>}
          </div>
          <div className="tt-head tt-divider">
            <h4>{t('调用记录')}</h4>
            {filtered.length}
            <div className="tt-space" />
            {scope ? (
              <Button size="small" onClick={() => focus('')}>
                {t('全部线程')} ×
              </Button>
            ) : (
              <Select
                size="small"
                value={lane}
                aria-label={t('选择线程')}
                onChange={filter}
                options={[
                  { value: '', label: t('全部线程') },
                  ...model.lanes.filter((k) => k !== 'unlinked').map((k) => ({ value: k, label: laneName(k) })),
                ]}
              />
            )}
            <Button
              size="small"
              type={collapse ? 'primary' : 'default'}
              aria-pressed={collapse}
              onClick={() => {
                setCollapse(!collapse);
                setExpanded('');
              }}
            >
              {t('合并重复')}
            </Button>
          </div>
          <div
            className="tt-list"
            key={offset}
            ref={(el) => {
              const b = el?.querySelector<HTMLElement>('[aria-pressed=true]');
              if (
                el &&
                b &&
                (b.offsetTop < el.scrollTop || b.offsetTop + b.offsetHeight > el.scrollTop + el.clientHeight)
              )
                el.scrollTop = b.offsetTop - 76;
            }}
          >
            {page.map((group) => {
              const c = group.find((v) => v === current) ?? group[0];
              const run = model.relation.get(c.callId);
              return (
                <button
                  type="button"
                  key={group[0].callId}
                  className="tt-row"
                  aria-pressed={c === current}
                  onClick={() => {
                    choose(c);
                    scrollDetail();
                  }}
                >
                  <b>{c.turn ? 'T' + c.turn : '—'}</b>
                  <span>
                    {laneName(thread(c))}
                    {run && run.child === thread(c) ? ' #' + run.number : ''}
                  </span>
                  <strong>
                    {toolIcon(c)} {c.toolName || t('未知工具调用')}
                    {group.length > 1 ? ' ×' + group.length : ''}
                  </strong>
                  <code>{target(rows?.get(c.callId)) || c.callId}</code>
                  {status(c)}
                </button>
              );
            })}
            {!page.length && <p>{t('当前筛选下无匹配轮次')}</p>}
          </div>
          {groups.length > PAGE && (
            <Pagination
              size="small"
              simple
              current={offset / PAGE + 1}
              total={groups.length}
              pageSize={PAGE}
              showSizeChanger={false}
              onChange={(n) => setId(groups[(n - 1) * PAGE][0].callId)}
            />
          )}
        </section>
        <aside ref={detail} className="tt-panel">
          <div className="tt-head">
            <h3>
              <em>L3</em>
              {t('调用详情')}
            </h3>
            <div className="tt-space" />
            {current?.turn && <b>T{current.turn}</b>}
          </div>
          <div className="tt-inspector">
            {!current ? (
              t('暂无工具调用记录')
            ) : error ? (
              <Button onClick={() => setReload(reload + 1)}>{t('重试')}</Button>
            ) : !rows ? (
              t('加载中…')
            ) : (
              <Inspector
                model={model}
                call={current}
                rows={rows}
                open={open}
                choose={choose}
                scope={scope}
                focus={focus}
              />
            )}
          </div>
        </aside>
      </div>
    </div>
  );
}
