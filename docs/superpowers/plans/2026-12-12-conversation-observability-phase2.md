# Conversation Observability Phase 2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Persist hashed `conversation_id` and `agent_id` on recorded requests, extract and store a redacted first-turn user title in an indexed `conversations` table (behind `config.Stats.ConversationTitle`), expose filter-aware multi-turn conversation list & full-retention detail endpoints, and add a Conversations view plus per-turn context token growth curve (`ConversationCurve`) to the Sessions page.

**Architecture:** Extract `SessionIdentity(h http.Header) (conversationID, agentID string)` into `internal/agent/session.go` shared by `internal/gateway/session.go` (byte-identical sticky key) and `internal/stats/recorder.go`. Add `extractConversationTitle(uri, body)` in `internal/rewriter/title.go` (multi-protocol parsing, XML noise stripping, secret redaction, 120-rune truncation) with idempotent `Facts.AddConversationTitle` and bounded short-circuiting. Persist `conversation_id`/`agent_id` on `requests` via `ensureColumns`, upsert `conversations(conversation_id, title, first_ts, updated_at)` on every conversation turn, and prune expired rows in `Store.Cleanup` via indexed `updated_at < ?`. Expose `GET /api/stats/conversations` and full-retention `GET /api/stats/conversations/{id}`, and wire `ConversationList` + `ConversationCurve` into `Requests.tsx` and `RequestDetailDrawer`.

**Tech Stack:** Go (`internal/agent`, `internal/config`, `internal/rewriter`, `internal/gateway`, `internal/stats`, `internal/admin`, SQLite via `modernc.org/sqlite`), React 18.3, Ant Design 5.22, TypeScript, inline SVG, Vitest 2.1.

**Spec:** `docs/superpowers/specs/2026-12-12-conversation-observability-phase2-design.md`
**Prerequisite Plan:** `docs/superpowers/plans/2026-12-12-session-observability-v2.md`
**Target Path:** `docs/superpowers/plans/2026-12-12-conversation-observability-phase2.md`

## Global Constraints

- Never persist raw session/agent header values or full request bodies; store SHA-256 hex IDs and redacted single-line titles (≤120 runes) only.
- `gateway.clientIDFromRequest` output must remain byte-for-byte identical so sticky routing has zero regression.
- Config struct is `config.Stats` (`internal/config/config.go:73`) with camelCase YAML tag `yaml:"conversationTitle,omitempty" json:"conversationTitle,omitempty"`, defaulting to `true` when `nil`.
- Cleanup method is `(*Store).Cleanup` (`internal/stats/store.go:1394`), using indexed `DELETE FROM conversations WHERE updated_at < ?` (never `NOT IN (SELECT DISTINCT ...)`).
- No `go-gost/x` modifications; no new npm or Go dependencies.
- Go gate (repo root): `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`.
- Web gate (`web/`): `npm test && npx tsc --noEmit && npm run build`.
- Console strings are Chinese with matching English entries in `web/src/locales/en-US.ts`. Code comments English only. Commit after each task.

## Review Focus

- **XML noise must never leak into titles:** Strip `<system-reminder>` / `<ide_opened_file>` / `<command-name>` blocks before picking the first non-empty user text.
- **Idempotent & low-overhead extraction:** `Facts.AddConversationTitle` only writes when empty (retry-safe), and bounded memory short-circuiting avoids re-parsing huge JSON bodies on turns 2..N of already-titled conversations.
- **Subagent & `count_tokens` turns never write titles:** Only `!req.Subagent` requests pass non-empty `ConversationTitle`; `ON CONFLICT` updates `updated_at` on every turn but only fills `title` when `conversations.title == ''`.
- **Full-retention conversation detail:** `GET /api/stats/conversations/{id}` returns all retained turns (up to 1000, setting `truncatedTurns: true` if exceeded) rather than clipping to a 15m/1h window; optional `from`/`to` only sets `inWindow`.
- **Never group empty `conversation_id`:** `GET /api/stats/conversations` filters `conversation_id != ''` and returns `ungroupedCount` separately.
- **Subagent turns never trigger Compaction false positives:** Compaction compares consecutive main-agent (`subagent == false`) turns only.
- **jsdom URL isolation:** `Requests.dom.test.tsx` resets `window.history.replaceState(null, '', '/')` in `beforeEach`.

