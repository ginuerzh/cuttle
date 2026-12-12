# Capture Quick Toggle + Graph Badges Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a one-click capture switch to the topology side panel's `最近会话` heading for routes, nodes and providers, backed by `node`/`provider` dimensions on capture rules, and show a bottom-right capture badge on graph nodes that are being captured.

**Architecture:** `capture.Rule` gains `Node`/`Provider` (empty = unconstrained, AND semantics); the existing rule scan in `Manager.Start` gains two equality checks, fed by the rewriter's `opts.Node/Provider`. The admin API validates the new ids and the events snapshot carries exact-scope capture state (`captures`) every tick. The panel toggle creates/deletes exact-scope rules (limit 200, TTL 300s) and lifts refreshed rules into overview state; graph nodes render a bottom-right badge from that same state.

**Tech Stack:** Go (internal/capture, internal/rewriter, internal/admin), React 18.3.1, antd 5.22 (`Switch`), TypeScript, vitest 2.1 (`renderToStaticMarkup` + `createRoot`/`act` jsdom).

**Spec:** `docs/superpowers/specs/2026-12-12-capture-quick-toggle-design.md`

## Global Constraints

- No new dependencies (antd `^5.22.5`, React `18.3.1`, vitest `2.1.8`).
- Admin UI source strings are Chinese and translated through `web/src/locales/en-US.ts`; add both sides for new text.
- The toggle's aria-label/tooltip is `捕获` (single-meaning control → glyph-style treatment; the `Switch` carries the localized string on `aria-label`).
- Entrypoint (`entrypoint:`) panels and edge panels show NO toggle; wide rules (multiple scope dimensions set, or route+clientModel from the Sessions modal) light up NO badge and never drive the switch.
- Panel quick rules: `limit = 200`, `ttlSeconds = 300`, `reason = 'panel:quick'` (fixed; see Task 3).
- Web gate, from `web/`: `npm test`, then `npx tsc --noEmit`, then `npm run build`. Go gate, from repo root: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`.

## Review Focus

- **A wide rule must not light the badge or the switch**: a rule with node+route both set, or route+clientModel from the modal, must not mark the entity as "being captured because it is this entity" — otherwise the switch would claim a scope it does not control and closing it would delete rules the user created deliberately in Sessions.
- **The switch and the badge must agree**: both derive from the same exact-scope predicate (`capturingEntities`); if one uses "any rule mentioning this entity" and the other "exact scope only", the graph and panel contradict each other.
- **Exhausted rules must clear the badge**: `Rules()` prunes used≥limit and expired rules; the events payload must read through `Rules()` (never the raw slice), or badges stick forever at remaining 0.
- **Unknown node/provider ids must 400, not silently match nothing**: the admin validates existence like it already does for route; a typo'd id creating a never-matching rule is the failure this prevents.
- **A multi-dimension rule's node check must not break the existing route+model rules**: node/provider empty means unconstrained — existing Sessions-modal rules keep matching exactly as before (regression-pinned by the existing capture tests).

---

### Task 1: Capture rule dimensions (backend match)

**Files:**
- Modify: `internal/capture/capture.go` (`Rule` struct :51-62, `AddRule` :204-233, `Start` :256-311)
- Modify: `internal/rewriter/rewriter.go:233` (the `Start` call)
- Test: `internal/capture/capture_test.go`, plus any rewriter capture test that compiles against `Start`

**Interfaces:**
- Produces: `Rule` JSON gains `node,omitempty`, `provider,omitempty`; `AddRule(route, node, provider, clientModel, reason string, limit int, ttl time.Duration)`; `Start(sid, route, node, provider, clientModel string) (string, bool)`. Task 2 consumes the new `AddRule` signature; Task 3 consumes the JSON fields via `GET /api/captures`.

- [ ] **Step 1: Write the failing tests**

Append to `internal/capture/capture_test.go` (follow the file's existing `Start` call shape — update existing calls in this file to the new 5-arg signature as part of this task):

```go
func TestRuleNodeProviderMatching(t *testing.T) {
	m := NewManager(Policy{})
	rule, err := m.AddRule("", "n1", "", "", "panel:quick", 200, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rule.Node != "n1" || rule.Provider != "" {
		t.Fatalf("rule = %+v", rule)
	}
	if _, ok := m.Start("s1", "r1", "n1", "p1", "m"); !ok {
		t.Fatal("node-scoped rule should match its node")
	}
	if _, ok := m.Start("s2", "r1", "n2", "p1", "m"); ok {
		t.Fatal("node-scoped rule must not match a sibling node")
	}
}

func TestRuleDimensionsAreAND(t *testing.T) {
	m := NewManager(Policy{})
	if _, err := m.AddRule("r1", "n1", "p1", "", "both", 5, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Start("s1", "r1", "n1", "p1", "m"); !ok {
		t.Fatal("all dimensions equal should match")
	}
	if _, ok := m.Start("s2", "r1", "n1", "p2", "m"); ok {
		t.Fatal("provider mismatch must not match")
	}
	if _, ok := m.Start("s3", "r2", "n1", "p1", "m"); ok {
		t.Fatal("route mismatch must not match")
	}
}
```

Also add a JSON round-trip assertion in `TestRuleNodeProviderMatching` or a sibling test: marshal a rule with Node+Provider set and assert the JSON contains `"node":"n1"` and `"provider":"p1"`, and a rule with both empty omits both keys (omitempty).

- [ ] **Step 2: Run the tests to verify they fail**

Run: `GOWORK=off go test ./internal/capture/ -run TestRule -count=1`
Expected: FAIL — `AddRule`/`Start` argument mismatch (too few arguments) and/or undefined `Rule.Node`.

- [ ] **Step 3: Extend `Rule`, `AddRule`, `Start`**

In `internal/capture/capture.go`:

- Add fields after `Route`:
  ```go
  Node     string `json:"node,omitempty"`
  Provider string `json:"provider,omitempty"`
  ```
- `AddRule(route, node, provider, clientModel, reason string, limit int, ttl time.Duration)`: trim `node`/`provider` like the other scope fields; assign into the rule literal.
- `Start(sid, route, node, provider, clientModel string)`: in the scan loop, after the route check add:
  ```go
  if r.Node != "" && r.Node != node {
      continue
  }
  if r.Provider != "" && r.Provider != provider {
      continue
  }
  ```

- [ ] **Step 4: Update the rewriter call site**

In `internal/rewriter/rewriter.go:233`, pass `r.opts.Node` and `r.opts.Provider`:
```go
if _, ok := r.opts.Capture.Start(meta.SID, r.opts.Route, r.opts.Node, r.opts.Provider, model); !ok {
```

Then fix every other compile error from the signature change (other callers in tests across the repo — `go build ./...` + `go vet ./...` will surface them; update test calls to pass the new args without weakening assertions).

- [ ] **Step 5: Run the tests to verify they pass**

Run: `GOWORK=off go test ./internal/capture/ ./internal/rewriter/ -count=1 && GOWORK=off go build ./... && GOWORK=off go vet ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/capture internal/rewriter
git commit -m "feat(capture): add node and provider rule dimensions"
```

---

### Task 2: Admin API + events captures field

**Files:**
- Modify: `internal/admin/handlers_capture.go` (`captureRuleInput`, `handleCreateCapture`)
- Modify: `internal/admin/handlers_events.go` (`eventMessage`, both snapshot writes, new `captureScopes()` helper)
- Test: `internal/admin/capture_test.go`, `internal/admin/events_test.go`

**Interfaces:**
- Consumes: `capture.Rule.Node/Provider` and new `AddRule` signature (Task 1).
- Produces: `POST /api/captures` accepts `node`/`provider` (400 on unknown id); `eventMessage.captures` — `[]struct{ Route, Node, Provider string; Used, Limit int }` with `omitempty`, containing one row per active rule with exactly one of route/node/provider set. Task 3's frontend types mirror this shape exactly: `{ route?: string; node?: string; provider?: string; used: number; limit: number }`.

- [ ] **Step 1: Write the failing tests**

Add to `internal/admin/capture_test.go`:

```go
func TestCaptureAPIRejectsUnknownNodeAndProvider(t *testing.T) {
	srv, _, _, ts := newTestAdmin(t)
	client, csrf := login(t, ts.URL)
	nodeID := identity.Derive(identity.Node, "fast-node")
	providerID := identity.Derive(identity.Provider, "deepseek")
	srv.mu.Lock()
	srv.cfg.Nodes = []config.Node{{ID: nodeID, Name: "fast-node", Provider: providerID}}
	srv.cfg.Providers = []config.Provider{{ID: providerID, Name: "deepseek"}}
	srv.mu.Unlock()

	resp := doJSON(t, client, http.MethodPost, ts.URL+"/api/captures",
		`{"node":"`+nodeID+`","reason":"panel:quick","limit":200,"ttlSeconds":300}`, csrf)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("known node status = %d, want 201", resp.StatusCode)
	}
	resp = doJSON(t, client, http.MethodPost, ts.URL+"/api/captures",
		`{"node":"missing","reason":"bad","limit":1,"ttlSeconds":60}`, csrf)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown node status = %d, want 400", resp.StatusCode)
	}
	resp = doJSON(t, client, http.MethodPost, ts.URL+"/api/captures",
		`{"provider":"`+providerID+`","reason":"panel:quick","limit":200,"ttlSeconds":300}`, csrf)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("known provider status = %d, want 201", resp.StatusCode)
	}
	resp = doJSON(t, client, http.MethodPost, ts.URL+"/api/captures",
		`{"provider":"missing","reason":"bad","limit":1,"ttlSeconds":60}`, csrf)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown provider status = %d, want 400", resp.StatusCode)
	}
}
```

Check `config.Node`/`config.Provider` field names against the current definitions before writing this (fields used here must exist; adjust names to the real ones — `ID`, `Name`, `Provider` on Node is the expected shape per AGENTS.md).

Add to `internal/admin/events_test.go` (follow its existing snapshot decode helper — `eventSnapshot` struct or raw map decode; extend whichever pattern the file uses):

```go
// in the snapshot struct/map assertions: after creating a capture rule via the
// manager or POST /api/captures, the first snapshot must carry captures with
// the exact-scope row; a wide rule (route+node) must not appear; with no
// rules the field is absent.
```

Concrete minimum: one websocket snapshot test asserting `captures` decodes to `[{node:<id>, used:0, limit:200}]` after a node-scoped rule is added, and that the field is absent on a fresh server with no rules.

- [ ] **Step 2: Run the tests to verify they fail**

Run: `GOWORK=off go test ./internal/admin/ -run 'TestCaptureAPI|TestEvents|TestSnapshot' -count=1`
Expected: FAIL — unknown node/provider returns 201 (no validation), snapshots lack `captures`.

- [ ] **Step 3: Extend the handler**

`captureRuleInput` gains `Node string \`json:"node"\`` and `Provider string \`json:"provider"\``. In `handleCreateCapture`, after the route check (same `s.mu` pattern — do the three checks in one locked section to avoid three separate lock acquisitions if cleaner):

