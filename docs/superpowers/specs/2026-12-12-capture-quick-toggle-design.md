# Design: one-click entity capture toggle in the topology side panel, with graph capture badges

## Intent

Capturing request bodies currently lives only in the Sessions page
(`捕获规则` modal: pick a route and/or client-model glob, limit, TTL,
reason → `POST /api/captures`). While watching the topology, an operator
who sees a node misbehaving has to leave the overview, open Sessions,
and guess which route covers the node.

The user wants a one-click capture switch in the topology side panel's
`最近会话` area that captures traffic for the **currently selected
entity only**, extended from nodes to the topology's entity kinds —
minus entrypoints, which the capture decision point cannot see. And
the graph itself must show which entities are currently being
captured.

## Goals

- A capture quick toggle sits in the `最近会话` heading row of
  `NodePanel` (`web/src/App.tsx`), next to the existing `仅错误`
  filter button, for the three supported kinds: routes (`route:`),
  nodes (`node:`), providers (`provider:`). Entrypoint selections
  (`entrypoint:`) and edge selections show no toggle.
- One click creates a **precisely scoped** rule for the selected
  entity: only that entity's dimension is set, the others empty;
  `limit = 200`, `ttlSeconds = 300`, `reason` fixed. A second click
  deletes every rule of that exact scope (through the existing
  `DELETE /api/captures/{id}`).
- The switch's on/off state is derived from the server's active rules
  (exact-scope match) on mount and after each toggle — no polling
  while the drawer sits open; a rule that expires on its own flips
  back off the next time the panel loads its rule list.
- The topology graph shows a capture badge on entities with an active
  precisely-scoped rule: **bottom-right corner** of the node card,
  icon + tooltip carrying the remaining count (`used/limit`), data
  driven by a new `captures` field on the `/api/events` snapshot
  (pushed every tick, `[]` when empty, so badges vanish on expiry
  without any client polling). A toggle in the panel updates the
  graph state immediately without waiting for the next tick.
- Capture rules gain two dimensions beyond the existing route +
  client-model glob: `node` and `provider` (empty = unconstrained;
  multiple set dimensions are AND). The Sessions-page modal and the
  active-rule list show the new dimensions' values (display only —
  the modal gains no node/provider pickers in this change).

## Non-goals / anti-goals

- No entrypoint dimension. The rewriter that calls `Capture.Start`
  knows `opts.Route/Node/Provider` but has no entrypoint attribution;
  adding one would mean rewiring the gateway build. Entrypoint
  panels simply get no toggle.
- No change to the Sessions modal's controls (route select + model
  glob stay the only inputs there; node/provider rules created from
  the panel appear in its activity list, read-only).
- No change to capture policy modes (`off/header/errors/sample`),
  storage, or preview rendering.
- No websocket push on rule create/delete beyond the regular tick;
  the panel's own toggle refresh is local (refetch the rule list).

## Constraints and current behavior

- `capture.Rule` (`internal/capture/capture.go:51-62`): fields
  `Route`, `ClientModel`, `Reason`, `Limit`, `TTL`, `Created`,
  `Expires`, `Used`. `Manager.Start(sid, route, clientModel)` scans
  `m.rules` in order: first rule with budget left whose route (if set)
  equals the request route and whose client-model glob (if set)
  matches wins; it bumps `Used`, opens a session, and returns
  `rule:<id>`. **That scan is the matching logic — unchanged by this
  design except for two more equality checks.**
- `Manager.AddRule(route, clientModel, reason, limit, ttl)` validates
  limit (1..1000), TTL (>0, ≤1h), non-blank reason.
- Sole production caller of `Start`: rewriter's `captureRewrite`
  (`internal/rewriter/rewriter.go:233`), which has `r.opts.Route`,
  `r.opts.Node`, `r.opts.Provider` in hand and passes route + model.
- Admin: `POST /api/captures` (`handlers_capture.go`) validates the
  route id exists (`routeIndexByID`) — node/provider ids need the
  same existence check. `GET /api/captures` returns active rules;
  `DELETE /api/captures/{id}` removes one (404 if unknown).