---

### Task 1: Shared `agent.SessionIdentity` & gateway refactor

**Files:**
- Create: `internal/agent/session.go`
- Create: `internal/agent/session_test.go`
- Modify: `internal/gateway/session.go` (delegate to `agent.SessionIdentity`)
- Test: `internal/gateway/session_test.go`, `internal/gateway/sticky_test.go`

**Interfaces:**
- Produces: `agent.SessionIdentity(h http.Header) (conversationID, agentID string)`.

- [ ] **Step 1: Write the failing unit tests**

Create `internal/agent/session_test.go` covering all 8 session headers priority, `x-claude-code-agent-id` pairing, empty-header handling, and 64-char SHA-256 hex output.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/agent/ -run TestSessionIdentity -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `internal/agent/session.go` and refactor `internal/gateway/session.go`**

Move header list and hashing to `internal/agent/session.go`; delegate `gateway.clientIDFromRequest` with byte-identical output.

- [ ] **Step 4: Run Go verification gate for Task 1**

Run: `GOWORK=off go test ./internal/agent/ ./internal/gateway/ -count=1 && GOWORK=off go build ./... && GOWORK=off go vet ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/agent/session.go internal/agent/session_test.go internal/gateway/session.go
git commit -m "refactor(agent): extract shared SessionIdentity helper for sticky routing and stats"
```

---

### Task 2: First-turn title extractor (`rewriter/title.go`), `config.Stats` switch & `stats.Facts`

**Files:**
- Create: `internal/rewriter/title.go`
- Create: `internal/rewriter/title_test.go`
- Modify: `internal/config/config.go` (`Stats.ConversationTitle *bool` with camelCase `yaml:"conversationTitle,omitempty"` + `ConversationTitleValue() bool`)
- Modify: `internal/stats/facts.go` (`Fact.ConversationTitle`, idempotent `AddConversationTitle(sid, title string)`, `HasConversationTitle(sid string) bool`)
- Modify: `internal/rewriter/rewriter.go` (`Sink` interface, `Options.ConversationTitle bool`, invoke extractor on request direction only when not already set on `sid`)
- Modify: `internal/gateway/build.go` (wire `cfg.Stats.ConversationTitleValue()` into `rewriter.Options`)
- Test: `internal/rewriter/title_test.go`, `internal/stats/facts_test.go`, `internal/config/config_test.go`

**Interfaces:**
- Consumes: `isCountTokensURI` (`internal/rewriter/rewriter.go`), `config.Stats`.
- Produces: `extractConversationTitle(uri, body)`, idempotent `Facts.AddConversationTitle`, `config.Stats.ConversationTitleValue()` (default `true`).

- [ ] **Step 1: Write the failing unit tests**

- `internal/rewriter/title_test.go`: Anthropic Messages (string & block array with `<system-reminder>`), OpenAI Chat, OpenAI Responses, Gemini, secret redaction (`sk-...`, `Bearer ...`, `ghp_...`, `AIza...`), 120-rune Chinese truncation, `/count_tokens` skip, noise-only skip.
- `internal/stats/facts_test.go`: `AddConversationTitle` is idempotent on retries (first non-empty title wins).
- `internal/config/config_test.go`: `config.Stats.ConversationTitleValue()` defaults to `true`, parses camelCase `conversationTitle: false`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/rewriter/ ./internal/stats/ ./internal/config/ -run "Test.*Title" -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `title.go`, `config.Stats` field, `Facts` methods & rewriter wiring**

- Implement `internal/rewriter/title.go` with compiled regexes and multi-protocol extraction.
- Add `ConversationTitle *bool` (`yaml:"conversationTitle,omitempty" json:"conversationTitle,omitempty"`) to `config.Stats`.
- Extend `stats.Facts` and `rewriter.Sink` with `AddConversationTitle` (and short-circuit check when title already recorded on `sid`).
- Pass `cfg.Stats.ConversationTitleValue()` in `internal/gateway/build.go`.

