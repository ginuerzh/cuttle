# Tool Audit Views Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship phase 2 of the tool-audit surface: per-request audit state and tool-call source provenance, a read-time conversation completeness verdict + capture evidence summary on the tool-calls API, and a conversation-window `对话 | 工具链` terminal-style view with a completeness banner.

**Architecture:** Additive columns `requests.tool_audit_state` and `request_tool_calls.source` are written on the existing rewriter → `stats.Facts` → `Recorder` path; the conversation read model in `internal/stats/audit.go` computes origin attribution, Gemini heuristic dedup, gaps/caveats/verdict, and evidence at read time; `internal/admin` extends `GET /api/stats/tool-calls?conversation=`; the web console adds a `Segmented` mode in the existing conversation focus view and a `ToolChain` component.

**Tech Stack:** Go (stdlib + modernc sqlite), React + antd + TypeScript, vitest.

**Spec:** `docs/superpowers/specs/2026-12-18-tool-audit-views-design.md`

## Global Constraints

- Never modify `../core`, `../x`, or `../llm-api-converter`.
- Every Go command runs with `GOWORK=off`.
- Only additive schema changes (`ensureColumns` / `CREATE TABLE IF NOT EXISTS`); old rows read `""` and are treated as legacy/unknown, never complete.
- Do not backfill historical rows; do not add full SSE retention or new capture modes.
- `?request=` response shape stays `{calls, truncatedCalls}`; `?conversation=` adds `completeness`/`evidence`; `calls` and `gaps` are always arrays (never `null`).
- Turn numbers match `ConversationDetail` numbering (1-based over all request rows, `skipped` consumes a number but is excluded from audit threads/evidence/verdict).
- Verdict precedence: `unknown` (no auditable turns / all legacy / no `ok` with legacy) > `gapped` (any gap, or no `ok` and all `off`/`unavailable`) > `complete`; caveats never downgrade.
- All new UI copy uses `t('中文源键')` and adds an `en-US` translation.
- Extraction/write failures never fail forwarding; tool row write failures never roll back the request row.
- Each task ends with its package tests and a commit; fill in that task's Implementation record in this plan in the same commit.

## Review Focus

- **Legacy/old rows**: pre-phase-2 rows have `tool_audit_state=""` and `source=""`; verdict must be `unknown` or `gapped`, never `complete`, and Gemini dedup must still work on `source=""` via call-id prefixes.
- **Requests that never reached a rewriter** (zero-node draft entrypoint / pre-node failure): recorder stamps `unavailable`, not `""`, so they don't masquerade as legacy; verdict gets `audit_unavailable`, and `tail_call_missing` does not fire for them.
- **Skipped turns** (count_tokens): excluded from threads/evidence/verdict but keep their `ConversationDetail` turn number so `T<n>` matches across views.
- **Turn numbering / boundary**: a request-source call recovered in the next request attributes to the previous non-skipped turn in the same agent thread; no previous turn ⇒ `originUnknown` caveat, not a wrong turn.
- **Gemini duplicate reconciliation**: response-side `gemini:resp:` + immediately next request-side `gemini:` with identical name+args collapse once; unrelated later identical calls are not merged; orphans stay orphan with `orphan_result`.
- **Truncation and limits**: >1000 turns ⇒ `truncated_turns`; query limit hit ⇒ `truncated_calls`; argument/result truncation flags and `orphan_result` all appear as gaps without panicking on empty calls/turns.
- **Tail calls**: thread-last `finish_reason=tool_calls` with `audit_state=ok` and no call row first seen on that turn ⇒ `tail_call_missing`; missing result on a non-last turn ⇒ `missing_result`, on the last turn is pending (no gap but UI shows "未记录结果").

## File Structure

- Go: `internal/toolaudit/states.go` (new constants), `internal/rewriter/rewriter.go`, `internal/stats/{facts,store,conversations,recorder,recorder_toolaudit,toolcalls,audit}.go`, `internal/admin/{handlers_toolcalls,labels}.go`, `docs/reference.md`.
- Web: `web/src/api/{types,client}.ts`, `web/src/components/{ToolChain,RequestDetail}.tsx`, `web/src/pages/Requests.tsx`, `web/src/locales/en-US.ts`.
- Tests: per-package `*_test.go` / `*.test.ts(x)` as listed below.

---

### Task 1: `requests.tool_audit_state` (rewriter → facts → recorder → store → admin detail)

**Files:**
- Create: `internal/toolaudit/states.go`
- Modify: `internal/rewriter/rewriter.go` (Sink interface + request-direction state reporting)
- Modify: `internal/stats/facts.go` (`Fact.ToolAuditState`, `AddToolAuditState`)
- Modify: `internal/stats/store.go` (`Request.ToolAuditState`, migration, INSERT/SELECT/scan)
- Modify: `internal/stats/conversations.go` (`ConversationTurn.AuditState`, detail SELECT/scan)
- Modify: `internal/stats/recorder.go` (write state, `unavailable` fallback)
- Modify: `internal/admin/labels.go` (`requestView.AuditState` via `withAudit`)
- Tests: `internal/rewriter/toolaudit_test.go`, `internal/stats/facts_test.go`, `internal/stats/recorder_audit_test.go`, `internal/stats/toolcalls_test.go` (round-trip/migration), `internal/admin/toolcalls_test.go`

**Interfaces:**
- Produces: `toolaudit.AuditState{Unknown,OK,Off,Skipped,Unavailable}` string constants (`""`, `"ok"`, `"off"`, `"skipped"`, `"unavailable"`); `rewriter.Sink.AddToolAuditState(sid, state string)`; `stats.Facts.AddToolAuditState(sid, state string)`; `stats.Request.ToolAuditState string`; `stats.ConversationTurn.AuditState string` (`json:"auditState,omitempty"`); admin detail JSON `auditState`.