```go
if node := strings.TrimSpace(in.Node); node != "" {
    s.mu.Lock()
    found := nodeIndexByID(s.cfg, node) >= 0
    s.mu.Unlock()
    if !found {
        writeError(w, http.StatusBadRequest, fmt.Sprintf("node %q does not exist", node))
        return
    }
}
if provider := strings.TrimSpace(in.Provider); provider != "" {
    s.mu.Lock()
    found := providerIndexByID(s.cfg, provider) >= 0
    s.mu.Unlock()
    if !found {
        writeError(w, http.StatusBadRequest, fmt.Sprintf("provider %q does not exist", provider))
        return
    }
}
```

Then `s.capture.AddRule(in.Route, in.Node, in.Provider, in.ClientModel, in.Reason, in.Limit, ...)`.

- [ ] **Step 4: Add the events `captures` field**

In `handlers_events.go`:

- `eventMessage` gains `Captures []capture.CaptureScope \`json:"captures,omitempty"\``.
- In `internal/capture`, add:
  ```go
  // CaptureScope is one exact-scope rule's budget state for the graph.
  type CaptureScope struct {
      Route    string `json:"route,omitempty"`
      Node     string `json:"node,omitempty"`
      Provider string `json:"provider,omitempty"`
      Used     int    `json:"used"`
      Limit    int    `json:"limit"`
  }

  // Scopes returns the active rules scoped to exactly one entity dimension.
  func (m *Manager) Scopes() []CaptureScope {
      var out []CaptureScope
      for _, r := range m.Rules() {
          n := 0
          for _, set := range []bool{r.Route != "", r.Node != "", r.Provider != ""} {
              if set { n++ }
          }
          if n != 1 { continue }
          out = append(out, CaptureScope{Route: r.Route, Node: r.Node, Provider: r.Provider, Used: r.Used, Limit: r.Limit})
      }
      return out
  }
  ```
