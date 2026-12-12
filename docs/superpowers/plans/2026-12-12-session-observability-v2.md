# Session Observability v2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Upgrade the Sessions page (`web/src/pages/Requests.tsx`) from a single-metric request/error list into a filter-aware observability workbench with 4-metric `SessionChart` switching, Pointer Events brush zoom (`zoomStack`), KPI summary with period-over-period delta (`KpiStrip`), and clickable 7-dimension facet cross-filtering (`BreakdownPanel`), backed by extended `GET /api/stats/series` and new `GET /api/stats/breakdown` endpoints with zero database schema changes.

**Architecture:** Reuse `stats.Filter.where()`, `failedExpr`, the exact `earlyFinishExpr` from `internal/stats/store.go:1540`, and `(*Server).requestFilter(r)` across `GET /api/requests`, `GET /api/stats/series`, and `GET /api/stats/breakdown`. Extend `SeriesPoint` in place with optional token/quality/latency fields (computing per-bucket TTFT P50/P95 only when `metric=latency`). Compute exact TTFT P50/P95 in `WindowKPI` and weighted `AvgTTFTMS` in `BreakdownItem` in a single `GROUP BY` query (zero N+1 scans). Keep zero new npm dependencies on the frontend.

**Tech Stack:** Go (`internal/stats`, `internal/admin`, SQLite via `modernc.org/sqlite`), React 18.3, Ant Design 5.22, TypeScript, inline SVG, Vitest 2.1 (`renderToStaticMarkup` + jsdom).

**Spec:** `docs/superpowers/specs/2026-12-12-session-observability-v2-design.md`
**Target Path:** `docs/superpowers/plans/2026-12-12-session-observability-v2.md`

## Global Constraints