- [ ] **Step 4: Run Go verification gate for Task 2**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./internal/rewriter/ ./internal/stats/ ./internal/config/ ./internal/gateway/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/rewriter/title.go internal/rewriter/title_test.go internal/rewriter/rewriter.go internal/rewriter/helpers_test.go internal/config/config.go internal/config/config_test.go internal/stats/facts.go internal/stats/facts_test.go internal/gateway/build.go
git commit -m "feat(rewriter): extract redacted first-turn conversation title across protocols"
```

---

### Task 3: Schema extension (`requests` + `conversations`), recorder persistence & indexed `Store.Cleanup`

**Files:**
- Modify: `internal/stats/store.go` (`Request`, `Filter`, `conversations` table + `idx_conversations_updated_at`, `ensureColumns`, `idx_requests_conversation_ts`, `Insert`, `Query`, `Get`, `Cleanup`, `Filter.where()`)
- Modify: `internal/stats/recorder.go` (populate `ConversationID`, `AgentID`, and non-subagent `ConversationTitle`)
- Test: `internal/stats/store_test.go`, `internal/stats/recorder_test.go`

**Interfaces:**
- Consumes: `agent.SessionIdentity` (Task 1), `Fact.ConversationTitle` (Task 2), `clientRequestHeaders`.
- Produces: persisted `requests.conversation_id` / `requests.agent_id`, `conversations(conversation_id, title, first_ts, updated_at)`, `Filter.ConversationID`, and indexed `Store.Cleanup`.

- [ ] **Step 1: Write the failing tests**

- In `internal/stats/store_test.go`:
  - `Insert` + `Get` round-trips `ConversationID`/`AgentID`; `Filter{ConversationID}` filters `Query`.
  - First non-subagent `Insert` sets `conversations.title`; turn 2 updates `updated_at` without overwriting `title`; subagent turn updates `updated_at` without writing `title`; empty turn 1 title gets filled by turn 2.
  - `Store.Cleanup` deletes `conversations` with `updated_at < requestsBefore` while preserving active conversations.
- In `internal/stats/recorder_test.go`: assert `Record` writes hashed `ConversationID`/`AgentID` from `OriginalRequest.Header` and drops `ConversationTitle` when `Subagent == true`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/stats/ -run "Test.*Conversation" -count=1`
Expected: FAIL.

- [ ] **Step 3: Update `store.go` and `recorder.go`**

- Add `conversations` table, `idx_conversations_updated_at`, `ensureColumns` for `conversation_id`/`agent_id`, and `idx_requests_conversation_ts`.
- Upsert `conversations` inside `Store.Insert`'s transaction whenever `r.ConversationID != ""` (passing `title = ""` for subagent turns so `updated_at` advances without overwriting `title`).
- Add `DELETE FROM conversations WHERE updated_at < ?` in `Store.Cleanup` (line ~1394).
- Wire `ConversationID`, `AgentID`, and `ConversationTitle` in `Recorder.Record`.