- [ ] **Step 1: Write failing tests**
  - `rewriter/toolaudit_test.go`: extend `sinkStub` with `auditStates []string` + `AddToolAuditState`; new `TestRewriteToolAuditState`: request `/v1/messages` with `ToolAudit:true` → `["ok"]`; `ToolAudit:false` → `["off"]`; request `/v1/messages/count_tokens?beta=true` with `ToolAudit:true` → `["skipped"]`; response direction → no state.
  - `stats/facts_test.go`: `TestAddToolAuditStatePrecedence` — `off` then `ok` → `ok`; `ok` then `off` → `ok`; `ok` then `skipped` → `ok`; empty ignored.
  - `stats/recorder_audit_test.go`: `TestRecorderWritesToolAuditState` — `facts.AddToolAuditState(sid,"ok")` → row `ToolAuditState=="ok"`; `facts.AddToolAuditState(sid,"off")` → `"off"`; no facts/empty state → `"unavailable"`.
  - `stats/toolcalls_test.go`: `TestRequestToolAuditStateRoundTrip` — Insert with `ToolAuditState:"ok"`, `Get` and `Query` return it, JSON does not contain `toolAuditState`; `TestOldDBToolAuditStateDefaultEmpty` — open an old schema DB without the column, read row gets `""` and column exists.
  - `admin/toolcalls_test.go`: extend `TestRequestDetailAuditFields` to assert detail `auditState`, list row omits it.

- [ ] **Step 2: Run tests to verify failure** — `GOWORK=off go test ./internal/rewriter ./internal/stats ./internal/admin -run 'ToolAuditState|TestRewriteToolAuditState|TestRequestDetailAuditFields' -count=1` → FAIL (undefined fields/methods).

- [ ] **Step 3: Implement**
  - `internal/toolaudit/states.go`: 5 string constants as above.
  - `rewriter.go`: add `AddToolAuditState(sid, state string)` to `Sink`; in request direction when `r.opts.Sink != nil` call it with `skipped` if `isCountTokensURI(meta.URI)`, else `ok` if `r.opts.ToolAudit`, else `off` (independent of extraction).
  - `facts.go`: add `ToolAuditState string` to `Fact`; `AddToolAuditState` keeps the higher rank `ok(3) > skipped(2) > off(1) > unavailable(0)`, ignores empty; sets `Updated`.
  - `store.go`: add `ToolAuditState string json:"-"` to `Request`; add `"tool_audit_state": "TEXT NOT NULL DEFAULT ''"` to `ensureColumns("requests",...)`; add column/value to `Insert` (update `?` count), `Query`/`Get` SELECT and `scanRequests`.
  - `conversations.go`: add `AuditState string json:"auditState,omitempty"` to `ConversationTurn`; select/scan `audit_state` in `ConversationDetail`.
  - `recorder.go`: in the fact block set `req.ToolAuditState = fact.ToolAuditState`; after the fact block, if `req.ToolAuditState == ""` set `toolaudit.AuditStateUnavailable`.
  - `admin/labels.go`: add `AuditState string json:"auditState,omitempty"` to `requestView`; `withAudit()` sets it from `v.Request.ToolAuditState`.

- [ ] **Step 4: Run tests** — `GOWORK=off go test ./internal/rewriter ./internal/stats ./internal/admin -count=1` and `GOWORK=off go build ./...` → PASS.

- [ ] **Step 5: Commit** `feat(stats): record per-request tool audit state`; fill Implementation record below.

**Implementation record — Task 1**
- Date/status: 2026-12-18, done.
- Repo + commit: cuttle `1c73996e` (`feat(stats): record per-request tool audit state`).
- Files changed: `internal/toolaudit/states.go` (new `AuditState*` constants), `internal/rewriter/rewriter.go` (`Sink.AddToolAuditState` + request-direction state reporting), `internal/stats/facts.go` (`Fact.ToolAuditState`, `AddToolAuditState` precedence ok>skipped>off>unavailable), `internal/stats/store.go` (`Request.ToolAuditState json:"-"`, `tool_audit_state` ensureColumns migration, INSERT/Query/Get/scan), `internal/stats/conversations.go` (`ConversationTurn.AuditState`, detail SELECT/scan), `internal/stats/recorder.go` (fact state write, `unavailable` fallback), `internal/admin/labels.go` (`requestView.AuditState` via `withAudit`); tests in `internal/rewriter/{rewriter,toolaudit}_test.go`, `internal/stats/{facts,recorder_audit,toolcalls}_test.go`, `internal/admin/toolcalls_test.go`.
- Tests/commands + results: RED `GOWORK=off go test ./internal/rewriter ./internal/stats ./internal/admin -run 'ToolAuditState|TestRewriteToolAuditState|TestRequestDetailAuditFields' -count=1` failed to build (undefined `toolaudit.AuditState*`, unknown field `Request.ToolAuditState`). GREEN same command: ok (rewriter/stats/admin). Full package run `GOWORK=off go test ./internal/rewriter ./internal/stats ./internal/admin -count=1`: all ok. `GOWORK=off go build ./...`: ok.
- Review findings/fixes: none yet (review is dispatched separately). Self-review: `withAudit()` is called only from `handleRequest` (detail), so list payloads omit `auditState`; recorder fallback is set before `Insert` and never fails the write.
- Deferred/limitations: phase 2 only consumes the column (`ConversationTurn.AuditState`, admin detail `auditState`); `source` provenance, completeness verdict and web views are Tasks 2–7. Pre-upgrade rows read `""` (legacy/unknown), not backfilled, per plan.