- No database schema migrations (`requests` / `request_attempts` / `rollups` tables unchanged).
- No new npm or Go dependencies.
- All Go commands run from repo root with `GOWORK=off`; Go gate: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`.
- Web gate, from `web/`: `npm test`, then `npx tsc --noEmit`, then `npm run build`.
- Admin endpoints live under `requireAuth`; list-shaped JSON fields return `[]`, never `null`.
- Console strings are Chinese with matching English entries in `web/src/locales/en-US.ts` (`i18n.test.ts` must pass).
- Code comments in English only. Commit after each task.

## Review Focus

- **Exact `EarlyFinish` parity:** `earlyFinishExpr` MUST match `internal/stats/store.go:1540` verbatim (`subagent = 1 AND status = 200 AND error = '' AND finish_reason = 'stop' AND output_tokens <= 200`) so clicking the KPI `早停` pivot (`?early=1`) matches the KPI count 1:1.
- **1:1 clickable `groupBy` whitelist:** `GET /api/stats/breakdown` accepts only the 7 dimensions that map directly to existing frontend filters (`node`, `provider`, `route`, `client_model`, `gateway_key`, `finish_reason`, `error_class`); anything else returns `400`.
- **Zero N+1 SQLite scans:** `BreakdownItem` reports `avgTtftMs` from the single `GROUP BY` query (and `Others` computes weighted average from remaining sums); exact P50/P95 is computed only once for `WindowKPI` (and `Previous` when `compare=1`).
- **No `0ms` latency valleys & no dirty-data negative heights:** Empty/non-streaming buckets emit `null` (omitted in JSON) for latency/TPS; `barStackSegments` clamps `cachedTokens <= inputTokens` and `errors + retriedRequests <= requests`.
- **jsdom URL isolation:** `Requests.dom.test.tsx` resets `window.history.replaceState(null, '', '/')` in `beforeEach` so URL-synced filters never leak across tests.
- **Fault isolation & `zoomStack` reset:** Rejected `getSeries` or `getBreakdown` never blanks the request list; changing the range preset clears `zoomStack`.

---

### Task 1: Backend multi-metric `Series` extension

**Files:**
- Modify: `internal/stats/store.go` (extract verbatim `earlyFinishExpr` constant from line 1540 and reuse in `Filter.where()`)
- Modify: `internal/stats/series.go` (extend `SeriesPoint`, add `SeriesOptions` / `SeriesWithOptions`, on-demand per-bucket TTFT P50/P95)
- Modify: `internal/admin/handlers_stats.go` (`handleSeries` parses optional `metric` query param)
- Test: `internal/stats/series_test.go`, `internal/admin/series_test.go`

**Interfaces:**
- Consumes: `stats.Filter`, `Filter.where()`, `failedExpr`, `earlyFinishExpr`, `Server.requestFilter`.
- Produces: `SeriesPoint` extended JSON (`retriedRequests`, `truncated`, `earlyFinish`, `inputTokens`, `outputTokens`, `cachedTokens`, `ttftP50Ms`, `ttftP95Ms`, `tps` with `omitempty`); `GET /api/stats/series?metric=traffic|tokens|latency|quality` (`400` on unknown `metric`).

- [ ] **Step 1: Write the failing store & handler tests**

In `internal/stats/series_test.go`:
- Add `TestSeriesExtendedScalars`: insert streaming + non-streaming requests across 2 buckets including `retries > 0`, `truncated = true`, an `EarlyFinish` subagent row (`subagent=true, status=200, finish_reason="stop", output_tokens=0` and `output_tokens=80`), and non-zero tokens/TTFT/duration. Assert `SeriesWithOptions` totals match `Query(Filter{EarlyFinish: true})` exactly and `TPS` matches `output / ((duration - ttft)/1000)`.
- Add `TestSeriesLatencyQuantiles`: with `IncludeLatency: true`, assert bucket 0 has exact `TTFTP50MS`/`TTFTP95MS`, non-streaming bucket 1 has `nil`, and `IncludeLatency: false` omits them.

In `internal/admin/series_test.go`:
- Add `TestSeriesMetricParam`: assert `metric=latency` populates `ttftP50Ms`/`ttftP95Ms`, `metric=traffic` omits them, and `metric=bogus` returns `400`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/stats/ ./internal/admin/ -run TestSeries -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `earlyFinishExpr`, `SeriesWithOptions`, and `handleSeries` metric param**

- In `internal/stats/store.go`: define `const earlyFinishExpr = "subagent = 1 AND status = 200 AND error = '' AND finish_reason = 'stop' AND output_tokens <= 200"` (or `fmt.Sprintf` with `earlyFinishMaxTokens`) and reuse verbatim in `Filter.where()`.
- In `internal/stats/series.go`: extend `SeriesPoint`, delegate `Series` to `SeriesWithOptions`, aggregate counts/tokens/TPS in the main `GROUP BY b` query, and run the ordered `(b, ttft_ms)` scan only when `opt.IncludeLatency` is true.
- In `internal/admin/handlers_stats.go`: validate `metric` (`"" | "traffic" | "tokens" | "latency" | "quality"`, else `400`).

- [ ] **Step 4: Run Go verification gate for Task 1**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./internal/stats/ ./internal/admin/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/stats/store.go internal/stats/series.go internal/stats/series_test.go internal/admin/handlers_stats.go internal/admin/series_test.go
git commit -m "feat(stats): extend session series with tokens, quality and latency quantiles"
```

---

### Task 2: Backend filter-aware `Breakdown` & `WindowKPI` endpoint

**Files:**
- Create: `internal/stats/breakdown.go`
- Create: `internal/stats/breakdown_test.go`
- Modify: `internal/admin/handlers_stats.go` (`handleBreakdown`, label resolution)
- Modify: `internal/admin/server.go` (register `GET /api/stats/breakdown`)
- Create: `internal/admin/breakdown_test.go`

**Interfaces:**
- Consumes: `stats.Filter`, `Filter.where()`, `failedExpr`, `earlyFinishExpr`, `Server.requestFilter`, `validateRequestFilters`, `Server.newLabelSet`.
- Produces: `stats.WindowKPI`, `stats.BreakdownItem` (with `AvgTTFTMS *int64`), `stats.BreakdownResult`, `(*Store).Breakdown(ctx, f, opt)`, and `GET /api/stats/breakdown?groupBy=node|provider|route|client_model|gateway_key|finish_reason|error_class&limit=6&compare=1&<filters>`.

- [ ] **Step 1: Write the failing store & handler tests**

Create `internal/stats/breakdown_test.go`:
- `TestBreakdownGroupsAndOthers`: insert 8 nodes; query `groupBy="node", limit=3`; assert `KPI` (`TotalAttempts`, `CacheHitRate`, `TTFTP50MS`, `TTFTP95MS`, `TPS`, `EarlyFinish`), `Items` (len 3, with `AvgTTFTMS`), and `Others` (weighted `AvgTTFTMS` + summed counts of the remaining 5 nodes).
- `TestBreakdownComparePreviousWindow`: verify `Previous` reflects `[from-(to-from), from)` under identical filters.
- `TestBreakdownRejectsUnknownGroupBy`: assert `"error_stage"`, `"model"`, and `"bogus"` return an error.