- In the server: `func (s *Server) captureScopes() []capture.CaptureScope { if s.capture == nil { return nil }; return s.capture.Scopes() }` beside `currentRouteHealth`. Fill `Captures: s.captureScopes()` in BOTH `eventMessage` writes (connect snapshot + tick snapshot).

- [ ] **Step 5: Run the tests to verify they pass**

Run: `GOWORK=off go test ./internal/admin/ ./internal/capture/ -count=1`
Expected: PASS (existing capture API tests unchanged in behaviour).

- [ ] **Step 6: Commit**

```bash
git add internal/admin internal/capture
git commit -m "feat(admin): validate node/provider capture rules and stream capture scopes"
```

---

### Task 3: Panel toggle + graph badge state (frontend)

**Files:**
- Modify: `web/src/api/types.ts` (`CaptureRule` gains `node?`, `provider?`; new `CaptureScope` type)
- Modify: `web/src/api/client.ts` (`createCaptureRule` input gains `node?`, `provider?`)
- Create: `web/src/captureScope.ts`
- Modify: `web/src/api/events.ts` (`SnapshotMessage.captures`, `parseLiveMessage` validation)
- Modify: `web/src/graph/build.ts` (`GraphNodeData.captured?`, builder param)
- Modify: `web/src/graph/nodes.tsx` (`CaptureBadge`, render in Route/Binding/Provider node components)
- Modify: `web/src/App.tsx` (`NodePanel` toggle; overview captures state beside `entrypointHealth`; merge events captures)
- Modify: `web/src/pages/Requests.tsx` (activity list shows node/provider)
- Modify: `web/src/locales/en-US.ts` (new strings)
- Test: `web/src/captureScope.test.ts`, `web/src/components/NodePanel.dom.test.tsx` (or App dom test — follow existing placement), extend `web/src/graph/nodes.test.tsx`, `web/src/api/client.test.ts`, `web/src/api/events.test.ts`