- Frontend: `NodePanel` (`web/src/App.tsx:340`) is the single entity
  detail panel; it receives graph ids (`entrypoint:`/`route:`/
  `node:`/`provider:`) and already filters its session list by the
  selected entity (`useNodeSessions`). The `最近会话` heading row
  (lines 458–477) holds the `仅错误` button.
- Graph node chrome (`web/src/graph/nodes.tsx`): `NodeMoodBadge` and
  `DraftBadge` are absolutely positioned at **top-right** over the
  card, `pointerEvents: none`, 14px glyphs. The bottom-right corner
  is free.
- Event stream: `eventMessage` (`handlers_events.go:26-37`) already
  carries `metrics`, `health`, `entrypointHealth`, `authFailures`;
  the handler writes a snapshot on connect and every `wsInterval`
  tick. `Server` holds `s.capture` (the capture manager).
- Web i18n: source strings are Chinese, keyed in
  `web/src/locales/en-US.ts`. Existing keys to reuse: `开始捕获`,
  `捕获已开启`, `活动规则`, `删除`, `捕获规则`. New strings: the
  toggle's aria/tooltip label and the badge tooltip.

## Approaches considered

1. **Two new optional rule dimensions + events-carried badge state
   (chosen).** `Rule.Node`, `Rule.Provider` (empty = unconstrained,
   AND semantics); `Start` gains the two parameters; admin validates
   both ids; panel toggle creates/deletes exact-scope rules at
   limit 200 / TTL 300s; badges read a `captures` field pushed with
   every events snapshot. Smallest diff that makes "only this entity"
   true by construction.
2. **Structured scope `{kind, id}` on the rule.** Cleaner for future
   dimensions but churns the API, the modal, and matching for no
   present benefit.