Create `internal/admin/breakdown_test.go`:
- Verify auth, `Label` resolution via `newLabelSet`, `400` on unknown `groupBy`, and `200` + `items: []` on unknown `entrypoint`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/stats/ ./internal/admin/ -run TestBreakdown -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/stats/breakdown.go` and `handleBreakdown`**

- Whitelist strictly the 7 clickable dimensions (`node`, `provider`, `route`, `client_model`, `gateway_key`, `finish_reason`, `error_class`).
- Compute `windowKPI` (aggregate query + single ordered `ttft_ms` scan for P50/P95); compute `Previous` when `opt.Compare` is true.
- Single `GROUP BY` query returning counts, tokens, `ttft_sum`, and `ttft_cnt` per group; fold rows beyond `limit` into `Others` and derive `AvgTTFTMS` from `ttft_sum / ttft_cnt` (zero N+1 queries).
- Wire `handleBreakdown` and register `GET /api/stats/breakdown` in `internal/admin/server.go`.

- [ ] **Step 4: Run Go verification gate for Task 2**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./internal/stats/ ./internal/admin/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/stats/breakdown.go internal/stats/breakdown_test.go internal/admin/handlers_stats.go internal/admin/server.go internal/admin/breakdown_test.go
git commit -m "feat(stats): add filter-aware KPI and 7-dimension breakdown endpoint"
```

---

### Task 3: Frontend API types, client & `sessionBars.ts` pure helpers

**Files:**
- Modify: `web/src/api/types.ts` (extend `SeriesPoint`; add `SessionChartMetric`, `TimeRange`, `BreakdownDimension` (7 values), `WindowKPI`, `BreakdownItem` with `avgTtftMs?`, `BreakdownResponse`)
- Modify: `web/src/api/client.ts` (shared `appendRequestFilters` with `finish`/`truncated`/`early`; extend `getSeries` with `metric`; add `getBreakdown`)
- Modify: `web/src/charts/sessionBars.ts` (extended `Bar`, sub-15m `bucketFor`, `barStackSegments`, `splitLatencyPaths` reusing `balanceLine.ts`, `indexFromClientX`, `rangeFromBrush`)
- Test: `web/src/charts/sessionBars.test.ts`, `web/src/api/client.test.ts`

**Interfaces:**
- Consumes: `monotonePath` from `web/src/charts/balanceLine.ts`, Task 1 & Task 2 HTTP contracts.
- Produces: typed `getSeries`, `getBreakdown`, and pure chart/brush helpers.

- [ ] **Step 1: Write the failing unit tests**

- `sessionBars.test.ts`: `bucketFor` (sub-15m seconds to 7d hours), `barStackSegments` (4 modes + dirty-data clamping), `splitLatencyPaths` (`null` gap splitting + single-point detection), `indexFromClientX` & `rangeFromBrush` (forward/reverse drag + single click).
- `client.test.ts`: `getSeries` with `metric=latency`, `finish`, `truncated`, `early`; `getBreakdown` URL & params.

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd web && npx vitest run src/charts/sessionBars.test.ts src/api/client.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement types, client helpers, and `sessionBars.ts`**

- Extract `appendRequestFilters` in `client.ts`; implement `sessionBars.ts` with zero React/DOM imports.

- [ ] **Step 4: Run Vitest & TypeScript check**

