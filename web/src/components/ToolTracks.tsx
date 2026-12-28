import { useRef, useState, type PointerEvent } from 'react';
import { BranchesOutlined, MessageOutlined } from '@ant-design/icons';
import type { ToolCall, ToolIndex } from '../api/types';
import { translate as t } from '../i18n';
import { bounds, failed, laneName, thread, type Model, type Run, type Span } from './timeline';

const colors = ['#3974e4', '#069c89', '#8864d9', '#d88b14', '#3186bd', '#d05f91'];
const percent = (n: number) => 100 * n + '%';
const color = (m: Model, lane: string) => colors[m.lanes.indexOf(lane) % colors.length] ?? colors[0];

interface Props {
  index: ToolIndex;
  model: Model;
  span: Span;
  choose: (c: ToolCall) => void;
  move: (range: Span) => void;
}

function Ticks({ start, end }: Span) {
  const n = Math.min(end - start, 6);
  return (
    <div className="tt-axis">
      {Array.from({ length: n + 1 }, (_, i) => (
        <span key={i}>T{start + Math.round((i * (end - start)) / (n || 1))}</span>
      ))}
    </div>
  );
}

export function Overview({ index, model, span, choose, move }: Props) {
  const total = index.turns;
  const drag = useRef<{ turn: number; pan: boolean; clientX: number }>();
  const [preview, setPreview] = useState<Span>();
  const range = preview ?? span;
  const max = Math.max(1, ...index.density);
  const turnAt = (e: PointerEvent<HTMLDivElement>) => {
    const box = e.currentTarget.getBoundingClientRect();
    return Math.min(total, Math.max(1, 1 + Math.floor(((e.clientX - box.left) / box.width) * total)));
  };
  const clear = () => {
    drag.current = undefined;
    setPreview(undefined);
  };
  const bands = model.lanes.filter((l) => l !== 'main');
  return (
    <div className="tt-over">
      <div className="tt-labels">
        <div>
          {t('调用密度')}
          <small>{t('每 {size} 轮', { size: index.bucketSize })}</small>
        </div>
        {bands.map((key) => (
          <div key={key} title={key}>
            <i style={{ background: color(model, key) }} />
            {laneName(key)}
            <small>×{model.byLane.get(key)?.length ?? 0}</small>
          </div>
        ))}
      </div>
      <div
        className="tt-brush"
        onPointerDown={(e) => {
          if (e.button !== 0 || (e.target as Element).closest('button')) return;
          const turn = turnAt(e);
          drag.current = { turn, pan: turn >= span.start && turn <= span.end, clientX: e.clientX };
          e.currentTarget.setPointerCapture(e.pointerId);
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (!d || Math.abs(d.clientX - e.clientX) < 3) return;
          const turn = turnAt(e);
          setPreview(
            d.pan
              ? bounds((span.start + span.end) / 2 + turn - d.turn, span.end - span.start + 1, total)
              : { start: Math.min(d.turn, turn), end: Math.max(d.turn, turn) },
          );
        }}
        onPointerCancel={clear}
        onPointerUp={(e) => {
          if (!drag.current) return;
          move(preview ?? bounds(turnAt(e), span.end - span.start + 1, total));
          clear();
        }}
      >
        <div className="tt-density">
          {index.density.map((count, i) => (
            <i
              key={i}
              style={{
                height: percent(count / max),
                flex: Math.min(index.bucketSize, total - i * index.bucketSize),
              }}
              title={`T${i * index.bucketSize + 1} – T${Math.min((i + 1) * index.bucketSize, total)} · ${count}`}
            />
          ))}
        </div>
        {bands.map((key) => (
          <div className="tt-band" key={key} style={{ color: color(model, key) }}>
            {Array.from(
              new Set((index.activity[key] ?? []).map((turn) => Math.floor((turn - 1) / index.bucketSize))),
            ).map((i) => (
              <i
                key={i}
                style={{
                  left: percent((i * index.bucketSize) / total),
                  width: percent(Math.min(index.bucketSize, total - i * index.bucketSize) / total),
                }}
              />
            ))}
            {model.byLane
              .get(key)
              ?.map(
                (r) =>
                  r.start > 0 && (
                    <button
                      type="button"
                      key={r.callId}
                      title={laneName(key) + ' #' + r.number}
                      style={{
                        left: percent((r.start - 1) / total),
                        width: percent(Math.max(1, (r.end ?? r.start) - r.start + 1) / total),
                      }}
                      onClick={() => choose(model.ids.get(r.callId)!)}
                    />
                  ),
              )}
          </div>
        ))}
        <div
          className="tt-selection"
          style={{
            left: percent((range.start - 1) / total),
            width: percent((range.end - range.start + 1) / total),
          }}
        />
        {model.errors.map(
          (c) =>
            c.turn && (
              <button
                type="button"
                key={c.callId}
                className="tt-pin"
                title={`T${c.turn} · ${c.toolName}`}
                style={{ left: percent((c.turn - 0.5) / total) }}
                onClick={() => choose(c)}
              />
            ),
        )}
      </div>
      <Ticks start={1} end={total} />
    </div>
  );
}