---

### Task 2: `request_tool_calls.source` (call provenance)

**Files:**
- Modify: `internal/stats/store.go` (`ensureColumns("request_tool_calls", ...)` + CREATE TABLE column)
- Modify: `internal/stats/toolcalls.go` (`ToolCall.Source`, INSERT + upsert preserve)
- Modify: `internal/stats/recorder_toolaudit.go` (set `Source` from `FromResponse`; result-only rows `request`)
- Tests: `internal/stats/toolcalls_test.go`, `internal/stats/recorder_audit_test.go`

**Interfaces:**
- Consumes: Task 1 constants/types not required; `toolaudit.Call.FromResponse` from phase 1.
- Produces: `stats.ToolCall.Source string` (`json:"source,omitempty"`, values `""`/`"response"`/`"request"`).

- [ ] **Step 1: Write failing tests**
  - `toolcalls_test.go`: `TestToolCallsSourcePreserved` — Put c1 with `Source:"response"`, then Put same key with `Source:"request"` and result → stored `Source=="response"`; Put c2 with `Source:"request"` → `"request"`; row JSON includes `"source":"request"`.
  - `recorder_audit_test.go`: extend `TestRecorderWritesToolCallsAndAuditColumns` or new `TestRecorderToolCallSources` — response-side `toolaudit.Call{..., FromResponse:true}` yields `Source=="response"`; request-side call yields `Source=="request"`; result-only row yields `Source=="request"`.

- [ ] **Step 2: Run tests to verify failure** — `GOWORK=off go test ./internal/stats -run 'ToolCallsSource|ToolCallSources' -count=1` → FAIL.

- [ ] **Step 3: Implement**
  - `store.go`: add `source TEXT NOT NULL DEFAULT ''` to `request_tool_calls` CREATE TABLE and `ensureColumns("request_tool_calls", {"source":"TEXT NOT NULL DEFAULT ''"})`.
  - `toolcalls.go`: add field; add `source` to INSERT columns/values (not to ON CONFLICT update so first-seen wins); add to SELECT/scan of `toolCallsQuery`.
  - `recorder_toolaudit.go`: in call loop set `Source: "response"` when `c.FromResponse`, else `"request"`; result-only row `Source: "request"`.

- [ ] **Step 4: Run tests** — `GOWORK=off go test ./internal/stats -count=1` → PASS.

- [ ] **Step 5: Commit** `feat(stats): record tool-call source provenance`.

**Implementation record — Task 2**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) bb80a150 `feat(stats): record tool-call source provenance`
- Files changed: internal/stats/store.go (source column in request_tool_calls CREATE TABLE + ensureColumns for existing DBs), internal/stats/toolcalls.go (ToolCall.Source json `source,omitempty`; INSERT includes source but ON CONFLICT update excludes it so first-seen wins; toolCallsQuery selects/scans source), internal/stats/recorder_toolaudit.go (Source "response" when c.FromResponse else "request"; result-only rows "request"), internal/stats/toolcalls_test.go (TestToolCallsSourcePreserved, TestOldDBToolCallSourceDefaultEmpty), internal/stats/recorder_audit_test.go (TestRecorderToolCallSources)
- Tests/commands + results: RED: `GOWORK=off go test ./internal/stats -run 'ToolCallsSource|ToolCallSources' -count=1` → build FAIL (ToolCall has no field Source). GREEN focused: `GOWORK=off go test ./internal/stats -run 'ToolCallsSource|ToolCallSources|OldDBToolCallSource' -count=1 -v` → PASS (3 tests). Package: `GOWORK=off go test ./internal/stats -count=1` → ok (50.5s); `GOWORK=off go vet ./internal/stats` → clean.
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: pre-upgrade rows keep Source "" (legacy); no backfill. Consumers (Task 3+) read Source via ToolCallsByConversation/ToolCallsByRequest.

---

### Task 3: Conversation audit read model (attribution, Gemini dedup, verdict, evidence)

**Files:**
- Create: `internal/stats/audit.go`
- Create: `internal/stats/audit_test.go`
- Modify: `internal/stats/store.go` only if helper needed (no schema change)

**Interfaces:**
- Consumes: `ToolCall.Source`, `ConversationTurn.AuditState`, `toolaudit.AuditState*`.
- Produces:
  - `type ToolChainCall struct { ToolCall; OriginTurn int json:"originTurn,omitempty"; OriginRequestID string json:"originRequestId,omitempty"; OriginAgentID string json:"originAgentId,omitempty"; OriginSubagent bool json:"originSubagent,omitempty"; OriginUnknown bool json:"originUnknown,omitempty"; Orphan bool json:"orphan,omitempty" }`
  - `type ToolAuditGap struct { Kind string json:"kind"; Turn int json:"turn,omitempty"; RequestID string json:"requestId,omitempty"; CallID string json:"callId,omitempty" }`
  - `type ToolAuditCompleteness struct { Verdict string json:"verdict"; Gaps []ToolAuditGap json:"gaps"; Caveats []string json:"caveats,omitempty" }`
  - `type ToolAuditEvidence struct { Turns, Captured, BodyCaptured, HeaderOnly, Missing, Legacy, SSEFirstLast, Truncated int }` with camelCase JSON tags (`sseFirstLast`)
  - `type ConversationToolAudit struct { Calls []ToolChainCall json:"calls"; TruncatedCalls bool json:"truncatedCalls"; Completeness ToolAuditCompleteness json:"completeness"; Evidence ToolAuditEvidence json:"evidence" }`
  - Gap kinds: `truncated_turns`, `truncated_calls`, `legacy`, `audit_off`, `audit_unavailable`, `arguments_truncated`, `result_truncated`, `orphan_result`, `missing_result`, `tail_call_missing`; caveats `heuristic_pairing`, `unknown_origin`; verdicts `complete`, `gapped`, `unknown`.
  - `func (s *Store) ToolAuditConversation(ctx context.Context, conversationID string, limit int) (*ConversationToolAudit, error)`.