3. **Frontend-only approximation** (panel toggle creates a route-scoped
   rule from the node's routes). No backend change, but captures
   sibling nodes' traffic too — contradicts "only this entity".

## Design

### Backend: `internal/capture`

- `Rule` gains `Node string \`json:"node,omitempty"\`` and
  `Provider string \`json:"provider,omitempty"\``.
- `AddRule(route, node, provider, clientModel, reason string, limit int, ttl time.Duration)`:
  trims each scope field; validation unchanged.
- `Start(sid, route, node, provider, clientModel string)`: in the
  existing rule scan, after the route check add the node and provider
  equality checks (skip rule when the field is set and unequal).
  First-match-wins order and `Used` accounting are unchanged.
- `Rules()` already prunes expired/exhausted rules — the events
  snapshot reads through it, so expiry needs no new code.

### Backend: rewriter + admin

- `captureRewrite` passes `r.opts.Node` and `r.opts.Provider` to
  `Start`. No other behaviour change.
- `captureRuleInput` gains `Node`, `Provider` JSON fields. In
  `handleCreateCapture`, after the route existence check, validate
  non-empty node/provider ids against the config (`nodeIndexByID` /
  `providerIndexByID` equivalents — reuse the same index helpers the
  entity handlers use); unknown id → 400 naming the kind. Pass all
  fields to `AddRule`.
- `handlers_events.go`: `eventMessage` gains
  `Captures []capture.CaptureScope \`json:"captures,omitempty"\``.
  Both snapshot writes (connect + tick) fill it from
  `s.capture.Rules()` reduced to scope+budget:
  `{route, node, provider, used, limit}` for rules with **exactly
  one** of route/node/provider set (see precedence below); the field
  is omitted when the manager is nil or the list is empty.
  Import cycle check: `admin` already imports `capture` (handlers).

### Badge state derivation (frontend)

One helper, `captureScopeOf(graphId)` and `capturingEntities(rules)`:

- A rule contributes badge state for entity X iff exactly one of
  {route, node, provider} is set and it equals X's id. Wide rules
  (multiple dimensions, or route+model from the modal) light up
  nothing — the badge means "this entity is being captured *because
  it is this entity*".
- If several exact rules cover X, the badge shows the summed
  remaining budget? No: it shows the rule with the most remaining
  (`limit - used`), tooltip `捕获中（剩余 {remaining}/{limit}）` from
  that rule. (Multiple exact rules for one entity can exist when
  created from two tabs; the panel's off-action deletes all of them.)

### Frontend: panel toggle

- `NodePanel` derives the entity kind from `id` (`route:`/`node:`/
  `provider:` → supported; `entrypoint:` → none). The toggle renders
  in the `最近会话` heading row beside `仅错误` only for supported
  kinds.
- Toggle is an antd `Switch` (small) with `aria-label`/`title` =
  `捕获` (icon-only rule: a single-meaning switch; the text
  `捕获` stays on aria-label and tooltip) — or a small `Button`
  with `aria-pressed`. Builder picks one; `Switch` checked=on is
  the natural reading of a "快捷开关".
- State: `useEffect` on `[id]` loads `listCaptureRules()`; on =
  any exact-scope rule for this entity exists. Click on →
  `createCaptureRule({[kind]: entityId, reason: 'panel', limit: 200,
  ttlSeconds: 300})`, then refetch rules and lift the new list to the
  App-level state that feeds graph badges (the overview already
  re-renders panels from `config`; captures state lives beside
  `entrypointHealth` in the overview component). Click off → delete
  every exact-scope rule for this entity, refetch, lift.
- Busy state while the request is in flight (disabled switch);
  errors surface via `message.error` like elsewhere.
- Graph badges: node data gains `captured?: { remaining: number;
  limit: number }`; `nodes.tsx` renders a bottom-right badge
  (same 14px glyph treatment, `pointerEvents: none`, `title` =
  localized `捕获中（剩余 {remaining}/{limit}）`, glyph
  `CameraOutlined` or `EyeOutlined` — builder picks; `CameraOutlined`
  reads as "capture" and is distinct from the mood faces).
  Badge state comes from the events `captures` field, merged by the
  overview with the panel's optimistic refetch (same shape).

### Frontend: Sessions rule list display

- `CaptureRule` type gains optional `node`, `provider`.
- The activity list line (`Requests.tsx:456`) shows the set
  dimensions: route label or `*`, node label or `*`, provider label
  or `*`, clientModel or `*`, reason, `used/limit`. The modal gains
  no pickers.

### Tests

- Go `capture` tests: node/provider dimension matching (set+equal
  hits, set+unequal misses, AND of route+node), untouched
  first-match order. Rewriter test: `Start` receives node/provider
  (existing capture tests updated for the new signature).
- Admin tests: create with node/provider ids (201), unknown node id
  (400), unknown provider id (400); events snapshot carries
  `captures` (extend `events_test.go` snapshot decode) and omits it
  when no rules / no manager.
- Web tests: `CaptureRule` type + client pass-through (existing
  client test extended); `NodePanel` DOM test — toggle renders for
  `node:`/`route:`/`provider:` ids and not for `entrypoint:`; click
  on calls `createCaptureRule` with the exact-scope payload
  (limit 200, ttlSeconds 300); click off deletes the exact rules;
  graph badge SSR test — a node with `captured` data renders the
  badge glyph + tooltip, without data renders none.
- Gates: web (`npm test`, `tsc`, `build`) and Go
  (`GOWORK=off go build/vet/test ./... -count=1`).

## Left to the builder

- `Switch` vs `aria-pressed` Button for the toggle; keep it in the
  heading row's existing `Space` rhythm.
- Badge glyph choice (`CameraOutlined` recommended).
- Whether `captures` scope rows carry `clientModel` too — not
  needed for the badge; keep the payload minimal.
- Exact tooltip strings (add both locales).
- The panel refetch-after-toggle plumbing into overview state:
  keep it boring — a `setCaptureRules` lifted next to
  `entrypointHealth`, fed by both the events handler and the
  panel's refetch.