Run: `cd web && npx vitest run src/charts/sessionBars.test.ts src/api/client.test.ts && npx tsc --noEmit`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/types.ts web/src/api/client.ts web/src/api/client.test.ts web/src/charts/sessionBars.ts web/src/charts/sessionBars.test.ts
git commit -m "feat(web): add multi-metric series, breakdown client and brush math helpers"
```

---

### Task 4: Upgraded `SessionChart.tsx` + new `KpiStrip.tsx` & `BreakdownPanel.tsx`

**Files:**
- Modify: `web/src/components/SessionChart.tsx`
- Create: `web/src/components/KpiStrip.tsx`
- Create: `web/src/components/BreakdownPanel.tsx`
- Test: `web/src/components/SessionChart.test.tsx`, `web/src/components/KpiStrip.test.tsx`, `web/src/components/BreakdownPanel.test.tsx`

**Interfaces:**
- Consumes: Task 3 types & helpers.
- Produces: `<SessionChart />` (4 metrics, `vectorEffect="non-scaling-stroke"`, single-point circles, Pointer Events brush zoom, HTML tooltip), `<KpiStrip />`, `<BreakdownPanel />`.

- [ ] **Step 1: Write the failing component tests**

- `SessionChart.test.tsx`: 4 metrics, single-point latency `<circle>`, `pointerDown -> pointerMove (>4px) -> pointerUp` brush range, click toggle, empty/no-latency/failed states.
- `KpiStrip.test.tsx`: 4 KPI cards, delta badges, `—` fallbacks, pivot click callbacks.
- `BreakdownPanel.test.tsx`: Top-N bars + `Others` (with `avgTtftMs`), active highlight, click-to-toggle cross-filtering across all 7 dimensions.

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd web && npx vitest run src/components/SessionChart.test.tsx src/components/KpiStrip.test.tsx src/components/BreakdownPanel.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement `SessionChart.tsx`, `KpiStrip.tsx`, and `BreakdownPanel.tsx`**

- `SessionChart.tsx`: 92px desktop / 72px mobile inline SVG, `touchAction: 'pan-y'`, `setPointerCapture`, `data-role="brush-selection"`, dimmed unselected bars (`opacity={0.35}`), clamped HTML tooltip.
- `KpiStrip.tsx` & `BreakdownPanel.tsx`: responsive Ant Design + `useIsMobile()` layout.

- [ ] **Step 4: Run Vitest & TypeScript check**

Run: `cd web && npx vitest run src/components/SessionChart.test.tsx src/components/KpiStrip.test.tsx src/components/BreakdownPanel.test.tsx && npx tsc --noEmit`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/SessionChart.tsx web/src/components/SessionChart.test.tsx web/src/components/KpiStrip.tsx web/src/components/KpiStrip.test.tsx web/src/components/BreakdownPanel.tsx web/src/components/BreakdownPanel.test.tsx
git commit -m "feat(web): upgrade SessionChart with brush zoom and add KpiStrip and BreakdownPanel"
```

---

### Task 5: `Requests.tsx` integration, isolated URL filter sync, `zoomStack` & i18n

**Files:**
- Modify: `web/src/pages/Requests.tsx`
- Modify: `web/src/locales/en-US.ts`
- Test: `web/src/pages/Requests.dom.test.tsx`, `web/src/i18n.test.ts`

**Interfaces:**
- Consumes: Task 3 client and Task 4 components.
- Produces: Unified filter-aware Sessions page with whitelisted URL query sync, primary bar + 「更多筛选」 Popover (`finish`, `truncated`, `early`), Active Filter Chips, multi-level `zoomStack`, and fault-isolated parallel loading.

- [ ] **Step 1: Write the failing page integration tests**

In `web/src/pages/Requests.dom.test.tsx` (add `beforeEach(() => window.history.replaceState(null, '', '/'))` for jsdom isolation):
- Mock `getBreakdown` alongside `getSeries` and `getRequests`.
- Assert filter parity across all 3 calls, Breakdown click → Active Chip → `×` clear, 2-level `zoomStack` pop and preset reset, fault isolation when `getBreakdown`/`getSeries` reject, and zero redundant `getRequests`/`getBreakdown` on non-latency `metric` switch.

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd web && npx vitest run src/pages/Requests.dom.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Wire `Requests.tsx` and update `en-US.ts`**

- Replace unfiltered `getErrorSummary` block with `KpiStrip` backed by `getBreakdown({ ..., compare: true })`.
- Extend `RANGES` to `15m / 1h / 6h / 24h / 7d`; move secondary/quality filters into 「更多筛选」 `Popover`.
- Sync whitelisted filter params via `history.replaceState` (cleaning up non-whitelisted state cleanly) and wire `zoomStack`.
- Add `TTFT` and `Cache%` to `ListCard` subtitle and update `web/src/locales/en-US.ts`.

- [ ] **Step 4: Run full Web & Go gates**

Run:
```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```
Expected: ALL PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/Requests.tsx web/src/pages/Requests.dom.test.tsx web/src/locales/en-US.ts
git commit -m "feat(web): integrate KPI strip, breakdown cross-filtering and brush zoom in Sessions"
```