- [ ] **Step 4: Run Go verification gate for Task 3**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./internal/stats/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/stats/store.go internal/stats/recorder.go internal/stats/store_test.go internal/stats/recorder_test.go
git commit -m "feat(stats): persist conversation_id, agent_id and indexed conversations metadata"
```

---

### Task 4: Conversation aggregation store & admin endpoints

**Files:**
- Create: `internal/stats/conversations.go`
- Create: `internal/stats/conversations_test.go`
- Modify: `internal/admin/handlers_stats.go` (`requestFilter` reads `?conversation=`, add `handleConversations`, `handleConversationDetail`, expose `conversationId` on `requestView` and `conversationTitle` on `handleRequest`)
- Modify: `internal/admin/server.go` (register `GET /api/stats/conversations` and `GET /api/stats/conversations/{id}`)
- Create: `internal/admin/conversations_test.go`

**Interfaces:**
- Consumes: `stats.Filter`, `conversations` table, `failedExpr`, `agent.ClientOf`, `Server.requestFilter`, `Server.newLabelSet`.
- Produces: `GET /api/stats/conversations` (`ConversationListResult`), full-retention `GET /api/stats/conversations/{id}` (`ConversationDetail` with per-turn `inWindow`), and `?conversation=<id>` filter support.

- [ ] **Step 1: Write the failing store & handler tests**

Create `internal/stats/conversations_test.go`:
- `TestConversationsListAndUngrouped`: verify `LEFT JOIN conversations.title`, `UngroupedCount`, exclusion of `conversation_id = ''`, `MainTurns`/`SubagentTurns`/`DistinctNodes`/`CacheHitRate`/`Compactions`, and `sort` options.
- `TestConversationDetailFullRetentionAndCompaction`: insert turns spanning 40 minutes, pass a 15-minute `windowFrom`/`windowTo`, and assert ALL turns are returned in order (`T1..Tn` intact, earlier turns have `InWindow == false`, recent turns have `InWindow == true`); verify subagent turns never trigger `CompactionDrop`; verify >1000 rows caps at 1000 with `TruncatedTurns = true`.

Create `internal/admin/conversations_test.go`:
- Verify auth, `400` on invalid `sort`, `404` on unknown ID, `nodeName`/`providerName` resolution, `title` in list/detail/single-request responses, and `?conversation=` filtering on `/api/requests` and `/api/stats/series`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `GOWORK=off go test ./internal/stats/ ./internal/admin/ -run TestConversation -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement `conversations.go` and admin handlers**

- Implement `Store.Conversations(ctx, f, opt)` and full-retention `Store.ConversationDetail(ctx, id, windowFrom, windowTo)` joining `conversations.title`.
- Wire `handleConversations`, `handleConversationDetail`, `?conversation=` in `requestFilter`, `conversationId`/`conversationTitle` in request views, and routes in `server.go`.

- [ ] **Step 4: Run Go verification gate for Task 4**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./internal/stats/ ./internal/admin/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/stats/conversations.go internal/stats/conversations_test.go internal/admin/handlers_stats.go internal/admin/server.go internal/admin/conversations_test.go
git commit -m "feat(stats): add multi-turn conversation list and full-retention detail endpoints"
```

---

### Task 5: Frontend `conversationCurve.ts`, `ConversationCurve.tsx` & `ConversationList.tsx`

**Files:**
- Modify: `web/src/api/types.ts` (add `conversationId?` / `conversationTitle?` to `RequestRow`; add `ConversationSummary`, `ConversationListResult`, `ConversationTurn` with `inWindow?`, `ConversationDetail`)
- Modify: `web/src/api/client.ts` (pass `conversation` in `appendRequestFilters`; add `getConversations`, `getConversationDetail`)
- Create: `web/src/charts/conversationCurve.ts`
- Create: `web/src/components/ConversationCurve.tsx`
- Create: `web/src/components/ConversationList.tsx`
- Test: `web/src/charts/conversationCurve.test.ts`, `web/src/components/ConversationCurve.test.tsx`, `web/src/components/ConversationList.test.tsx`

**Interfaces:**
- Consumes: Task 4 HTTP contracts, `formatCount`, `formatDateTime`, `translate`, `ListCard`.
- Produces: `buildTurnBars`, `<ConversationCurve turns truncatedTurns onSelectTurn />`, `<ConversationList conversations ungroupedCount loading onSelectConversation />`.

- [ ] **Step 1: Write the failing unit & component tests**

- `conversationCurve.test.ts`: `cached > input` clamping, `subagent` vs main-agent coloring, `compactionDrop` flag, `inWindow` dimming, sparse x-axis ticks for 50-turn conversations.
- `ConversationCurve.test.tsx`: `T1..Tn` bars, 「压缩」 label on `compactionDrop` bars only, click bar fires `onSelectTurn`, `truncatedTurns` displays 1000-turn notice.
- `ConversationList.test.tsx`: renders `title` as primary heading with truncated hash ID badge, falls back to truncated hash ID when `title` is empty, renders `ungroupedCount` banner, multi-node tag, and click fires `onSelectConversation(id)`.

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd web && npx vitest run src/charts/conversationCurve.test.ts src/components/ConversationCurve.test.tsx src/components/ConversationList.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement API client, `conversationCurve.ts`, `ConversationCurve.tsx`, and `ConversationList.tsx`**

- Pure inline SVG (`96px` height) with HTML hover tooltip in `ConversationCurve.tsx`.
- Title-first card layout in `ConversationList.tsx` with `id.slice(0, 6) + '…' + id.slice(-4)` fallback.

- [ ] **Step 4: Run Vitest & TypeScript check**

Run: `cd web && npx vitest run src/charts/conversationCurve.test.ts src/components/ConversationCurve.test.tsx src/components/ConversationList.test.tsx src/api/client.test.ts && npx tsc --noEmit`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/api/types.ts web/src/api/client.ts web/src/charts/conversationCurve.ts web/src/charts/conversationCurve.test.ts web/src/components/ConversationCurve.tsx web/src/components/ConversationCurve.test.tsx web/src/components/ConversationList.tsx web/src/components/ConversationList.test.tsx
git commit -m "feat(web): add ConversationList and per-turn ConversationCurve components"
```