**Interfaces:**
- Consumes: `GET/POST/DELETE /api/captures` with node/provider fields (Tasks 1–2); events `captures` rows `{route?, node?, provider?, used, limit}` (Task 2).
- Produces: `captureScopeOf(graphId: string): { kind: 'route'|'node'|'provider'; id: string } | undefined`; `exactScopeRules(rules: CaptureRule[], kind, id): CaptureRule[]`; `capturingEntities(scopes: CaptureScope[]): Map<string, { remaining: number; limit: number }>` keyed by graph id (`node:<id>` etc.), value from the rule with most remaining. `NodePanel` gains props `captureRules?`, `onCaptureRulesChange?` (overview owns the list; panel reads + triggers refetch). `GraphNodeData.captured?: { remaining: number; limit: number }`.

- [ ] **Step 1: Add types and client fields**

`types.ts`: `CaptureRule` gains `node?: string; provider?: string;`. New:
```ts
export interface CaptureScope {
  route?: string;
  node?: string;
  provider?: string;
  used: number;
  limit: number;
}
```
`client.ts` `createCaptureRule` input type gains `node?: string; provider?: string;` and passes them through.

- [ ] **Step 2: Write `captureScope.ts` + failing tests**

`web/src/captureScope.ts`:

```ts
import type { CaptureRule, CaptureScope } from './api/types';

export type CaptureKind = 'route' | 'node' | 'provider';

/** The capture scope a graph id selects, or undefined for entrypoints/edges/unrouted. */
export function captureScopeOf(graphId: string): { kind: CaptureKind; id: string } | undefined {
  const kinds: CaptureKind[] = ['route', 'node', 'provider'];
  for (const kind of kinds) {
    const prefix = `${kind}:`;
    if (graphId.startsWith(prefix)) return { kind, id: graphId.slice(prefix.length) };
  }
  return undefined;
}

/** Rules scoped to exactly this entity (one dimension set, equal to id). */
export function exactScopeRules(rules: CaptureRule[], kind: CaptureKind, id: string): CaptureRule[] {
  return rules.filter((r) => {
    const dims = [r.route, r.node, r.provider].filter(Boolean);
    return dims.length === 1 && r[kind] === id;
  });
}

export interface CaptureState { remaining: number; limit: number }

/** Graph-id → best (most remaining) exact-scope budget, from events scopes. */
export function capturingEntities(scopes: CaptureScope[]): Map<string, CaptureState> {
  const out = new Map<string, CaptureState>();
  for (const s of scopes) {
    const dims = [s.route, s.node, s.provider].filter(Boolean);
    if (dims.length !== 1) continue;
    const kind: CaptureKind = s.route ? 'route' : s.node ? 'node' : 'provider';
    const key = `${kind}:${dims[0]}`;
    const state = { remaining: Math.max(0, s.limit - s.used), limit: s.limit };
    const prev = out.get(key);
    if (!prev || state.remaining > prev.remaining) out.set(key, state);
  }
  return out;
}
```