**Algorithm (per spec §2/§3, builder resolutions):**
- Load turns with capture metadata (`LEFT JOIN request_captures`, select `has_body`, `capture_origin`, `sse_retention`, `truncated_fields`) ordered by `ts ASC, seq ASC LIMIT 1001`; keep first 1000 and set `truncatedTurns` when 1001 rows; assign `Turn = i+1` over all rows (including skipped). Load calls with `ToolCallsByConversation(ctx, conversationID, limit)`.
- Pure builder `buildConversationToolAudit(turns []auditTurn, calls []ToolCall, truncatedTurns, truncatedCalls bool) ConversationToolAudit` for unit tests.
- Thread key: `agent:<agentId>` if `agentId != ""`, else `subagent` if `subagent`, else `main`. Skipped turns excluded from threads/evidence, retain numbering.
- Gemini dedup before attribution: match a response-side heuristic row (`source=="response"` OR (`source==""` && callID prefix `gemini:resp:`)) with the earliest unused request-side heuristic candidate (`source=="request"` or `""`; callID not `gemini:resp:`/`gemini:orphan:`) with identical `ToolName` and `Arguments` whose first-seen turn is the immediately next non-skipped turn in the same agent thread; copy result fields into the response row and drop the candidate. Unmatched rows stay.
- Attribution: response-source origin = turn(requestId); request/empty-source origin = nearest preceding non-skipped turn in same thread (empty originUnknown if none); source-empty uses same rule; requestId not in fetched turns → originUnknown, originTurn 0, thread fallback `agent:<call.AgentID>` or `unknown`. Orphan = empty `ToolName` (result-only row), included in calls, excluded from missing/tail/dedup, gap `orphan_result`.
- Gaps/caveats/verdict/evidence exactly as spec (see Review Focus; `tail_call_missing` only for thread-last `auditState=="ok"` + `finishReason=="tool_calls"` + no non-empty-ToolName call with `RequestID==turn.requestId`).
- Unknown conversation / zero turns → `Calls: []`, `Completeness{Verdict:"unknown", Gaps: []}`, zero evidence.

- [ ] **Step 1: Write failing tests** in `internal/stats/audit_test.go`:
  - `TestBuildConversationAuditComplete` (all `ok`, paired calls/results, no gaps; caveats absent).
  - `TestBuildConversationAuditGaps` table covering each gap kind: legacy, audit_off, audit_unavailable, truncated_turns, truncated_calls, arguments_truncated, result_truncated, orphan_result, missing_result (mid-thread), tail_call_missing (ok thread-last `tool_calls`, no call on that turn).
  - `TestBuildConversationAuditVerdictRules`: all legacy → unknown; legacy+ok → gapped; all off → gapped; skipped-only → unknown; complete+heuristic caveat stays complete; response call satisfies tail check; `off`/legacy tail turn does not fire `tail_call_missing`.
  - `TestBuildConversationAuditAttribution`: response-source origin = same turn; request-source origin = previous turn in same thread (skipping skipped turn); no previous → originUnknown caveat; requestId not in turns → originUnknown + unknown group; subagent/agentId thread keys.
  - `TestBuildConversationAuditMissingResultPendingVsGap`: call origin at thread-last with no result → no gap; origin earlier → `missing_result`.
  - `TestBuildConversationAuditGeminiDedup`: response `gemini:resp:Bash:1` + immediate next request `gemini:<hash>:1` same name+args merges (result moved, one row remains, heuristic caveat); legacy `source=""` pair also merges by prefix; non-adjacent/args-mismatch not merged; duplicate name+args FIFO; orphan `gemini:orphan:x` not merged.
  - `TestBuildConversationAuditEvidence`: capture counts (captured/bodyCaptured/headerOnly/missing/legacy/sseFirstLast/truncated) exclude skipped turns.
  - `TestToolAuditConversationStore`: seed requests + captures + tool calls; verifies DB query, turns>1000 `truncated_turns`, limit truncation `truncated_calls`, unknown conversation result, capture join counts.
  - `TestToolAuditConversationJSONShape`: `gaps`/`calls` marshal as `[]` not `null`; optional fields omitempty.

- [ ] **Step 2: Run tests to verify failure** — `GOWORK=off go test ./internal/stats -run 'ConversationAudit|ToolAuditConversation' -count=1` → FAIL.

- [ ] **Step 3: Implement** `audit.go` (types, `ToolAuditConversation`, pure builder/helpers) per algorithm.

- [ ] **Step 4: Run tests** — `GOWORK=off go test ./internal/stats -count=1` → PASS.

- [ ] **Step 5: Commit** `feat(stats): compute conversation tool-chain completeness`.

