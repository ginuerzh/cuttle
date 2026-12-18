# Tool Audit Extraction Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record structured tool-call chains (call + arguments + result, paired across turns) and five cheap per-request facts (generation params, usage details, content counts, explicit error flags, system prompt fingerprint), plus two capture-origin/retention marker columns, without touching x/core/converter and without adding new UI.

**Architecture:** New pure-parsing package `internal/toolaudit` (four-protocol request/response extraction, no internal deps except `tokenest`); `internal/rewriter` calls it on request/response directions and reports through `stats.Facts` (`Sink`); `Recorder` persists `request_tool_calls` rows post-`Insert` (conversation-scoped dedup set marked after success) and fills new `requests` columns; capture writes `capture_origin`/`sse_retention`; admin exposes detail fields and a read-only `GET /api/stats/tool-calls`.

**Tech Stack:** Go (stdlib + `internal/tokenest`), SQLite (modernc), existing antd/React console (no changes this phase).

**Spec:** `docs/superpowers/specs/2026-12-18-tool-audit-extraction-design.md`

## Global Constraints

- Never modify `../core`, `../x`, or `../llm-api-converter`.
- `GOWORK=off` for every Go command in this repo.
- Raw storage only (no redaction); caps 8 KiB arguments/result (UTF-8 safe), 128-byte tool name, 256 rows per request; truncated rows carry `arguments_truncated`/`result_truncated`.
- Tool rows retention follows `requests` (`requestsBefore` cleanup), not `capture.retain`.
- Dedup sets are conversation-scoped (`scope` = conversation id or `req:<requestID>`), bounded, marked only after successful DB write.
- Extraction failures never fail forwarding; `toolAudit=false` skips the whole channel and changes nothing else.
- Old capture rows with empty `capture_origin`/`sse_retention` mean unknown; never default to complete.
- No web changes this phase.
- Go gate: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`.

## Review Focus

- **No-conversation requests (scope `req:<id>`)**: dedup must not suppress a call/result within the same request nor break upsert; no cross-turn pairing is expected.
- **`toolAudit: false`**: no extraction, no new columns populated, existing title/usage/finish behavior unchanged.
- **Retry attempts (same sid)**: one fact per sid; duplicate calls from re-extraction must dedupe; failed `PutToolCalls` must not mark ids seen.
- **Old DB migration**: opening an existing stats.sqlite adds new columns/tables without errors; old rows read empty/zero; old captures stay unknown.
- **Gemini without call ids**: heuristic pairing deterministic (name+args hash + ordinal) and flagged `pairing=heuristic`; unmatched responses still stored as orphan rows.
- **Truncation boundary**: multi-byte UTF-8 at the 8 KiB cap never splits a rune; truncated flags set; dropped rows beyond 256 not marked seen.

## File Structure

- Create: `internal/toolaudit/toolaudit.go`, `internal/toolaudit/toolaudit_test.go`, `internal/toolaudit/usage.go` (or same file), `internal/toolaudit/response.go`
- Modify: `internal/tokenest/estimate.go`, `internal/config/config.go`, `internal/rewriter/rewriter.go`, `internal/stats/facts.go`, `internal/stats/recorder.go`, `internal/stats/store.go`, `internal/capture/capture.go`, `internal/gateway/build.go`, `internal/admin/labels.go`, `internal/admin/handlers_stats.go`, `internal/admin/server.go`, `docs/reference.md`, `example.yaml` (if stats block)
- Tests: per-file `*_test.go` as listed per task

---

### Task 1: `stats.toolAudit` config switch + wiring to rewriter

**Files:**
- Modify: `internal/config/config.go` (`Stats` struct ~L73-88)
- Modify: `internal/rewriter/rewriter.go` (`Options` ~L38-60)
- Modify: `internal/gateway/build.go` (`buildVariantHop` :480, `registerRewriter` :805, call sites :453,:469)
- Test: `internal/config/config_test.go`, `internal/gateway` affected tests compile

**Interfaces:**
- Produces: `Stats.ToolAuditValue() bool`; `gwrewriter.Options.ToolAudit bool`; `buildVariantHop(..., conversationTitle, toolAudit bool, ...)`; `registerRewriter(..., conversationTitle, toolAudit bool, ...)`.

- [ ] **Step 1: Write failing tests** in `internal/config/config_test.go`: YAML `stats:\n  toolAudit: false` → `c.Stats.ToolAuditValue() == false`; absent → true; `toolAudit: true` → true.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/config -run ToolAudit -count=1` → FAIL (undefined field/method).
- [ ] **Step 3: Implement** `ToolAudit *bool yaml:"toolAudit,omitempty" json:"toolAudit,omitempty"` + `ToolAuditValue()` (nil → true) in `config.go`; add `ToolAudit bool` to `rewriter.Options`; thread `cfg.Stats.ToolAuditValue()` through both `buildVariantHop` calls → `registerRewriter` → `Options.ToolAudit`; update all test call sites of these funcs.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/config ./internal/gateway ./internal/rewriter -count=1` and `GOWORK=off go build ./...` → PASS.
- [ ] **Step 5: Commit** `feat(config): add stats.toolAudit switch and wire to rewriter options`.

**Implementation record — Task 1**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `02fecc7c`
- Files changed: internal/config/config.go, internal/config/config_test.go, internal/rewriter/rewriter.go, internal/gateway/build.go
- Tests/commands + results: `GOWORK=off go test ./internal/config -run ToolAudit -count=1` RED (undefined ToolAuditValue) → GREEN; `GOWORK=off go test ./internal/config ./internal/gateway ./internal/rewriter -count=1` PASS; `GOWORK=off go build ./...` PASS
- Review findings/fixes: none
- Deferred/limitations: no test-side call sites needed updating (buildVariantHop/registerRewriter only called from build.go)

---

### Task 2: `internal/toolaudit` — tokenest exports, generation params, content counts, system fingerprint

**Files:**
- Modify: `internal/tokenest/estimate.go` (export `EstimateText`, `ImageTokens`, `DocumentTokens`)
- Create: `internal/toolaudit/toolaudit.go`, `internal/toolaudit/toolaudit_test.go`

**Interfaces:**
- Produces: `toolaudit.Call`, `toolaudit.Result`, `toolaudit.Facts`, `toolaudit.GenerationParams`, `toolaudit.ContentCounts`; `ExtractRequest(uri string, body []byte) Facts` (this task fills GenParams/ContentCounts/SystemSHA256/SystemTokens; Task 3 adds Calls/Results); `tokenest.EstimateText(string) float64`, `tokenest.ImageTokens=1600`, `tokenest.DocumentTokens=2000`.

- [ ] **Step 1: Write failing tests** `toolaudit_test.go`: table tests for gen params per protocol (Anthropic `max_tokens`/`temperature:0` present vs absent/`top_p`/`stop_sequences`/`tool_choice:{type:"tool",name:"x"}` → `"tool:x"`; Chat `max_completion_tokens` fallback; Responses `max_output_tokens`; Gemini `generationConfig.maxOutputTokens`,`temperature`,`topP`,`stopSequences`,`toolConfig.functionCallingConfig.mode`); content counts per protocol (Anthropic text/thinking/image/document blocks + tokens via `tokenest.EstimateText`; Chat string vs parts; Gemini text vs inlineData image); system fingerprint non-empty vs empty (sha len 64, tokens ≥1; empty → `""`/0).
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/toolaudit -count=1` → FAIL (package/types missing).
- [ ] **Step 3: Implement** tokenest exports; `toolaudit` types + `ExtractRequest` protocol dispatch by inbound URI (`/v1/messages`, `/v1/messages/count_tokens`→anthropic; `/v1/chat/completions`→chat; `/v1/responses`→responses; `/v1beta/models/`→gemini); empty/count_tokens/invalid JSON → zero Facts; gen params pointers for 0-valued temperature/top_p; content counts as spec §1; system fingerprint join `"\n"` → whitespace collapse → sha256 hex + `int(math.Ceil(EstimateText*1.1))`.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/toolaudit ./internal/tokenest -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(toolaudit): add generation params, content counts and system fingerprint extraction`.

**Implementation record — Task 2**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `cad6d53e`
- Files changed: internal/tokenest/estimate.go, internal/toolaudit/toolaudit.go (new), internal/toolaudit/toolaudit_test.go (new)
- Tests/commands + results: `GOWORK=off go test ./internal/toolaudit -count=1` RED (undefined types) → GREEN; `GOWORK=off go test ./internal/toolaudit ./internal/tokenest -count=1` PASS
- Review findings/fixes: chat content-part `image_url`/`file` cases added after first RED run (test caught missing media types)
- Deferred/limitations: request-side calls/results appended by Task 3 (stub `appendRequestCalls` present)

---

### Task 3: `toolaudit` — request-side tool calls and results (four protocols, Gemini heuristic pairing)

**Files:**
- Create: `internal/toolaudit/request_calls.go`
- Test: `internal/toolaudit/toolaudit_test.go` (append tests)

**Interfaces:**
- Consumes: `ExtractRequest` from Task 2.
- Produces: `ExtractRequest` fills `Calls`/`Results` with the exact shapes in spec §1 (Anthropic `tool_use`/`tool_result`; Chat `tool_calls`/`role=tool`, legacy `function_call`; Responses `function_call`/`custom_tool_call`/`function_call_output`; Gemini `functionCall`/`functionResponse` with `call_id = "gemini:"+sha256(name+"\x00"+args)[:16]+":"+n`, `Pairing="heuristic"`, orphan `"gemini:orphan:"+name+":"+n`).

- [ ] **Step 1: Write failing tests**: one test per protocol containing call+result; assert CallID/Name/Arguments/Result/IsError; `custom_tool_call.input`; Responses `call_id` preferred over `id`; Chat legacy `function_call`; Gemini heuristic pairing order and orphan result; Anthropic `tool_result.content` block array text joined; `is_error` only from explicit fields.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/toolaudit -run ToolCalls -count=1` → FAIL.
- [ ] **Step 3: Implement** request-side walkers added to `ExtractRequest`; result text normalization joins text blocks with `""`/`"\n"` (document the choice in a short comment: join with `\n`); no redaction.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/toolaudit -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(toolaudit): extract request-side tool calls and results for four protocols`.

**Implementation record — Task 3**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `d3f6432b`
- Files changed: internal/toolaudit/request_calls.go (new), internal/toolaudit/toolaudit.go (stub removed), internal/toolaudit/toolaudit_test.go
- Tests/commands + results: `GOWORK=off go test ./internal/toolaudit -run ToolCalls -count=1` RED → GREEN; `GOWORK=off go test ./internal/toolaudit -count=1` PASS
- Review findings/fixes: removed temporary `appendRequestCalls` stub, implemented in request_calls.go
- Deferred/limitations: Gemini heuristic pairing ids depend on message order (documented accepted limitation); legacy Chat `function_call` paired by name FIFO

---

### Task 4: `toolaudit` — response-side calls, usage details, truncation helper

**Files:**
- Create: `internal/toolaudit/response.go`, `internal/toolaudit/usage.go`
- Test: `internal/toolaudit/response_test.go` (or append to toolaudit_test.go)

**Interfaces:**
- Produces: `ExtractResponseCalls(b []byte, ssePhase string) []Call` (spec §1: end→nil; non-stream shapes for all four protocols; SSE event frames only Responses `response.completed`/`incomplete`/`failed` with `response.output[]`; response Calls have `FromResponse=true`, Gemini `call_id="gemini:resp:"+name+":"+n`); `ExtractUsage(b []byte) UsageDetails` (max over known paths incl. `message.usage` and `response.usage`, Gemini `usageMetadata.thoughtsTokenCount`); `TruncateBytes(s string, max int) (string, bool)`; consts `MaxArgumentsBytes=8192`, `MaxToolNameBytes=128`, `MaxCallsPerRequest=256`.

- [ ] **Step 1: Write failing tests** covering: non-stream Anthropic/Chat/Gemini/Responses bodies; Responses wrapped vs bare output; `custom_tool_call.input`; SSE `response.completed` event frame with `event:` line; SSE non-terminal frame → nil; `ssePhase=="end"` → nil; usage paths (Anthropic stream `message_start` `message.usage.cache_creation_input_tokens`; Chat `completion_tokens_details.reasoning_tokens`; Responses `response.usage.input_tokens_details.cache_write_tokens` + `output_tokens_details.reasoning_tokens`; Gemini `usageMetadata.thoughtsTokenCount`); `TruncateBytes` multi-byte rune at boundary and `max<=0` no-op.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/toolaudit -run 'Response|Usage|Truncate' -count=1` → FAIL.
- [ ] **Step 3: Implement** as spec §1; local SSE `data:` payload extractor; fail silently on invalid JSON.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/toolaudit -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(toolaudit): add response-side call, usage detail and truncation helpers`.

**Implementation record — Task 4**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `e3c356c3`
- Files changed: internal/toolaudit/response.go (new), internal/toolaudit/usage.go (new), internal/toolaudit/response_test.go (new)
- Tests/commands + results: `GOWORK=off go test ./internal/toolaudit -run 'Response|Usage|Truncate' -count=1` RED (undefined) → GREEN; `GOWORK=off go test ./internal/toolaudit -count=1` PASS
- Review findings/fixes: simplified usageEnvelope struct (embedded duplicate fields removed)
- Deferred/limitations: Anthropic/Chat streaming delta assembly intentionally not implemented (accepted gap per spec)

---

### Task 5: `Sink`/`Facts` extension + rewriter hooks

**Files:**
- Modify: `internal/rewriter/rewriter.go` (`Sink` ~L25-35, `Rewrite` request block ~L104, response block ~L123-145)
- Modify: `internal/stats/facts.go`
- Test: `internal/rewriter/rewriter_test.go`, `internal/stats/facts_test.go`

**Interfaces:**
- Consumes: `toolaudit.ExtractRequest` (Tasks 2-3), `ExtractResponseCalls`/`ExtractUsage` (Task 4).
- Produces: `Sink` methods `AddToolAudit(sid string, f toolaudit.Facts)`, `AddUsageDetails(sid string, cacheWrite, reasoning int)`, `HasToolAuditCall(scope, callID string) bool`, `HasToolAuditResult(scope, callID string) bool`, `MarkToolAuditCall(scope, callID string)`, `MarkToolAuditResult(scope, callID string)`; `Fact` fields `ToolCalls`, `ToolResults`, `GenParams`, `ContentCounts`, `SystemSHA256`, `SystemTokens`, `CacheWriteTokens`, `ReasoningTokens`; `Facts` bounded sets (cap 65536, clear on overflow).

- [ ] **Step 1: Write failing tests**: `rewriter_test.go` `sinkStub` gains new methods and records `toolAudit` calls/usage; tests — request extraction calls `AddToolAudit` with calls/results/params/counts/fingerprint; `ToolAudit:false` skips; count_tokens skips; already-seen call/result filtered (stub returns true from `HasToolAudit*`); response non-stream calls reported; `response.completed` SSE frame reported; usage details reported; `facts_test.go` — merge dedup, gen/counts/fingerprint fill, usage max, set capacity clears, scoped keys.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/rewriter ./internal/stats -run 'ToolAudit|Facts' -count=1` → FAIL.
- [ ] **Step 3: Implement** Sink methods on `Facts`; rewriter request-side hook (scope = convID or `"req:"+meta.SID`; filter via Has; pass filtered `toolaudit.Facts` only if any field non-empty) before `eng.Rewrite`; response-side hook inside existing `response && Sink != nil` block (usage always; calls for `SSEPhase==""`/`start`/`event`); update `sinkStub` and any other `Sink` implementers.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/rewriter ./internal/stats -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(rewriter): extract tool audit facts through Sink into Facts`.

**Implementation record — Task 5**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `ebbec35b`
- Files changed: internal/rewriter/rewriter.go, internal/rewriter/rewriter_test.go, internal/rewriter/toolaudit_test.go (new), internal/stats/facts.go, internal/stats/facts_test.go
- Tests/commands + results: `GOWORK=off go test ./internal/rewriter ./internal/stats -run 'ToolAudit|Facts' -count=1` RED → GREEN; `GOWORK=off go test ./internal/rewriter ./internal/stats -count=1` PASS; `GOWORK=off go build ./... && GOWORK=off go vet ./...` PASS
- Review findings/fixes: test fixture lacked a text block so ContentCounts was legitimately empty; added text block rather than weakening assertion; simplified setHas helper
- Deferred/limitations: scope for no-conversation requests is `req:<sid>` (no cross-turn dedup); response-side Anthropic/Chat streaming deltas not assembled (spec gap)

---

### Task 6: Store schema + tool-call persistence + new request/capture columns

**Files:**
- Modify: `internal/stats/store.go`
- Modify: `internal/capture/capture.go` (Capture struct fields only in this task: `Origin`, `SSERetention`)
- Test: `internal/stats/store_test.go`, `internal/capture/capture_test.go`

**Interfaces:**
- Produces: `stats.ToolCall` struct (spec §5); `Store.PutToolCalls(ctx, calls []ToolCall) error`; `Store.ToolCallsByConversation(ctx, conversationID string, limit int) ([]ToolCall, bool, error)`; `Store.ToolCallsByRequest(ctx, requestID string, limit int) ([]ToolCall, bool, error)`; `Request` fields `CacheWriteTokens/ReasoningTokens/GenParams/ContentCounts/SystemSHA256/SystemTokens` (`json:"-"`); `capture.Capture.Origin`/`SSERetention` JSON `captureOrigin`/`sseRetention`.

- [ ] **Step 1: Write failing tests**: fresh store migrate creates `request_tool_calls`; `PutToolCalls` insert then result-backfill upsert keeps first-seen request_id/ts and fills result/result_request_id/is_error; `ToolCallsByConversation` order/limit/truncated; `ToolCallsByRequest`; `Cleanup` deletes old tool rows by `requestsBefore`; `requests` new columns Insert→Get round-trip + `Request` JSON omits them; opening a legacy DB (test helper matching existing old-schema tests) migrates without error and reads zeros; `request_captures` Put/Get round-trip Origin/SSERetention.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/stats -run 'ToolCall|Audit|Capture' -count=1` → FAIL.
- [ ] **Step 3: Implement** migrate statements, `ensureColumns` for requests (6 cols) and request_captures (2 cols), `Request` fields, `Insert` columns/values, `Get`/scanRequests select+scan, `PutToolCalls`, `ToolCallsByConversation`, `ToolCallsByRequest`, `Cleanup` delete; `Capture` fields; `PutCapture`/`GetCapture` two columns.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/stats ./internal/capture -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(stats): add tool call table, audit columns and capture markers`.

**Implementation record — Task 6**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `80205560`
- Files changed: internal/stats/store.go, internal/stats/toolcalls.go (new), internal/stats/toolcalls_test.go (new), internal/capture/capture.go
- Tests/commands + results: `GOWORK=off go test ./internal/stats -run 'ToolCall|Audit|CaptureMarker|OldDBCapture' -count=1` RED → GREEN; `GOWORK=off go test ./internal/stats ./internal/capture -count=1` PASS
- Review findings/fixes: none
- Deferred/limitations: per-request row cap (256) and truncation flagging left to Task 7 recorder; rollups unchanged per spec

---

### Task 7: Capture origin/retention markers and Recorder wiring

**Files:**
- Modify: `internal/capture/capture.go` (`Start`, `Offer`, attempt reset)
- Modify: `internal/stats/recorder.go` (`Record`)
- Test: `internal/capture/capture_test.go`, `internal/stats/recorder_test.go`

**Interfaces:**
- Consumes: Task 5 `Fact` fields; Task 6 `Store.PutToolCalls`/`ToolCall`, `Capture.Origin`.
- Produces: rows built in `Recorder.Record` (scope, caps/truncation, 256 rows, marks after successful `PutToolCalls` via `Facts.MarkToolAuditCall/Result`).

- [ ] **Step 1: Write failing tests**: capture `Start` rule→`Origin="rule"`, errors→`"errors"`, sample→`"sample"`; `Offer` SSE → `SSERetention="first_last"`; attempt reset preserves Origin resets SSERetention; recorder synthetic capture `Origin=snap.Mode`; errors-mode success drop preserves Origin/SSERetention; recorder test: request with tool facts writes rows (call+result merged), result-only rows, 256 cap, truncation flags, `Insert` failure / `PutToolCalls` failure does not mark seen (assert via a fake store? use real store and a hook or verify Has after Record; test failure path by calling `Record` with a closed store or by directly exercising helper — keep simple by testing helper function + one end-to-end).
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/capture ./internal/stats -run 'Origin|Retention|ToolAudit' -count=1` → FAIL.
- [ ] **Step 3: Implement** capture markers (newSession unchanged; set Origin after creation; attempt reset copies Origin, clears SSERetention); Recorder fills req new columns from fact, after `Insert` builds rows and calls `PutToolCalls`, marks seen for written rows (`ToolName/Arguments` non-empty → MarkCall; `Result` non-empty → MarkResult), failure logs only; snapshot drops preserve markers.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/capture ./internal/stats -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(stats): wire recorder tool-audit persistence and capture markers`.

**Implementation record — Task 7**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `3a2aadc5`
- Files changed: internal/capture/capture.go, internal/capture/capture_test.go, internal/stats/recorder.go, internal/stats/recorder_toolaudit.go (new), internal/stats/recorder_audit_test.go (new)
- Tests/commands + results: targeted RED → GREEN; `GOWORK=off go test ./internal/capture ./internal/stats -count=1` PASS; `GOWORK=off go build ./... && GOWORK=off go vet ./...` PASS
- Review findings/fixes: test payload lacked a header so the header-mode snapshot was legitimately dropped; added User-Agent to the fixture instead of weakening the assertion; removed unused import
- Deferred/limitations: tool rows write failure only logs (verified request row survives and call not marked seen); per-request cap drops beyond 256 not marked seen

---

### Task 8: Admin detail fields + `GET /api/stats/tool-calls`

**Files:**
- Modify: `internal/admin/labels.go` (`requestView` shadow fields + `withAudit()`)
- Modify: `internal/admin/handlers_stats.go` (`handleRequest`, new `handleToolCalls`)
- Modify: `internal/admin/server.go` (register route)
- Test: `internal/admin/*_test.go`

**Interfaces:**
- Consumes: Task 6 `store.ToolCallsByConversation/ByRequest`, `stats.ToolCall`.
- Produces: `GET /api/stats/tool-calls` response `{"calls":[...],"truncatedCalls":bool}`; detail JSON fields `cacheWriteTokens`, `reasoningTokens`, `genParams`, `contentCounts`, `systemSha256`, `systemTokens`.

- [ ] **Step 1: Write failing tests**: handler auth (no session 401), 503 when stats nil (follow existing test pattern), 400 when neither `conversation` nor `request`, unknown id → `{"calls":[],"truncatedCalls":false}`, limit clamp/default, reading inserted rows; `handleRequest` returns the six fields and list rows omit them.
- [ ] **Step 2: Run** `GOWORK=off go test ./internal/admin -run 'ToolCalls|Audit' -count=1` → FAIL.
- [ ] **Step 3: Implement** shadows + `withAudit()` called in `handleRequest`; handler with clamp default 100 max 1000; route `api.HandleFunc("GET /api/stats/tool-calls", s.handleToolCalls)`.
- [ ] **Step 4: Run** `GOWORK=off go test ./internal/admin -count=1` → PASS.
- [ ] **Step 5: Commit** `feat(admin): expose request audit fields and tool-call timeline endpoint`.

**Implementation record — Task 8**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `000f1ea6`
- Files changed: internal/admin/labels.go, internal/admin/handlers_stats.go, internal/admin/handlers_toolcalls.go (new), internal/admin/server.go, internal/admin/toolcalls_test.go (new)
- Tests/commands + results: `GOWORK=off go test ./internal/admin -run 'ToolCalls|Audit' -count=1` RED (404 / missing fields) → GREEN; `GOWORK=off go test ./internal/admin -count=1` PASS; `GOWORK=off go build ./... && GOWORK=off go vet ./...` PASS
- Review findings/fixes: detail shadows only populated when nonzero so existing detail payloads stay unchanged; list JSON verified free of audit fields
- Deferred/limitations: web rendering of these fields is out of scope this phase (spec Non-goals); `withAudit` returns no keys for zero values

---

### Task 9: Docs + full Go gate

**Files:**
- Modify: `docs/reference.md` (stats table: `toolAudit`; brief capture markers mention if capture section exists)
- Modify: `example.yaml` (commented `toolAudit` under `stats:`)
- Test: full gate.

- [ ] **Step 1: Update docs** (English; stats table row `| toolAudit | true | ... |`; example.yaml comment).
- [ ] **Step 2: Run full gate** `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → PASS.
- [ ] **Step 3: Commit** `docs: document stats.toolAudit and tool-call audit storage`.

**Implementation record — Task 9**
- Date/status: 2026-12-18, complete
- Repo + commit: cuttle `722855d6`
- Files changed: docs/reference.md, example.yaml
- Tests/commands + results: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` PASS (all packages, incl. config example.yaml load test)
- Review findings/fixes: none
- Deferred/limitations: README user guide not touched beyond reference.md (reference is the documented user-guide home per repo note)

## Final review

Verdict: APPROVE WITH NITS (fresh reviewer, whole branch `c16037e8..HEAD`); no Critical/Important findings.

- Final: Ruling: capture `capture_origin`/`sse_retention` markers are written even when `toolAudit: false` — they are capture-completeness metadata (§5/§6, not gated by the audit switch), while the audit columns/tool rows stay empty; documented in reference.md — cost if wrong: an operator disabling audit still stores mode strings.
- Final: Ruling: `arguments`/`result` remain raw (no redaction); UTF-8 safe truncation at 8 KiB with `*_truncated` flags; tool-name truncation has no flag column (spec schema) — cost if wrong: clipped long names look complete.
- Final: Ruling: response-side Gemini tail calls use `gemini:resp:<name>:<n>` while request-side calls use `gemini:<hash>:<n>` (spec-prescribed), so a Gemini tail call can appear twice when it later replays in history — phase-2 completeness/pairing work should reconcile by name+args.
- Final minor (deferred): empty-text results with `is_error:true` can lose the error flag because upsert backfill requires non-empty `result` (recorder_toolaudit.go/toolcalls.go).
- Final minor (deferred): protocol calls with empty `CallID` collapse to one fact/row; legacy Chat orphan results use `chat:fn:<name>` without ordinal.
- Final minor (deferred): 256-row cap emits calls before result-only rows rather than interleaving document order.
- Final minor (deferred): extraction hooks have no `defer recover` on the hot path; `AddToolAudit` merge is linear.
- Final minor (deferred): test gaps — `toolAudit:false` end-to-end columns zero; old-DB request columns read zero; dropped >256 calls not marked seen; recorder-level multi-byte boundary.
- Gate re-run after formatting cleanup: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` PASS; sibling repos untouched (only pre-existing unrelated `x` working-tree changes existed before this branch).

## PR review fixes (2026-12-18, PR #8)

All items from the maintainer review were fixed with tests, full Go gate green:

- `custom_tool_call_output` now handled alongside `function_call_output` (test `TestExtractRequestResponsesCustomToolCallOutput`).
- Responses `reasoning` items no longer double-counted in `ContentCounts` (test `TestExtractRequestResponsesReasoningNotDoubleCounted`); input items parsed once and reused for both counts and calls.
- Empty tool results now backfill `result_request_id`/`is_error` via `result_request_id` gating instead of `result != ''`; seen sets stay consistent (tests `TestToolCallsEmptyResultBackfill`, `TestRecorderEmptyResultMarksSeen`).
- `contentText` preserves JSON-object/structured tool results via `compactJSON` fallback (test `TestExtractRequestStructuredToolResult`).
- Errors-mode success drop clears `sse_retention` with the discarded bodies (test updated).
- Conversationless requests skip seen-set checks/marks (tests `TestRewriteToolAuditConversationlessSkipsSeenCheck`, `TestRecorderConversationlessDoesNotMarkSeen`).
- Added `idx_tool_calls_ts` for retention cleanup (test `TestToolCallsTSIndexExists`).
- `ExtractRequest` now unmarshals each protocol body once and passes parsed envelopes to the call/result extractors (no second full-body unmarshal; Gemini parts parsed once).
- Response-side `ExtractResponseCalls` now reads the client-facing rewritten body (`res.Data`) so call ids match what the client replays next turn; usage details still read the upstream `b`.