`web/src/captureScope.test.ts` — pin: entrypoint/other ids → undefined; route/node/provider ids parse; exactScopeRules matches only the single-dimension-equal rule (wide and sibling rules excluded); capturingEntities picks max-remaining among duplicates, skips wide rows, clamps remaining at 0, keys are `kind:id`.

- [ ] **Step 3: Events plumbing**

`events.ts`: `SnapshotMessage` gains `captures?: CaptureScope[]` (import the type); `parseLiveMessage` rejects non-array `captures` like `health`, and passes it through when present. Extend `events.test.ts` accordingly (valid array passes through; non-array → null).

- [ ] **Step 4: Graph build + badge**

`build.ts`: `GraphNodeData` gains `captured?: { remaining: number; limit: number }`. The builder's params interface gains `capturedEntities?: Map<string, { remaining: number; limit: number }>` (name it to match existing param style); when building each node, set `data.captured` from the map by graph id for route/node/provider nodes (entrypoint/unrouted never).

`nodes.tsx`: new `CaptureBadge({ captured }: { captured?: { remaining: number; limit: number } })` mirroring `DraftBadge`'s chrome but anchored bottom-right (`bottom: 5, right: 6`), `CameraOutlined`, `aria-label` and `title` = `t('捕获中（剩余 {remaining}/{limit}）', ...)` (add locale key: `'捕获中（剩余 {remaining}/{limit}）': 'Capturing (remaining {remaining}/{limit})'`), renders null without data. Add `<CaptureBadge captured={data.captured} />` inside `RouteNode`, `BindingNode`, `ProviderNode` only.

Extend `nodes.test.tsx`: a binding node with `captured: { remaining: 190, limit: 200 }` renders the badge (assert `data-status="captured"` and the tooltip string); without it, no badge.

- [ ] **Step 5: Overview state + NodePanel toggle**

`App.tsx` overview (where `entrypointHealth` state lives): add `const [captureRules, setCaptureRules] = useState<CaptureRule[]>([])` and `const capturedEntities = useMemo(() => capturingEntities(scopesFromRulesOrEvents), ...)` — simplest consistent source: keep BOTH the events `captures` (badge feed, updated every tick) and the panel's `listCaptureRules()` refetch feeding the same setter:

- On snapshot messages: if `msg.captures` present, store as `eventScopes` state.
- Badge input = `capturingEntities(eventScopes)`; panel toggle flips also update via refetch of `listCaptureRules()` → convert rules to scopes-shaped rows (`{route, node, provider, used, limit}`) and set `eventScopes` immediately (optimistic local state until the next tick overwrites with the same data).
- Pass `capturedEntities` into the graph builder call; pass `captureRules` (from `listCaptureRules()`, loaded when the overview mounts/panel opens) + `onCaptureRulesChange` into `NodePanel` via `renderNodePanel`.

`NodePanel`: compute `const scope = captureScopeOf(id)`. Only when `scope` exists, in the `最近会话` heading row (beside `仅错误`):

```tsx
<Switch
  size="small"
  checked={exactScopeRules(captureRules ?? [], scope.kind, scope.id).length > 0}
  loading={captureBusy}
  aria-label={translate('捕获')}
  title={translate('捕获')}
  onChange={(on) => void toggleCapture(on)}
/>
```

`toggleCapture(on)`: busy on; if on → `createCaptureRule({ [scope.kind]: scope.id, reason: 'panel:quick', limit: 200, ttlSeconds: 300 })` then `message.success(translate('捕获已开启'))`; if off → delete every `exactScopeRules(...)` via `deleteCaptureRule(rule.id)`. Finally refetch `listCaptureRules()`, call `onCaptureRulesChange(rules)`, busy off; errors → `message.error`.

Check how `NodePanel` currently receives props at both render sites (`renderNodePanel` in monitor mode; the other site at ~line 1005 is the edit-mode/standalone panel — thread the same props through both or gate the toggle to where rules are loaded; simplest: load rules inside `NodePanel` itself with `useEffect` on `[id]`, and call `onCaptureRulesChange` after refetch — the overview state is only needed for badges).

DOM test (`NodePanel` in jsdom, following `App.dom.test.tsx` patterns; mock `../api/client` capture functions like `Requests.dom.test.tsx` does):

- toggle absent for `entrypoint:e1`, present for `node:n1`/`route:r1`/`provider:p1`;
- with no rules, switch off; click on → `createCaptureRule` called with `{ node: 'n1', reason: 'panel:quick', limit: 200, ttlSeconds: 300 }`;
- with an existing exact rule, switch on; click off → `deleteCaptureRule` called with that rule's id; a wide rule for the same entity does NOT turn the switch on.

- [ ] **Step 6: Sessions activity list display**

`Requests.tsx` activity line: extend the label to include node/provider labels (or `*`) beside route/clientModel: `` `${routeLabel} · ${nodeLabel} · ${providerLabel} · ${r.clientModel || '*'} · ${r.reason} · ${r.used}/${r.limit}` `` using `entityLabel` with the loaded config's maps (check what's already in scope there — `labels`/`config` — and reuse; fall back to the raw id).

- [ ] **Step 7: Locale strings**

Add to `en-US.ts`: `'捕获': 'Capture'`, `'捕获中（剩余 {remaining}/{limit}）': 'Capturing (remaining {remaining}/{limit})'`. (Check `捕获已开启` already exists — reuse it.)

- [ ] **Step 8: Run the focused tests, then the web gate**