// Stack overlapping dispatches instead of drawing them on top of each other.
function stack(runs: Run[]) {
  const rows: Run[][] = [];
  for (const run of runs) {
    const row = rows.find((r) => (r.at(-1)?.end ?? Infinity) < run.start);
    if (row) row.push(run);
    else rows.push([run]);
  }
  return rows.length ? rows : [[]];
}

export function LocalTracks({
  index,
  model,
  span,
  choose,
  visible,
  current,
  filter,
}: Props & {
  visible: ToolCall[];
  current?: ToolCall;
  filter: (key: string) => void;
}) {
  const { start, end } = span;
  const later = new Set(visible.map((c) => c.laterSuccessId).filter(Boolean));
  const x = (n: number) => percent((n - start + 0.5) / (end - start + 1));
  const within = (n: number) => n >= start && n <= end;
  const tracks = model.lanes
    .map((key) => {
      const runs = (model.byLane.get(key) ?? []).filter(
        (r) => r.start > 0 && r.start <= end && (r.end ?? r.start) >= start,
      );
      const group = visible.filter((c) => thread(c) === key);
      return {
        key,
        group,
        rows: stack(runs),
        active: key === 'main' || group.length || runs.length || index.activity[key]?.some(within),
      };
    })
    .filter((l) => l.active);
  const centers = new Map<string, number>();
  let offset = 0;
  for (const l of tracks) {
    centers.set(l.key, offset + 22);
    offset += 44 * l.rows.length;
  }
  return (
    <div className="tt-local">
      <Ticks {...span} />
      <div className="tt-labs">
        {tracks.map(({ key, rows, group }) => (
          <button type="button" key={key} title={key} style={{ height: 44 * rows.length }} onClick={() => filter(key)}>
            <span style={{ color: color(model, key) }}>
              {key === 'main' ? <MessageOutlined /> : <BranchesOutlined />}
            </span>
            <div>
              {laneName(key)}
              <small>{t('{count} 次调用', { count: group.length })}</small>
            </div>
          </button>
        ))}
      </div>
      <div className="tt-map">
        {current?.turn && within(current.turn) ? (
          <div className="tt-cursor" style={{ left: x(current.turn) }} />
        ) : null}
        {tracks.map(({ key, rows, group }) => {
          const points = new Map<number, ToolCall[]>();
          for (const c of group) {
            if (!c.turn) continue;
            const list = points.get(c.turn) ?? [];
            list.push(c);
            points.set(c.turn, list);
          }
          return (
            <div key={key} style={{ color: color(model, key) }}>
              {rows.map((runs, i) => (
                <div key={i} className="tt-lane">
                  {runs.map((r) => {
                    const origin = centers.get(r.parent);
                    const dy = centers.get(key)! + 44 * i - (origin ?? 0);
                    const left = Math.max(start, r.start),
                      right = Math.max(left, Math.min(end, r.end ?? r.start));
                    const link = (turn: number, back = false) =>
                      origin !== undefined &&
                      within(turn) &&
                      dy !== 0 && (
                        <i
                          className={'tt-link' + (back ? ' return' : '')}
                          style={{ height: Math.abs(dy), left: x(turn), top: 22 - Math.max(dy, 0) }}
                        />
                      );
                    return (
                      <div key={r.callId}>
                        {link(r.start)}
                        {r.end && link(r.end, true)}
                        <button
                          type="button"
                          className="tt-run"
                          onClick={() => choose(model.ids.get(r.callId)!)}
                          title={`${laneName(key)} #${r.number} · T${r.start} → ${r.end ? 'T' + r.end : '…'}`}
                          style={{
                            left: percent((left - start) / (end - start + 1)),
                            width: percent((right - left + 1) / (end - start + 1)),
                          }}
                        >
                          #{r.number} {r.end ? '' : '…'}
                        </button>
                      </div>
                    );
                  })}
                  {!i &&
                    [...points].map(([turn, items]) => {
                      const c = items.find(failed) ?? items.find((v) => later.has(v.callId)) ?? items[0];
                      const active = items.includes(current!);
                      return (
                        <button
                          type="button"
                          key={turn}
                          title={`T${turn} · ${c.toolName} × ${items.length}`}
                          className={
                            'tt-mark' +
                            (key === 'main' ? ' main' : '') +
                            (active ? ' selected' : '') +
                            (failed(c) ? ' bad' : later.has(c.callId) ? ' good' : '')
                          }
                          onClick={() => choose(c)}
                          style={{ left: x(turn) }}
                        >
                          {failed(c) ? '×' : later.has(c.callId) ? '✓' : ''}
                        </button>
                      );
                    })}
                </div>
              ))}
            </div>
          );
        })}
      </div>
    </div>
  );
}