**Implementation record — Task 3**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) 839f00bb `feat(stats): compute conversation tool-chain completeness`
- Files changed: internal/stats/audit.go (new: ToolChainCall/ToolAuditGap/ToolAuditCompleteness/ToolAuditEvidence/ConversationToolAudit types, Store.ToolAuditConversation with one LEFT JOIN request_captures turns query LIMIT 1001 + ToolCallsByConversation, pure buildConversationToolAudit + auditTurn, thread key agent:<id>/subagent/main, Gemini heuristic dedup before attribution, origin attribution, gaps/caveats/verdict/evidence, skipped turns keep numbering but are excluded), internal/stats/audit_test.go (new: complete, gap-kind table, verdict rules, attribution, missing-result pending vs gap, Gemini dedup incl. legacy prefix/FIFO/orphan, evidence, store, JSON shape)
- Tests/commands + results: RED `GOWORK=off go test ./internal/stats -run 'ConversationAudit|ToolAuditConversation' -count=1` → build FAIL (undefined ConversationToolAudit/ToolChainCall/auditTurn et al.). GREEN focused: same command with `-v` → PASS (all 9 tests incl. subtests). Package: `GOWORK=off go vet ./internal/stats` clean; `GOWORK=off go test ./internal/stats -count=1` → ok (53.2s).
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: read model only; admin wiring (Task 4) and web views (Tasks 5–7) still to come. No schema change; pre-upgrade rows read auditState "" (legacy) / source "" (legacy Gemini prefix dedup still applies), never judged complete.

---

### Task 4: Extend `GET /api/stats/tool-calls` with completeness/evidence

**Files:**
- Modify: `internal/admin/handlers_toolcalls.go`
- Tests: `internal/admin/toolcalls_test.go`

**Interfaces:**
- Consumes: `stats.ToolAuditConversation`, `stats.ToolChainCall`, `stats.ToolAuditCompleteness`, `stats.ToolAuditEvidence`.
- Produces: conversation response `{calls: []ToolChainCall, truncatedCalls, completeness, evidence}`; request response `{calls: []ToolChainCall, truncatedCalls}` (no completeness/evidence keys).

- [ ] **Step 1: Write failing tests** in `toolcalls_test.go`:
  - Conversation query returns `completeness.verdict`, `evidence`, and calls with `source`/`originTurn`; seed requests with `ToolAuditState:"ok"` + tool calls to produce `complete`.
  - `?request=` response does NOT contain `"completeness"` or `"evidence"`.
  - Unknown conversation returns 200 with `completeness.verdict=="unknown"`, `calls==[]`, `gaps==[]`.
  - Existing tests (401/400/503/limit clamp/limit 2/request=r2) still pass with `[]stats.ToolCall` decode.

- [ ] **Step 2: Run tests to verify failure** — `GOWORK=off go test ./internal/admin -run TestToolCalls -count=1` → FAIL.

- [ ] **Step 3: Implement**
  - `toolCallsResponse` fields: `Calls []stats.ToolChainCall`, `TruncatedCalls bool`, `Completeness *stats.ToolAuditCompleteness json:"completeness,omitempty"`, `Evidence *stats.ToolAuditEvidence json:"evidence,omitempty"`.
  - Conversation branch calls `s.stats.ToolAuditConversation(r.Context(), convID, limit)` and sets all fields; ensure nil slices become empty.
  - Request branch calls `ToolCallsByRequest`, wraps each `ToolCall` as `stats.ToolChainCall{ToolCall: c}`, leaves completeness/evidence nil.

- [ ] **Step 4: Run tests** — `GOWORK=off go test ./internal/admin -count=1` → PASS.

- [ ] **Step 5: Commit** `feat(admin): expose conversation tool-chain completeness`.

**Implementation record — Task 4**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) 4b19da58847597cf24661fd534d7c3882fdb9be2 `feat(admin): expose conversation tool-chain completeness`
- Files changed: internal/admin/handlers_toolcalls.go (toolCallsResponse Calls []stats.ToolChainCall plus Completeness/Evidence pointers with omitempty; conversation branch via Store.ToolAuditConversation setting calls/truncatedCalls/completeness/evidence with nil calls/gaps normalized to []; request branch wraps ToolCallsByRequest rows as ToolChainCall leaving completeness/evidence nil so keys are absent; 401/400/503/limit-clamp handling unchanged), internal/admin/toolcalls_test.go (unknown-conversation completeness/evidence/array assertions, request-omission assertion, new TestToolCallsConversationCompleteness seeding ToolAuditState "ok" requests + response-source tool call for verdict complete with source/originTurn/evidence and flat []stats.ToolCall decode compat)
- Tests/commands + results: RED `GOWORK=off go test ./internal/admin -run TestToolCalls -count=1` → FAIL (unknown completeness missing, conversation completeness missing). GREEN focused `GOWORK=off go test ./internal/admin -run TestToolCalls -count=1 -v` → PASS (TestToolCallsEndpoint, TestToolCallsConversationCompleteness); `GOWORK=off go vet ./internal/admin` clean; `GOWORK=off go test ./internal/admin -count=1` → ok (22.0s).
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: admin JSON wiring only; web types/client/views are Tasks 5–7. Defensive nil-audit branch yields unknown verdict + zero evidence + empty arrays (Store.ToolAuditConversation currently never returns nil audit with nil error).

---

### Task 5: Web API types, client `getToolCalls`, and RequestDetail capture markers

**Files:**
- Modify: `web/src/api/types.ts`
- Modify: `web/src/api/client.ts`
- Modify: `web/src/components/RequestDetail.tsx`
- Tests: `web/src/api/client.test.ts` (or new test in existing pattern), `web/src/components/RequestDetail.test.tsx`

**Interfaces:**
- Produces: TS types `ToolCall`, `ToolAuditGap`, `ToolAuditCompleteness`, `ToolAuditEvidence`, `ToolCallsResponse`; `ConversationTurn.auditState?: string`; `RequestCapture.captureOrigin?: string` / `sseRetention?: string`; `getToolCalls(conversationId: string, limit?: number): Promise<ToolCallsResponse>`.

