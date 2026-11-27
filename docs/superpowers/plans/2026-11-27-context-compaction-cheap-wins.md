# Context-compaction cheap wins — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Land the three cheap items from the 2026-11-27 compaction feasibility review: carry the catalog context limit into the compiled target, shape context-overflow errors in the inbound protocol's shape, and route an agent's own compaction request through a `when: compact` binding.

**Architecture:** The rewriter already sees every request and response body and knows the inbound protocol from `meta.URI`. Task 1 adds the target model's context window to `upstreamTarget` and `rewriter.Options`. Task 2 uses it to rewrite context-overflow error bodies into the client protocol's trigger shape. Task 3 adds a second binding class, `when: compact`, selected by the x matcher from headers (Codex, DSH) and body fields (Claude Code and others), so a compaction request can take a cheap route without changing normal traffic.

**Tech Stack:** Go (cuttle module, `GOWORK=off`), x routing matcher (`Header`, `BodyJSON`), React/Vite console (Ant Design), Vitest.

**Spec:** `docs/superpowers/specs/2026-11-27-context-compaction-feasibility.md` and `docs/superpowers/specs/2026-11-27-magpie-compaction-survey.md`.

## Global Constraints

- Run Go commands with `GOWORK=off`; the module tags in `go.mod` are what ship.
- Do not edit sibling repositories (`../core`, `../x`, `../llm-api-converter`).
- Config stays strict (`KnownFields`); unknown `when` values keep failing.
- `when` remains one of `""`, `"subagent"`, `"compact"`; at least one unconditional binding is still required.
- Error shaping must never turn a non-overflow error into an overflow; vendor messages are preserved, only the trigger fields change.
- UI source strings are Chinese; add the English side in `web/src/locales/en-US.ts`.
- Commit after each task, with that task's Implementation record in the same commit. Never push.

## Review Focus

- A normal turn that quotes a compaction prompt in its history is classified as a compaction and routed cheap. Prompts are matched only inside known JSON fields, but a user can still paste one; document the consequence.
- A compaction body larger than x's 1 MiB matcher prefix loses the tail (the last user message). Claude Code's system prompt is the reliable signal; document the limit.
- A client whose compaction prompt is not in the table is not classified. The table is data; add clients as they appear.
- A context-overflow error returned as SSE arrives as frames, not a JSON body. This plan shapes non-stream JSON only; document the gap.
- An upstream returns a byte-cap 413 ("request body too large"), not a token overflow. The classifier must not match it.

---

### Task 1: Carry the catalog context limit into the compiled target

**Files:**
- Modify: `internal/gateway/catalog_limits.go`
- Modify: `internal/gateway/upstream.go`
- Modify: `internal/gateway/build.go`
- Modify: `internal/rewriter/rewriter.go`
- Test: `internal/gateway/catalog_limits_test.go`
- Test: `internal/gateway/upstream_target_test.go`
- Test: `internal/rewriter/rewriter_test.go`

**Interfaces:**
- Produces: `catalogModel.Context int`; `upstreamTarget.contextLimit int`; `rewriter.Options.ContextLimit int`.
- Produces: `compileTarget(prov provider.Provider, _ gwconfig.Provider, n gwconfig.Node, maxOutputTokens, contextLimit int, efforts []string, api provider.API) (upstreamTarget, error)`.

- [ ] **Step 1: Write the failing catalog test**

Add to `internal/gateway/catalog_limits_test.go`:

```go
func TestFetchCatalogInfoCollectsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"glm-5.3","limit":{"context":131072}}]}`)
	}))
	defer srv.Close()

	cfg := &gwconfig.Config{
		Providers: []gwconfig.Provider{{ID: "p1", Name: "p1", Type: "generic", Chat: srv.URL}},
		Nodes:     []gwconfig.Node{{ID: "n1", Name: "n1", Provider: "p1", Model: "glm-5.3"}},
	}
	got, ok := fetchCatalogInfo(context.Background(), cfg, xlogger.Nop())["p1"]["glm-5.3"]
	if !ok {
		t.Fatal("model with only a context limit is missing from catalog info")
	}
	if got.Context != 131072 || got.Output != 0 || got.Efforts != nil {
		t.Fatalf("catalog = %+v, want context 131072 and nothing else", got)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOWORK=off go test ./internal/gateway -run TestFetchCatalogInfoCollectsContext -count=1`
Expected: FAIL (no `Context` field / model skipped).

- [ ] **Step 3: Implement the catalog field**

In `catalog_limits.go`, add `Context int` to `catalogModel`, include `m.Context <= 0` in the skip condition, and set `Context: m.Context` when building the entry. Update the type comment: a missing entry means the listing reported no output, context or effort metadata.

- [ ] **Step 4: Run the catalog tests**

Run: `GOWORK=off go test ./internal/gateway -run TestFetchCatalogInfo -count=1`
Expected: PASS.

- [ ] **Step 5: Write the failing target test**

Add to `internal/gateway/upstream_target_test.go`:

```go
func TestCompileNodeTargetsCarriesContextLimit(t *testing.T) {
	p := gwconfig.Provider{Name: "ds", Type: "deepseek", Chat: "https://ds.example/v1"}
	n := gwconfig.Node{Name: "n", Provider: "ds", Model: "deepseek-v4-flash"}
	catalog := catalogInfo{"ds": {"deepseek-v4-flash": {Context: 131072}}}

	targets, err := compileNodeTargets(p, n, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if got := targets.defaultTarget.contextLimit; got != 131072 {
		t.Fatalf("context limit = %d, want 131072", got)
	}
}
```

- [ ] **Step 6: Run it and see it fail**

Run: `GOWORK=off go test ./internal/gateway -run TestCompileNodeTargetsCarriesContextLimit -count=1`
Expected: FAIL.

- [ ] **Step 7: Implement the target field and plumbing**

Add `contextLimit int` to `upstreamTarget`; add the `contextLimit` parameter to `compileTarget` and set it; pass `info.Context` at all three call sites in `compileNodeTargets`. Add `ContextLimit int` to `rewriter.Options` with a comment that 0 means unknown, and set `ContextLimit: target.contextLimit` in `registerRewriter`.

- [ ] **Step 8: Run the target and rewriter tests**

Run: `GOWORK=off go test ./internal/gateway -run 'TestCompileNodeTargets|TestFetchCatalogInfo' -count=1`
Run: `GOWORK=off go test ./internal/rewriter -count=1`
Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/gateway/catalog_limits.go internal/gateway/upstream.go internal/gateway/build.go internal/rewriter/rewriter.go internal/gateway/catalog_limits_test.go internal/gateway/upstream_target_test.go docs/superpowers/plans/2026-11-27-context-compaction-cheap-wins.md
git commit -m "feat(gateway): carry the catalog context limit into the target"
```

**Implementation record:**
- Date/status: 2026-11-27, complete.
- Repository + commit: cuttle; this commit (recorded again with its SHA in the follow-up docs commit).
- Files changed: `internal/gateway/catalog_limits.go`, `internal/gateway/upstream.go`, `internal/gateway/build.go`, `internal/rewriter/rewriter.go`, `internal/gateway/catalog_limits_test.go`, `internal/gateway/upstream_target_test.go`.
- Tests/commands and results: `GOWORK=off go test ./internal/gateway -run 'TestFetchCatalogInfo|TestCompileNodeTargets' -count=1` PASS; `GOWORK=off go test ./internal/gateway ./internal/rewriter -count=1` PASS.
- Review findings and fixes: a model that reports only a context window was previously skipped by `fetchCatalogRequest`; the skip condition now includes `Context`. `compileTarget` gained `contextLimit` and all three call sites pass `info.Context`.
- Deferred items/limitations: the context limit is not yet exposed in the console or route health; it is consumed by Task 2's overflow shaping and available to a future compaction policy.

---

### Task 2: Shape context-overflow errors in the inbound protocol

**Files:**
- Create: `internal/rewriter/overflow.go`
- Create: `internal/rewriter/overflow_test.go`
- Modify: `internal/rewriter/rewriter.go`
- Test: `internal/rewriter/rewriter_test.go`

**Interfaces:**
- Consumes: `rewriter.Options.ContextLimit` from Task 1.
- Produces: `shapeOverflow(body []byte, inbound string, contextLimit int) []byte` — nil when the body is not a context-overflow error or the inbound protocol is unknown.

- [ ] **Step 1: Write the failing table test**

Create `internal/rewriter/overflow_test.go` with cases:

```go
func TestShapeOverflow(t *testing.T) {
	tests := []struct {
		name    string
		inbound string
		body    string
		want    string
	}{
		{
			name:    "openai body to anthropic client",
			inbound: "anthropic",
			body:    `{"error":{"message":"This model's maximum context length is 8192 tokens.","type":"invalid_request_error","code":"context_length_exceeded"}}`,
			want:    `{"error":{"message":"prompt is too long: This model's maximum context length is 8192 tokens. (model context: 131072 tokens)","type":"invalid_request_error"},"type":"error"}`,
		},
		{
			name:    "anthropic body to openai client",
			inbound: "openai-chat",
			body:    `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens"}}`,
			want:    `{"error":{"code":"context_length_exceeded","message":"prompt is too long: 210000 tokens (model context: 131072 tokens)","type":"invalid_request_error"}}`,
		},
		{
			name:    "gemini client",
			inbound: "gemini",
			body:    `{"error":{"message":"input token count exceeds the maximum","code":400}}`,
			want:    `{"error":{"code":400,"message":"input token count exceeds the maximum (model context: 131072 tokens)","status":"INVALID_ARGUMENT"}}`,
		},
		{
			name:    "not an overflow",
			inbound: "anthropic",
			body:    `{"error":{"message":"rate limit exceeded","type":"rate_limit_error"}}`,
			want:    "",
		},
		{
			name:    "byte cap is not an overflow",
			inbound: "anthropic",
			body:    `{"error":{"message":"request body is too large: 40.1 MB over the 32 MB limit"}}`,
			want:    "",
		},
		{
			name:    "unknown inbound",
			inbound: "",
			body:    `{"error":{"message":"maximum context length exceeded"}}`,
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shapeOverflow([]byte(tt.body), tt.inbound, 131072)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("shapeOverflow = %s, want nil", got)
				}
				return
			}
			if string(got) != tt.want {
				t.Fatalf("shapeOverflow = %s, want %s", got, tt.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOWORK=off go test ./internal/rewriter -run TestShapeOverflow -count=1`
Expected: FAIL (undefined).

- [ ] **Step 3: Implement the shaper**

In `overflow.go`:
- `isContextOverflow(message, typ, code string) bool` matches only token-window words: `context_length_exceeded`, `context length`, `context window`, `prompt is too long`, `input is too long`, `maximum number of tokens`, `exceeds the maximum`, `too many tokens`. It must return false for `body too large`, `entity too large`, `request_too_large`, `rate limit`, `quota`, `overloaded`.
- `shapeOverflow` trims whitespace; rejects bodies over `maxErrorPayload`; parses top-level JSON; requires an `error` field or top-level `type == "error"`; extracts message/type/code via the existing helpers; returns nil for non-overflow or unknown inbound.
- Build the message: keep the upstream message; if inbound is `anthropic` and the message does not start with `prompt is too long`, prefix it; append ` (model context: N tokens)` when `contextLimit > 0` and the message does not already contain that number.
- Shapes (marshal with `json.Marshal`, field order is not significant):
  - `anthropic`: `{"type":"error","error":{"type":"invalid_request_error","message":msg}}`
  - `openai-chat` / `openai-responses`: `{"error":{"message":msg,"type":"invalid_request_error","param":null,"code":"context_length_exceeded"}}`
  - `gemini`: `{"error":{"code":400,"message":msg,"status":"INVALID_ARGUMENT"}}`
- Return nil if the body is already exactly the shape for that inbound (compare marshaled bytes).

- [ ] **Step 4: Run the table test**

Run: `GOWORK=off go test ./internal/rewriter -run TestShapeOverflow -count=1`
Expected: PASS.

- [ ] **Step 5: Wire it into Rewrite and add the integration test**

In `rewriter.go`, after `res, err := r.eng.Rewrite(...)` succeeds and before `captureRewrite`, add:

```go
if strings.EqualFold(meta.Direction, "response") && meta.SSEPhase == "" {
	res.Data = shapeOverflow(res.Data, inbound, r.opts.ContextLimit)
}
```

Add `TestRewriteShapesContextOverflow` to `rewriter_test.go`: a real engine, request URI `/v1/messages`, response body an OpenAI overflow error, Options with `ContextLimit: 131072`; assert the returned body is the Anthropic error shape. Also assert a rate-limit error is unchanged.

- [ ] **Step 6: Run the rewriter package**

Run: `GOWORK=off go test ./internal/rewriter -count=1`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/rewriter/overflow.go internal/rewriter/overflow_test.go internal/rewriter/rewriter.go internal/rewriter/rewriter_test.go docs/superpowers/plans/2026-11-27-context-compaction-cheap-wins.md
git commit -m "feat(rewriter): shape context-overflow errors for the inbound protocol"
```

**Implementation record:**
- Date/status: 2026-11-27, complete.
- Repository + commit: cuttle; this commit (SHA recorded in the follow-up docs commit).
- Files changed: `internal/rewriter/overflow.go`, `internal/rewriter/overflow_test.go`, `internal/rewriter/rewriter.go`, `internal/rewriter/rewriter_test.go`.
- Tests/commands and results: `GOWORK=off go test ./internal/rewriter -run 'TestShapeOverflow|TestRewriteShapesContextOverflow' -count=1` PASS; `GOWORK=off go test ./internal/rewriter ./internal/gateway -count=1` PASS.
- Review findings and fixes: the first wiring assigned `res.Data = shapeOverflow(...)` unconditionally and cleared every non-overflow response; it now assigns only when the shaper returns non-nil. The classifier rejects byte-cap 413s, rate limits and non-error envelopes; a successful reply quoting "context window" is not rewritten.
- Deferred items/limitations: SSE error frames are not shaped (the plan shapes non-stream JSON only); the HTTP status passes through, so a 413 keeps its status while the body carries the client's trigger fields.

---

### Task 3: Add `when: compact` and a compaction matcher

**Files:**
- Create: `internal/agent/compaction.go`
- Create: `internal/agent/compaction_test.go`
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/gateway/build.go`
- Modify: `internal/gateway/bindingprobe.go`
- Test: `internal/gateway/entrypoint_e2e_test.go`

**Interfaces:**
- Produces: `agent.CompactionRule() string` — an x routing rule that matches a compaction request by header or body.
- Produces: `config.BindingWhenCompact = "compact"`.
- Consumes: nothing from Tasks 1–2.

- [ ] **Step 1: Write the failing agent test**

Create `internal/agent/compaction_test.go`:

```go
func TestCompactionRuleMatchesKnownSignals(t *testing.T) {
	m, err := xrouting.NewMatcher(agent.CompactionRule())
	if err != nil {
		t.Fatalf("rule does not parse: %v", err)
	}
	tests := []struct {
		name   string
		header http.Header
		body   string
		want   bool
	}{
		{"claude code system", nil, `{"model":"m","system":[{"type":"text","text":"You are a helpful AI assistant tasked with summarizing conversations."}],"messages":[]}`, true},
		{"claude code ask", nil, `{"model":"m","system":"sys","messages":[{"role":"user","content":[{"type":"text","text":"Your task is to create a detailed summary of the conversation so far"}]}]}`, true},
		{"opencode system", nil, `{"model":"m","messages":[{"role":"system","content":"You are a context summarization agent."}]}`, true},
		{"codex trigger", nil, `{"model":"m","input":[{"type":"message","role":"user","content":"hi"},{"type":"compaction_trigger"}]}`, true},
		{"codex header", http.Header{"X-Openai-Subagent": {"compact"}}, `{"model":"m","input":[]}`, true},
		{"dsh header", http.Header{"X-Deepseek-Harness-Compact": {"1"}}, `{"model":"m","messages":[]}`, true},
		{"gemini cli system", nil, `{"model":"m","systemInstruction":{"parts":[{"text":"You are a specialized system component responsible for distilling chat history into a structured XML <state_snapshot>"}]},"contents":[]}`, true},
		{"normal turn", nil, `{"model":"m","system":"sys","messages":[{"role":"user","content":"fix the tests"}]}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &routing.Request{Header: tt.header, Body: []byte(tt.body)}
			if got := m.Match(req); got != tt.want {
				t.Fatalf("Match = %v, want %v", got, tt.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `GOWORK=off go test ./internal/agent -run TestCompactionRuleMatchesKnownSignals -count=1`
Expected: FAIL (undefined).

- [ ] **Step 3: Implement the matcher**

In `compaction.go`:
- A `compactionPrompts` table with the prompts from the magpie survey: Claude Code system and ask, OpenCode, Pi, Gemini CLI, Qwen Code, Minis, Kimi, Alma, Codex/magpie checkpoint, DSH.
- `compactionPattern()` joins `regexp.QuoteMeta(p)` with `|`, and adds `compaction_trigger`.
- `CompactionRule()` returns clauses joined by ` || `: `Header("x-openai-subagent", "compact")`, `Header("x-deepseek-harness-compact")`, and `BodyJSON` for `system`, `instructions`, `messages`, `input`, `systemInstruction`, `contents` with the pattern. Use backtick-quoted arguments.
- The package comment: this is the single source of truth for compaction classification, as the marker table is for subagents.

- [ ] **Step 4: Run the agent test**

Run: `GOWORK=off go test ./internal/agent -count=1`
Expected: PASS.

- [ ] **Step 5: Write the failing config test**

In `config_test.go`, change the existing `when` rejection case to use `"batch"` and expect the new message, and add a case that `when: compact` loads. Run `GOWORK=off go test ./internal/config -run TestValidate -count=1` to see it fail.

- [ ] **Step 6: Allow the value**

Add `BindingWhenCompact = "compact"`; in validation accept `""`, `BindingWhenSubagent`, `BindingWhenCompact`; update the error text and the comments on `RouteBinding.When`.

- [ ] **Step 7: Generalize the conditioned tier**

In `build.go`:
- `conditionedBinding := strings.TrimSpace(b.When) != ""`.
- In `buildBindingsHop`, compile `agent.CompactionRule()` for `BindingWhenCompact`; keep the subagent matcher shared; unknown values get no matcher.
In `bindingprobe.go`, replace `p.when == gwconfig.BindingWhenSubagent` with `p.when != ""` in `probePriorityOrder`, `hasConditioned`, `health`, and `Active` selection; update comments from "subagent" to "conditioned".

- [ ] **Step 8: Write the failing e2e test**

In `entrypoint_e2e_test.go`, add `TestEntrypointCompactBindingRoutesSummarizeRequest`: one upstream records the request body; config has `fast` and `strong` routes, entrypoint `claude-*` with `[{route: fast, when: compact}, {route: strong}]`; send a Claude Code compaction body and a normal body; assert the upstream saw `fast-model` then `strong-model`.

- [ ] **Step 9: Run the gateway tests**

Run: `GOWORK=off go test ./internal/gateway -run 'TestEntrypoint|TestBinding' -count=1`
Run: `GOWORK=off go test ./internal/config ./internal/agent -count=1`
Expected: PASS.

- [ ] **Step 10: Commit**

```bash
git add internal/agent/compaction.go internal/agent/compaction_test.go internal/config/config.go internal/config/config_test.go internal/gateway/build.go internal/gateway/bindingprobe.go internal/gateway/entrypoint_e2e_test.go docs/superpowers/plans/2026-11-27-context-compaction-cheap-wins.md
git commit -m "feat(gateway): route compaction requests with when: compact"
```

**Implementation record:**
- Date/status: 2026-11-27, complete.
- Repository + commit: cuttle; this commit (SHA recorded in the follow-up docs commit).
- Files changed: `internal/agent/compaction.go`, `internal/agent/compaction_test.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/gateway/build.go`, `internal/gateway/bindingprobe.go`, `internal/gateway/bindings_test.go`, `internal/gateway/entrypoint_e2e_test.go`.
- Tests/commands and results: `GOWORK=off go test ./internal/agent -run TestCompactionRuleMatchesKnownSignals -count=1` PASS; `GOWORK=off go test ./internal/config -run 'TestValidateUnknownWhen|TestValidateCompactWhen' -count=1` PASS; `GOWORK=off go test ./internal/gateway -run 'TestBindingOrderClassTier|TestEntrypointCompactBinding' -count=1` PASS; full gate `GOWORK=off go build ./... && go vet ./... && go test ./... -count=1` PASS.
- Review findings and fixes: the e2e test proved the matcher sees the request body through x's node prefix; no extra body-size plumbing was needed. The conditioned tier now treats every non-empty `when` the same, so compact and subagent bindings are ordered by configuration; the class helper and health `Active`/`Fallback` logic were generalized from `== subagent` to `!= ""`.
- Deferred items/limitations: classification is a prompt table and only sees x's 1 MiB body prefix, so a history larger than that can lose the tail; a client not in the table is not classified. The console does not offer the value until Task 4. Byte/token estimation is not used to validate that the cheap route has room for the summary request.

---

### Task 4: Console and documentation for `when: compact`

**Files:**
- Modify: `web/src/api/types.ts`
- Modify: `web/src/pages/Edit.tsx`
- Modify: `web/src/locales/en-US.ts`
- Test: `web/src/pages/Entrypoints.test.tsx` (or the existing binding-row test file)
- Modify: `README.md`, `AGENTS.md`

- [ ] **Step 1: Write the failing web test**

Extend the existing binding-row test that covers `when: subagent` to also reorder/delete a `when: 'compact'` row and assert the value survives; run `cd web && npm test -- --run src/pages/Entrypoints.test.tsx` and see it fail.

- [ ] **Step 2: Implement the UI**

- `types.ts`: `when?: '' | 'subagent' | 'compact'`.
- `Edit.tsx`: extend `EntrypointBindingRow`, the two `when` conversions (preserve either non-empty value), and the Select options with `{ value: 'compact', label: tr('上下文压缩') }`.
- `en-US.ts`: add `'上下文压缩': 'Context compaction'`.

- [ ] **Step 3: Run the web gate**

Run: `cd web && npm test -- --run`
Run: `cd web && npx tsc --noEmit`
Expected: PASS.

- [ ] **Step 4: Update the docs**

- `README.md`: in the binding section, document `when: compact` (the agent's own summarize call; matched by headers and body; the 1 MiB matcher prefix limit; put the compact binding first if a subagent can compact).
- `AGENTS.md`: update the routing invariants (`when` values; conditioned tier ordering; compact matcher generated from `internal/agent`; body prefix limit).

- [ ] **Step 5: Rebuild the console and run the full Go gate**

Run: `cd web && npm run build`
Run: `GOWORK=off go build ./...`
Run: `GOWORK=off go vet ./...`
Run: `GOWORK=off go test ./... -count=1`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/types.ts web/src/pages/Edit.tsx web/src/locales/en-US.ts web/src/pages/Entrypoints.test.tsx README.md AGENTS.md docs/superpowers/plans/2026-11-27-context-compaction-cheap-wins.md
git commit -m "feat(web): edit when: compact bindings"
```

**Implementation record:**
- Date/status: 2026-11-27, complete.
- Repository + commit: cuttle; this commit (SHA recorded in the follow-up docs commit).
- Files changed: `web/src/api/types.ts`, `web/src/pages/Edit.tsx`, `web/src/locales/en-US.ts`, `web/src/pages/Edit.test.tsx`, `web/src/pages/Entrypoints.test.tsx`, `README.md`, `AGENTS.md`.
- Tests/commands and results: `npm test -- --run` PASS (51 files, 509 tests); `npx tsc --noEmit` clean; `npm run build` PASS; `GOWORK=off go build ./... && go vet ./... && go test ./... -count=1` PASS.
- Review findings and fixes: both row conversions now preserve either non-empty class instead of only `subagent`; the select offers both. The health payload's `when` type is the same union.
- Deferred items/limitations: no browser visual check and no jsdom click on the new option (the antd Select is not driven in tests); coverage is the row helper, the reorder/delete test and TypeScript. A compact binding whose route has a smaller window than the compaction request is not rejected at save time.