Run: `cd web && npx vitest run src/captureScope.test.ts src/graph/nodes.test.tsx src/api/events.test.ts src/api/client.test.ts && npm test && npx tsc --noEmit && npm run build`
Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add web/src
git commit -m "feat(web): one-click capture toggle in entity panel with graph badges"
```

---

### Task 4: Whole-branch verification

**Files:** none modified (record goes in this plan's Implementation record).

- [ ] **Step 1: Run the full gate**

```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```

Expected: all pass.

- [ ] **Step 2: Smoke the live flow (if a local server is available)**

Open the overview, select a node, flip the capture switch on: the node's card gains the bottom-right camera badge with remaining 200/200; a request through that node decrements the count on the next tick and lands in Sessions with `已捕获正文`; flipping off removes the badge. If no live server is handy, record that the eye-check was skipped — do not claim it.

## Implementation record

(Filled in per task as each completes: date/status, repo + commit SHA, files changed, tests/commands and results, review findings and fixes, deferred items.)

### Task 1 record
- Date/status: 2026-12-12, done.
- Repo + commit: cuttle `60f716412cd9e4cee72c3b591505970cf1d20273` (`feat(capture): add node and provider rule dimensions`); this record lands in the follow-up docs commit.
- Files changed: `internal/capture/capture.go` (Rule Node/Provider fields, AddRule/Start signatures, AND checks in the scan), `internal/rewriter/rewriter.go` (passes opts.Node/Provider to Start), `internal/admin/handlers_capture.go` (compiling call site with empty node/provider — Task 2 owns the real input/validation), `internal/capture/capture_test.go` (new TestRuleNodeProviderMatching/TestRuleDimensionsAreAND/TestRuleNodeProviderJSON + existing calls updated), `internal/stats/recorder_test.go` and `internal/gateway/reload_test.go` (test call sites updated to the new signatures, assertions unchanged).
- Tests/commands: RED `GOWORK=off go test ./internal/capture/ -run TestRule -count=1` failed to build (too many arguments / undefined Rule.Node) as expected; GREEN `GOWORK=off go test ./internal/capture/ ./internal/rewriter/ -count=1` ok; `GOWORK=off go build ./... && GOWORK=off go vet ./...` clean; full suite `GOWORK=off go test ./... -count=1` all packages ok.
- Review findings/fixes: none yet (review is dispatched separately).
- Deferred: admin node/provider input fields + existence validation (Task 2); no behaviour change for existing route+model rules (empty dimensions unconstrained).

### Task 2 record
- Date/status: 2026-12-12, done.
- Repo + commit: cuttle `ba4ea3e5` (`feat(admin): validate node/provider capture rules and stream capture scopes`); this record lands in the follow-up docs commit.
- Files changed: `internal/admin/handlers_capture.go` (captureRuleInput Node/Provider fields; handleCreateCapture validates all three ids in one locked section, 400 naming the kind; passes Node/Provider to AddRule), `internal/admin/handlers_events.go` (eventMessage Captures `json:"captures,omitempty"`, captureScopes() helper beside currentRouteHealth, filled in both snapshot writes), `internal/capture/capture.go` (CaptureScope type + Manager.Scopes() exact-scope projection over Rules()), `internal/admin/capture_test.go` (TestCaptureAPIRejectsUnknownNodeAndProvider — config fields ID/Name/Provider verified against config.go, brief shape used verbatim), `internal/admin/events_test.go` (eventSnapshot.Captures field, readRawSnapshot helper, TestSnapshotCarriesCaptures: node row present, wide route+node rule excluded, captures absent on fresh server).
- Tests/commands: RED `GOWORK=off go test ./internal/admin/ -run 'TestCaptureAPI|TestSnapshotCarriesCaptures' -count=1` failed to build (`undefined: capture.CaptureScope`) before implementation; GREEN `GOWORK=off go test ./internal/admin/ ./internal/capture/ -count=1` ok; `GOWORK=off go build ./... && GOWORK=off go vet ./...` clean; full suite `GOWORK=off go test ./... -count=1` all 17 packages ok (admin 21.6s).
- Review findings/fixes: none yet (review is dispatched separately).
- Deferred: frontend panel toggle + graph badge (Task 3); Session-page modal gains no node/provider pickers (spec non-goal).

### Task 3 record
- Date/status: 2026-12-12, done.
- Repo + commit: cuttle `921a75cd` (`feat(web): one-click capture toggle in entity panel with graph badges`); this record lands in the follow-up docs commit. The controller-ruling backend fix (`capture.Manager.Scopes()` skips clientModel rules) rides in the same feat commit, with its rationale in the commit body.
- Files changed: `web/src/api/types.ts` (CaptureRule node/provider, new CaptureScope), `web/src/api/client.ts` (createCaptureRule input node/provider), `web/src/captureScope.ts` + `captureScope.test.ts` (new: captureScopeOf, exactScopeRules — never matches a rule with a clientModel glob, capturingEntities), `web/src/api/events.ts` (SnapshotMessage.captures + parseLiveMessage array validation), `web/src/graph/build.ts` (GraphNodeData.captured, buildGraph param from the capturedEntities map for route/node/provider only), `web/src/graph/nodes.tsx` (CaptureBadge bottom-right CameraOutlined, rendered in Route/Binding/Provider nodes only), `web/src/App.tsx` (NodePanel Switch in the 最近会话 row for route/node/provider ids, loads rules itself and lifts refetches via onCaptureRulesChange; overview captureScopes/captureRules state beside entrypointHealth, events captures feed badges with absent = cleared, panel refetch converts exact rules to scope rows optimistically), `web/src/pages/Topology.tsx` (capturedEntities prop; live re-decoration effect so badges update without rebuilding structure/positions), `web/src/pages/Requests.tsx` (activity line shows route · node · provider · clientModel labels), `web/src/locales/en-US.ts` ('捕获中（剩余 {remaining}/{limit}）'), `internal/capture/capture.go` (Scopes() skips ClientModel rules) + `capture_test.go` (TestScopesSkipClientModelRules). Tests extended: events.test.ts, client.test.ts, nodes.test.tsx, build.test.ts, App.dom.test.tsx (switch presence/absence, create payload, delete on off, wide rule stays off).
- Tests/commands: `npx vitest run src/captureScope.test.ts src/graph/nodes.test.tsx src/api/events.test.ts src/api/client.test.ts src/graph/build.test.ts` 5 files/78 tests pass; `npx vitest run src/App.dom.test.tsx src/App.test.tsx` 33 pass (antd Switch clicks work in jsdom here); full web gate `npm test` 60 files/610 tests pass, `npx tsc --noEmit` clean, `npm run build` ok; Go `GOWORK=off go build ./... && GOWORK=off go vet ./...` clean, `GOWORK=off go test ./... -count=1` all 17 packages ok.
- Review findings/fixes: none yet (review is dispatched separately). Self-review fix during the task: snapshot captures absence now clears badges (`msg.captures ?? []`) because the server omits the field when no exact rule is active — expiry must clear badges (spec), unlike entrypointHealth which keeps previous rows.
- Deferred: live eye-check of toggle + badge against a running server (Task 4); Task 2 review's tick-path test hardening stays deferred per controller.

### Task 4 record
- Date/status: 2026-12-12, done (verification + final review).
- Repo + commits: cuttle `60f71641` (T1) `ca5b6ae9` (T1 record) `ba4ea3e5` (T2) `85ec3fcb` (T2 record) `921a75cd` (T3) `4de4e269` (T3 record) `2b0573bc` (T3 fix round 1); this record lands in the follow-up docs commit.
- Files changed: none in Task 4 itself (verification only).
- Tests/commands (controller-run, independent of implementer claims): `cd web && npm test` 60 files / 612 tests pass; `npx tsc --noEmit` clean; `npm run build` ok. `GOWORK=off go build ./... && GOWORK=off go vet ./...` clean; `GOWORK=off go test ./... -count=1` all 17 packages pass.
- Review findings/fixes: T1 Approved (1 minor: rewriter forwarding unpinned — also-deferred at final triage); T2 Approved (controller ruling: route+clientModel rules never count as exact scopes — applied in T3 to backend Scopes() + frontend exactScopeRules with tests; tick-path test hardening also-deferred); T3 round 1 Needs fixes (blocker: overview `captureRules=[]` shadowed panel load; Important: sequential-delete wedge; Minor: edge-shaped ids accepted) → fix round 1 `2b0573bc` → scoped re-review clean (3/3 ADDRESSED). Final whole-branch review: SHIP; remaining follow-ups tracked, not blockers: on-path success toast before refetch, predicate copy #3 in App.tsx projection, handleReset not clearing captureRules, empty-suffix captureScopeOf guard, delete-404-as-success on off-path.
- Deferred: live eye-check (toggle→badge→decrement→Sessions against a running server) NOT done — unit/DOM/SSR evidence covers each link separately; no visual verification claimed. Rewriter-forwarding pin test (T1 minor) and tick-path pin (T2 minor) also-deferred per final triage.