- [ ] **Step 1: Write failing tests**
  - `client.test.ts`: `getToolCalls("conv 1", 1000)` calls `GET /api/stats/tool-calls?conversation=conv+1&limit=1000` (URL-encoded) and normalizes missing `calls` to `[]` / `truncatedCalls` false.
  - `RequestDetail.test.tsx`: capture with `captureOrigin:"rule"`, `sseRetention:"first_last"` renders both values; absent markers don't render the labels.

- [ ] **Step 2: Run tests to verify failure** — `cd web && npx vitest run src/api/client.test.ts src/components/RequestDetail.test.tsx` → FAIL.

- [ ] **Step 3: Implement**
  - `types.ts`: add types mirroring Go JSON exactly; fields per spec §4 including `source`, `originTurn`, `originRequestId`, `originAgentId`, `originSubagent`, `originUnknown`, `orphan`; `ConversationTurn.auditState`; `RequestCapture` markers.
  - `client.ts`: `getToolCalls` builds `URLSearchParams` with `conversation`, optional `limit`; returns `{calls: res?.calls ?? [], truncatedCalls: res?.truncatedCalls ?? false, completeness: res?.completeness, evidence: res?.evidence}`.
  - `RequestDetail.tsx`: in the capture `Descriptions`, render `捕获来源`/`SSE 留存` items only when the marker is non-empty (show raw enum in code style).

- [ ] **Step 4: Run tests** — `cd web && npx vitest run src/api/client.test.ts src/components/RequestDetail.test.tsx` → PASS.

- [ ] **Step 5: Commit** `feat(web): add tool-call API types and capture markers`.

**Implementation record — Task 5**
- Date/status: 2026-12-18 / done
- Repo + commit: cuttle `a6a3f42d` (feat(web): add tool-call API types and capture markers)
- Files changed: `web/src/api/types.ts`, `web/src/api/client.ts`, `web/src/api/client.test.ts`, `web/src/components/RequestDetail.tsx`, `web/src/components/RequestDetail.test.tsx`, `web/src/locales/en-US.ts`
- Tests/commands + results: TDD RED first — `cd web && npx vitest run src/api/client.test.ts src/components/RequestDetail.test.tsx` failed 3 new tests (`getToolCalls is not a function`, capture markers missing); after implementation the same command passed (2 files, 59 tests). `cd web && npx tsc --noEmit` passed (exit 0). Full web/Go gates deferred to Task 8 per brief.
- Review findings/fixes: none yet (review is dispatched separately).
- Deferred/limitations: `ToolChain` rendering (Task 6) and conversation-focus wiring (Task 7) are not in this task; only the API types, `getToolCalls`, and capture markers landed. Types mirror the Go JSON from Tasks 2–4 exactly, including `source`, origin fields, `orphan`, `ConversationTurn.auditState`, and `RequestCapture.captureOrigin`/`sseRetention`.

---

### Task 6: `ToolChain` component (completeness banner + terminal-style grouped calls)

**Files:**
- Create: `web/src/components/ToolChain.tsx`
- Create: `web/src/components/ToolChain.test.tsx`
- Modify: `web/src/locales/en-US.ts`

**Interfaces:**
- Consumes: `ToolCallsResponse`, `ConversationTurn`, `t`.
- Produces: `export function ToolChain({ data, turns, loading, failed, onRetry, onOpenRequest }: { data: ToolCallsResponse | null; turns: ConversationTurn[]; loading?: boolean; failed?: boolean; onRetry?: () => void; onOpenRequest?: (requestId: string) => void })`; exported pure helpers `groupToolCalls(calls, turns)` and `gapLabel(gap, call)` for tests.

**Behaviour:**
- Banner (`Alert`): `complete` success (`工具链完整`), `gapped` warning (`工具链不完整`), `unknown` info/default (`完整性未知`); lists `data.completeness.gaps` via `gapLabel` (clickable button when `requestId` present and `onOpenRequest` provided; lookup call by `callId` for tool name/turn); caveat lines `Gemini 配对为启发式（{count} 条）` / `{count} 条调用无法归属到前一轮`; evidence small text `原始捕获：正文 {bodyCaptured} / 仅头部 {headerOnly} / 缺失 {missing} / 旧行 {legacy} / 仅首尾 SSE {sseFirstLast} / 截断 {truncated}（共 {turns} 轮）`.
- Gap labels (Chinese source keys): `legacy`→`第 T{turn} 轮：旧数据（审计状态未知）`; `audit_off`→`第 T{turn} 轮：审计已关闭`; `audit_unavailable`→`第 T{turn} 轮：请求未经过审计通道`; `truncated_turns`→`会话超过 1000 轮，仅分析前 1000 轮`; `truncated_calls`→`工具调用列表被截断`; `arguments_truncated`→`第 T{turn} 轮：参数被截断`; `result_truncated`→`第 T{turn} 轮：结果被截断`; `orphan_result`→`孤立结果（无对应调用）`; `missing_result`→`第 T{turn} 轮 {toolName}：未记录结果`; `tail_call_missing`→`第 T{turn} 轮：末轮工具调用未组装` (turn/tool fallback when missing).
- Groups: `groupToolCalls` groups by `originAgentId` (`agent:<id>` label `子代理 {short8}`), else `originSubagent` (`subagent`, label `子代理`), else `originTurn > 0` (`main`, label `主对话`), else `unknown` (`来源未知`); order main first, then subagent groups by earliest effective turn/time, then unknown; within group sort by effective turn (`originTurn || turnOf(requestId) || max`) then `ts`.
- Each call block: monospace `$ {toolName}` (orphan: `未知工具调用`), turn badge `T{effectiveTurn}` when known, `→ T{resultTurn}` when result request maps to a different turn, tags `错误` (red, `isError`), `参数截断`, `结果截断`, `启发式配对` (`pairing==="heuristic"`), `孤立结果` (orphan), `来源未知` (`originUnknown`), placeholder `未记录结果` when `resultRequestId` empty; args/result raw `<pre>` blocks with wrap, collapsible via button when >6 lines or >400 chars (default collapsed), short values shown directly; truncated fields show `已截断（上限 8 KiB）`; clicking turn/request id calls `onOpenRequest(requestId)` when known.
- States: `loading` → `加载中…`; `failed` → error text + `重试` button calling `onRetry`; empty → `暂无工具调用记录`; `truncatedCalls` → footer `工具调用超过上限，仅显示前 {calls.length} 条`.
- Add every new Chinese key to `en-US.ts` (e.g., `工具链`: `Tool chain`, `完整性未知`: `Completeness unknown`, `工具链完整`: `Tool chain complete`, `工具链不完整`: `Tool chain incomplete`, `未记录结果`: `No result recorded`, `启发式配对`: `Heuristic pairing`, `原始捕获`: `Raw capture`, etc.).