---

### Task 6: `Requests.tsx` dual-view integration, single-conversation focus & `RequestDetailDrawer` link

**Files:**
- Modify: `web/src/pages/Requests.tsx` (`请求` / `对话` view switch, single-conversation focus mode, `conversation` Active Chip showing title/short ID, URL sync)
- Modify: `web/src/components/RequestDetail.tsx` (display `conversationTitle` + truncated `conversationId` + 「查看整段对话」 button when present)
- Modify: `web/src/locales/en-US.ts` (translations for all new Phase 2 strings)
- Test: `web/src/pages/Requests.dom.test.tsx`, `web/src/components/RequestDetail.dom.test.tsx`, `web/src/i18n.test.ts`

**Interfaces:**
- Consumes: Task 5 components & client methods.
- Produces: Complete Phase 2 UX — dual Requests/Conversations view, full-retention single-conversation focus with title & context growth curve, and click-through to `RequestDetailDrawer`.

- [ ] **Step 1: Write the failing integration tests**

- In `web/src/pages/Requests.dom.test.tsx` (ensuring `beforeEach` resets `window.history.replaceState(null, '', '/')`):
  - Switch L4 `Segmented` from `请求` to `对话` → calls `getConversations` and renders `ConversationList` with titles.
  - Click a conversation card → sets `?conversation=<id>`, fetches `getConversationDetail`, renders `ConversationCurve`, shows Active Chip with title (or truncated ID), and clicking a turn bar opens `RequestDetailDrawer`.
  - Close Active Chip → exits focus mode cleanly.
- In `web/src/components/RequestDetail.dom.test.tsx`:
  - Render a request with `conversationId` + `conversationTitle` and assert 「查看整段对话」 calls `onFocusConversation(id)`; omit when `conversationId` is empty.

- [ ] **Step 2: Run Vitest to verify they fail**

Run: `cd web && npx vitest run src/pages/Requests.dom.test.tsx src/components/RequestDetail.dom.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Wire `Requests.tsx`, `RequestDetail.tsx`, and `en-US.ts`**

- Add `view: 'requests' | 'conversations'` and `conversationId: string` synced with whitelisted URL query params.
- In single-conversation focus mode: render 4 single-conversation KPI cards, swap trend area to `ConversationCurve`, and show ordered `T1..Tn` turn rows.
- Wire `onFocusConversation` from `RequestDetailDrawer` and add all new Chinese strings + English translations in `web/src/locales/en-US.ts`.

- [ ] **Step 4: Run full Web & Go gates**

Run:
```bash
cd web && npm test && npx tsc --noEmit && npm run build
cd .. && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1
```
Expected: ALL PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/Requests.tsx web/src/pages/Requests.dom.test.tsx web/src/components/RequestDetail.tsx web/src/components/RequestDetail.dom.test.tsx web/src/locales/en-US.ts
git commit -m "feat(web): integrate Conversations view, first-turn titles and focus mode"
```