- [ ] **Step 1: Write failing tests** `ToolChain.test.tsx` (use `renderToStaticMarkup` for SSR like `RequestDetail.test.tsx` plus direct helper tests):
  - complete banner with caveat still shows `工具链完整` and heuristic line; gapped banner shows each gap label and evidence line; unknown banner shows `完整性未知`; oracle of gapLabel for all kinds.
  - grouping: main/subagent(agentId)/subagent(unknown id)/unknown groups, ordering, turn attribution, effective turn sorting; orphan rendering (`未知工具调用`, result only); missing result placeholder; error/truncated/heuristic/origin-unknown tags; long arg collapses to toggle button, short arg visible; truncatedCalls footer; empty/loading/failed states; en-US spot checks via `translateFor`.

- [ ] **Step 2: Run tests to verify failure** — `cd web && npx vitest run src/components/ToolChain.test.tsx` → FAIL.

- [ ] **Step 3: Implement** `ToolChain.tsx` and add translations.

- [ ] **Step 4: Run tests** — `cd web && npx vitest run src/components/ToolChain.test.tsx` → PASS; `cd web && npm run build` → no TS errors.

- [ ] **Step 5: Commit** `feat(web): add tool-chain view with completeness banner`.

**Implementation record — Task 6**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) 9284f24d `feat(web): add tool-chain view with completeness banner`
- Files changed: web/src/components/ToolChain.tsx (new: `ToolChain` with completeness Alert banner — verdict title, clickable gap labels via `onOpenRequest`, heuristic/unknown-origin caveat lines, evidence small text — plus terminal-style `$ toolName` call blocks grouped by thread, turn + result-turn badges, error/truncation/heuristic/orphan/unknown-origin tags, missing-result placeholder, collapsible raw `<pre>` args/result blocks with the 8 KiB truncation note, loading/failed(+retry)/empty states and the truncated-calls footer; exported pure helpers `groupToolCalls(calls, turns)` implementing the controller ruling — agent id → subagent → origin turn → turn-list attribution → unknown, main-first/subagent-by-earliest-turn/unknown-last ordering, effective-turn-then-ts sort — and `gapLabel(gap, call)` covering all 10 gap kinds with template params), web/src/components/ToolChain.test.tsx (new: SSR `renderToStaticMarkup` tests in the RequestDetail style plus direct helper tests for gap labels, grouping/ordering/attribution, banner verdicts/caveats/evidence, orphan/missing-result/tag rendering, args collapse, footer/states, en-US spot checks), web/src/locales/en-US.ts (tool-chain keys incl. parameterized gap/evidence/caveat templates)
- Tests/commands + results: RED first — `cd web && npx vitest run src/components/ToolChain.test.tsx` failed (Failed to load ./ToolChain, file absent). GREEN: same command → PASS (1 file, 16 tests); `npx tsc --noEmit` → clean. Full web suite deferred to Task 8 per brief.
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: Task 7 wires ToolChain into the conversation focus (`对话 | 工具链` switch, fetch/state, drawer opening). '重试' already existed in en-US.ts (`Retries`), so no duplicate key was added. Caveat counts are computed from the loaded calls (heuristic pairing count / originUnknown count), floored at 1 when the caveat code is present.

---

### Task 7: Conversation focus `对话 | 工具链` switch in Requests page

**Files:**
- Modify: `web/src/pages/Requests.tsx`
- Tests: `web/src/pages/Requests.dom.test.tsx`

**Interfaces:**
- Consumes: `getToolCalls`, `ToolChain`, `ToolCallsResponse`.
- Produces: conversation focus UI `Segmented` (`对话`/`工具链`), fetch on mode/conversation/tick, drawer opening from tool chain turn/gap.

- [ ] **Step 1: Write failing tests** in `Requests.dom.test.tsx`:
  - Mock `getToolCalls` in `vi.mock('../api/client')`; open focus via URL `/?view=conversations&conversation=conv-1` (or existing flow), switch to `工具链` via `.ant-segmented-item` label click → `getToolCalls("conv-1", 1000)` called and banner/call text rendered; switch back to `对话` renders turn list again; same-conversation tick refetch behavior if wired.
  - Click gap/turn link in tool chain calls `getRequest`/opens detail for that turn (or triggers detail state).
  - Error state from `getToolCalls` renders failed text and `重试` refetches.

- [ ] **Step 2: Run tests to verify failure** — `cd web && npx vitest run src/pages/Requests.dom.test.tsx` → FAIL.

- [ ] **Step 3: Implement**
  - State `convMode: 'turns' | 'tools'` (default `turns`), `toolCalls`, `toolLoading`, `toolFailed`, reload counter; reset tool data when conversation changes.
  - Effect `[conversationId, convMode, tick, reload]`: when `conversationId && convMode === 'tools'` fetch `getToolCalls(conversationId, 1000)` with active cancellation; set loading/failed/data.
  - Render the Segmented next to conversation title; keep KPI cards and title; below that render existing curve/turn list when `turns`, or `<ToolChain ... onOpenRequest={(rid) => { const turn = convDetail?.turnsList.find(t => t.requestId === rid); if (turn) setSelected(turnToRequestRow(turn, conversationId, convDetail?.title)); }} />` when `tools`.
  - When leaving conversation (conversationId empty) reset mode to `turns`.

- [ ] **Step 4: Run tests** — `cd web && npx vitest run src/pages/Requests.dom.test.tsx src/pages/Requests.test.ts` → PASS.

- [ ] **Step 5: Commit** `feat(web): add tool-chain mode to conversation focus`.

**Implementation record — Task 7**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) f2f0d034 `feat(web): add tool-chain mode to conversation focus`
- Files changed: web/src/pages/Requests.tsx (conversation focus: `convMode: 'turns' | 'tools'` state defaulting to `turns`, `toolCalls`/`toolLoading`/`toolFailed`/`toolReload` state; `Segmented` 对话/工具链 next to the conversation title with KPI cards kept; existing `ConversationCurve` + turns ListCards rendered only in `turns` mode, `<ToolChain data turns loading failed onRetry onOpenRequest>` rendered in `tools` mode; effect on `[conversationId, convMode, tick, toolReload]` fetching `getToolCalls(conversationId, 1000)` with active cancellation only when `conversationId && convMode === 'tools'`; `onOpenRequest` looks up `convDetail.turnsList` and calls `setSelected(turnToRequestRow(...))` when found, otherwise ignores; `onRetry` bumps the reload counter; mode resets to `turns` and tool data clears when the conversation exits, and tool data clears on switching to a different conversation), web/src/pages/Requests.dom.test.tsx (added `getToolCalls` to the `vi.mock('../api/client')` factory plus a mutable failure toggle; new `RequestsPage tool-chain mode` describe — URL-entered focus switching fetch/banner/call/turn-list hide + switch back, gap-link opens `getRequest`, getToolCalls failure renders 工具调用加载失败 + 重试 refetch succeeds, refresh tick refetches). No new en-US entries needed: 工具链/对话/工具调用加载失败/重试 already exist from Tasks 5–6; no new dependencies.
- Tests/commands + results: RED first — `cd web && npx vitest run src/pages/Requests.dom.test.tsx` failed (4 new tool-chain tests: segmented item 工具链 not found; 11 existing passed). GREEN: `cd web && npx vitest run src/pages/Requests.dom.test.tsx src/pages/Requests.test.ts` → PASS (2 files, 22 tests); `npx tsc --noEmit` → clean. Full web suite deferred to Task 8 per brief.
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: Switching conversation while staying in `tools` mode keeps tools mode and refetches for the new conversation (effect deps include `conversationId`, data cleared on switch) — brief only mandates the reset when leaving focus entirely. Tool-chain data is not cached across mode toggles within a conversation (re-entering `tools` refetches); tick also refetches in tools mode, which is covered by a test.

---

### Task 8: Docs + full gates

**Files:**
- Modify: `docs/reference.md` (toolAudit section: new columns `tool_audit_state`/`source`, `?conversation=` response `completeness`/`evidence`, verdict/gap categories, tool-chain view)
- Tests: full gates.

- [ ] **Step 1: Update docs** (English) covering additive columns, state values, source values, API response fields and verdict/caveat/gap semantics.
- [ ] **Step 2: Run full Go gate** — `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → PASS.
- [ ] **Step 3: Run full web gate** — `cd web && npm test && npm run build` → PASS.
- [ ] **Step 4: Commit** `docs: document tool-audit views and completeness`.

**Implementation record — Task 8**
- Date/status: 2026-12-18 / DONE
- Repo + commit: cuttle (feat/tool-audit-views) 1fb68b91363147afaab03ec502ad74367c52aea7 `docs: document tool-audit views and completeness`
- Files changed: docs/reference.md (expanded the existing `stats.toolAudit`/capture section only: additive `requests.tool_audit_state` values `ok`/`off`/`skipped`/`unavailable` plus legacy empty, and `request_tool_calls.source` values `response`/`request` plus legacy empty with first-seen-wins; `GET /api/stats/tool-calls?conversation=` response fields — flat `ToolChainCall` origin fields, `completeness` verdict/gaps/caveats semantics, overlapping `evidence` counters, `?request=` staying `{calls, truncatedCalls}`; Gemini read-time dedup; and the conversation-focus `对话 | 工具链` terminal-style view with completeness banner, including RequestDetail `captureOrigin`/`sseRetention`). No code changed.
- Tests/commands + results: Full Go gate `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → PASS (all 17 packages ok, `internal/health` no test files; stats 63.9s, gateway 30.4s, admin 24.9s). Full web gate `cd web && npm test && npm run build` → PASS (66 test files, 664 tests passed; `tsc && vite build` built in 10.17s, only the pre-existing >500 kB chunk-size warning). No fixes were needed.
- Review findings/fixes: none yet (review dispatched separately by caller).
- Deferred/limitations: docs-only task; verdict/gap/evidence semantics were verified against the landed `internal/stats/audit.go`, `internal/admin/handlers_toolcalls.go`, `internal/stats/{toolcalls,recorder_toolaudit}.go`, and `internal/toolaudit/states.go` rather than new tests. No browser visual verification (per repo testing notes: TypeScript/Vitest/HTTP checks only).
