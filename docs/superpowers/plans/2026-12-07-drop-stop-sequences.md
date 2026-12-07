# Drop stop sequences for Responses-only upstreams

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Stop `oc-go-free` (and any node whose model the upstream serves only through the Responses API) from returning `400 stop: Responses does not support stop sequences`.

**Root cause (verified against production, 2026-12-07):**
- Production `oc-go-free` (`n_zcyfy5lhpq`) is provider `opencode-go` (`p_tjk7i2rga4`), model `subq-savant-1.4-free`, pinned `api: chat`.
- opencode's Go/zen catalogs mark that model `"api":{"responses":...}, "recommended_api":"responses"`: the `/inference/go/openai/v1/chat/completions` endpoint is a chat→Responses shim, and it rejects `stop`.
- Claude Code (`claude-cli/2.1.310`, inbound `/v1/messages`) sends `stop_sequences:["</severity>"]` on its `max_tokens:64` side-channel request. `ConvertAnthropicToChat` turns that into `stop:["</severity>"]` (`convert/anthropic_to_openai.go:250`), the shim rejects the whole request, and the client sees a 400. Two production rows at 07:43:45Z/07:43:52Z carry exactly that body (`request_captures.request_rewritten` = `{"max_tokens":64,"messages":[...],"model":"subq-savant-1.4-free","stop":["</severity>"]}`).
- Reproduced independently with the provider key plus `x-opencode-session`: same body without `stop` → 200; with `stop` → the 400. `deepseek-v4.1-flash`, `claude-haiku-5-5` and `iceman-contributor-free` accept `stop` (native, not Responses-backed); `gpt-6-luna` rejects it like `subq-savant-1.4-free`.

**Architecture:** At hop-build time cuttle already reads each provider's catalog for the target model's `Output`/`Context`/`Efforts` (`internal/gateway/catalog_limits.go`). Add one more catalog fact — the model is served only through the Responses wire API — carry it on `upstreamTarget`, and pass it to `rewriter.Options`. On request-direction bodies the rewriter deletes `stop` (chat) / `stop_sequences` (anthropic) with a debug log. Nothing else in routing changes: chat-inbound clients keep using the chat shim, Anthropic-inbound clients keep the working conversion, and only the unsupported field disappears.

**Tech Stack:** Go 1.27, published module tags (`GOWORK=off`), `llm-api-converter` engine, x hop group, `encoding/json`.

**Spec:** this plan (bug fix; no separate spec).

**Post-rebase adjustment (2026-12-07):** upstream `origin/main` moved to `b7b6cec3`
(admin/auth hardening, CI workflow, README rewritten into `README.md` + `README_ZH.md`
+ `docs/reference.md`). The branch was rebased onto it, and the user-facing note moved
from `README.md` into `docs/reference.md` (new "Stop sequences" section after "Reasoning
effort"). Commit SHAs quoted in the task records below are the pre-rebase ones; after the
rebase they are `8c99ba9b` (Task 1), `cbf45456` (Task 1 record), `a0623cea` (Task 2),
`427241d1` (Task 2 record), `d9461358` (Task 3), `0df166cf` (Task 3 record) and
`223703cf` (Task 4). The full Go gate was re-run on the rebased branch: build, vet and
every package test pass.

## Global Constraints

- No config schema change and no production config edit: the fix must work with the existing `api: chat` pin on a Responses-only model. `internal/config` keeps `yaml.KnownFields(true)`.
- No changes in sibling repositories, no local `replace`, no `go.mod` bump, no converter release: the drop lives in cuttle's rewriter, not in `llm-api-converter`.
- Drop only what the upstream cannot honor: `stop` (chat), `stop_sequences` (anthropic). Never touch `temperature`/`top_p`/`seed`/`response_format` — they are accepted by the shim.
- `count_tokens` requests and every response-direction body stay byte-identical.
- A catalog that is unavailable, or a model with unknown API metadata, must keep today's behavior (no drop) and must not fail the build.
- Keep the x hop group and selector machinery; do not add a cuttle dispatcher.
- Code, comments, docs and commit messages in English.
- Run all Go commands with `GOWORK=off` inside the `cuttle` worktree. `internal/admin/dist` is git-ignored and required by `go:embed`: copy it from the main checkout (`cp -a ../internal/admin/dist internal/admin/dist`) before running gateway tests.
- Commit after each completed task; never push. Fill that task's Implementation record in this plan in the same commit.

## Review Focus

- Catalog parsing never mislabels a native model: `chat-completions` or `messages` next to `responses` → no drop (Task 1 tests).
- Absent/malformed `api` metadata → no drop, no error (Task 1 tests).
- Catalog fetch failure keeps the build green and the body unchanged (Task 2 test).
- The rewriter drops only on request bodies with the matching protocol, and only when the flag is set (Task 3 tests).
- End-to-end: an upstream that 400s on a `stop` field must see a 200 after the fix, with the field removed and the rest of the body intact (Task 4 test).

---

### Task 1: Read the Responses-only signal from the provider catalog

**Files:**
- Modify: `cuttle/internal/provider/provider.go` (`Model` struct)
- Modify: `cuttle/internal/provider/models.go` (`openAIModelJSON`, `toItem`, `Models`)
- Test: `cuttle/internal/provider/models_test.go`

**Interfaces:**
- Produces: `provider.Model.ResponsesOnly bool` (`json:"responsesOnly,omitempty"`).
- Produces: `openAIModelJSON.API map[string]json.RawMessage` + `openAIModelJSON.RecommendedAPI string` (raw catalog fields; only the `api` keys are used).
- Produces: `modelItem.ResponsesOnly bool` and `func responsesOnlyAPI(apiKeys map[string]json.RawMessage) bool`.

Signal rule: the catalog lists `responses` and lists neither `chat-completions` nor `messages`.

- [x] **Step 1: Write the failing catalog test**

Add to `internal/provider/models_test.go` a table test that serves an opencode-shaped catalog and asserts `Model.ResponsesOnly`:

```go
func TestModelsResponsesOnlyFromCatalogAPI(t *testing.T) {
	// data: [{"id":"subq-savant-1.4-free","api":{"responses":{"base_url":"u"}},"recommended_api":"responses"},
	//        {"id":"deepseek-v4.1-flash","api":{"chat-completions":{}},"recommended_api":"chat-completions"},
	//        {"id":"glm-5.3","api":{"chat-completions":{},"messages":{}}},
	//        {"id":"responses-and-chat","api":{"responses":{},"chat-completions":{}}},
	//        {"id":"no-api-metadata"}]
	// want: true, false, false, false, false
}
```

- [x] **Step 2: Run it red**

`GOWORK=off go test ./internal/provider -run TestModelsResponsesOnlyFromCatalogAPI -count=1` → build/assert failure.

- [x] **Step 3: Parse and derive**

Add the raw fields to `openAIModelJSON`, derive `modelItem.ResponsesOnly` in `toItem`, copy it into `provider.Model` in `baseProvider.Models`, and document the field on the struct.

- [x] **Step 4: Run the package gate**

`GOWORK=off go test ./internal/provider -count=1`, `gofmt -l` on changed files, `GOWORK=off go vet ./internal/provider`.

**Implementation record — Task 1**

- Date/status: 2026-12-07, DONE. Catalog parsing, `Model.ResponsesOnly`, both new tests and the package gate pass.
- Repository/commit: `cuttle` worktree `/root/code/go-gost/cuttle/.worktrees/fix-drop-stop` (branch `fix/drop-stop-sequences`), implementation commit `44cbd7ae` (`feat(provider): read the Responses-only wire API declaration from catalogs`); this plan was added in the following docs commit.
- Files changed: `internal/provider/provider.go` (`Model.ResponsesOnly`, documented); `internal/provider/models.go` (`openAIModelJSON.API`/`RecommendedAPI`, lenient `openAIModelAPIKeys` unmarshaller, `responsesOnlyAPI`, `modelItem.ResponsesOnly`, `toItem` derivation, `Models` copy, `mergeModelMetadata` OR-merge); `internal/provider/models_test.go` (`TestModelsResponsesOnlyFromCatalogAPI`, `TestModelsResponsesOnlyLenient`); this plan.
- Tests/commands and results:
  - RED: `GOWORK=off go test ./internal/provider -run TestModelsResponsesOnly -count=1` → build failure, `m.ResponsesOnly undefined (type Model has no field or method ResponsesOnly)`.
  - GREEN: same command → PASS (2 tests).
  - Package gate: `GOWORK=off go test ./internal/provider -count=1` → `ok`; `gofmt -l internal/provider/` → no output; `GOWORK=off go vet ./internal/provider` → no output.
- Review findings and fixes: a single malformed `api` value (a string, `null`, an array) would otherwise fail the whole catalog decode because `openAIModelJSON` is decoded as part of one payload; added the lenient `openAIModelAPIKeys.UnmarshalJSON`, covered by `TestModelsResponsesOnlyLenient`. Also chose the merge across listing endpoints to OR the flag (the second listing is the same catalog through another base URL and normally carries no `api` metadata).
- Deferred items/limitations: the field is only ever set from a catalog that declares `api`; providers whose catalogs report nothing keep today's behavior (no drop). Redundant `recommended_api` is parsed but not used as a signal on its own. No config, sibling repository, `go.mod` or `replace` changes.

---

### Task 2: Carry the signal to the compiled node target

**Files:**
- Modify: `cuttle/internal/gateway/catalog_limits.go`
- Modify: `cuttle/internal/gateway/upstream.go`
- Modify: `cuttle/internal/gateway/build.go` (pass-through only)
- Test: `cuttle/internal/gateway/catalog_limits_test.go`, `cuttle/internal/gateway/upstream_target_test.go`

**Interfaces:**
- Produces: `catalogModel.ResponsesOnly bool` (populated from `provider.Model.ResponsesOnly`; the "no metadata" skip filter must include it, and `cloneCatalogModel` must copy it).
- Produces: `upstreamTarget.responsesOnly bool`.

- [x] **Step 1: Write failing tests** — one that `fetchCatalogInfo` keeps a model whose only metadata is `responsesOnly`, and one that `compileNodeTargets` stores the flag on the default target and on protocol variants.
- [x] **Step 2: Run them red.**
- [x] **Step 3: Plumb the field** through `fetchCatalogRequest`, `cloneCatalogModel`, `compileNodeTargets`/`compileTarget` and any other `compileTarget` caller.
- [x] **Step 4: Run the `internal/gateway` package gate.**

**Implementation record — Task 2**

- Date/status: 2026-12-07, DONE. `catalogModel.ResponsesOnly` survives the metadata filter and reaches `upstreamTarget.responsesOnly`; focused tests and the `internal/gateway` package gate pass.
- Repository/commit: `cuttle` worktree `/root/code/go-gost/cuttle/.worktrees/fix-drop-stop` (branch `fix/drop-stop-sequences`), implementation commit `1a8a7ecd` (`feat(gateway): carry the Responses-only catalog fact to compiled targets`); this record lands in the following docs commit.
- Files changed: `internal/gateway/catalog_limits.go` (`catalogModel.ResponsesOnly` documented, populated in `fetchCatalogRequest`, included in the "no metadata" skip filter); `internal/gateway/upstream.go` (`upstreamTarget.responsesOnly`, `compileTarget` now takes `catalogModel` instead of three positional metadata arguments and fills every catalog field from it); `internal/gateway/catalog_limits_test.go` (`TestFetchCatalogInfoKeepsResponsesOnlyModel`); `internal/gateway/upstream_target_test.go` (`TestCompileNodeTargetsCarriesResponsesOnly`); this plan.
- Tests/commands and results:
  - RED: `GOWORK=off go test ./internal/gateway -run 'TestFetchCatalogInfoKeepsResponsesOnlyModel|TestCompileNodeTargetsCarriesResponsesOnly' -count=1` → build failure, `catalogModel has no field or method ResponsesOnly`, `unknown field ResponsesOnly`, `upstreamTarget has no field or method responsesOnly`.
  - GREEN: same command → PASS.
  - Package gate: `GOWORK=off go build ./...` and `GOWORK=off go test ./internal/gateway -count=1` → `ok`, 12.1 s; `gofmt -l internal/gateway/` → no output; `GOWORK=off go vet ./internal/gateway` → no output.
- Review findings and fixes: `cloneCatalogModel` copies the bool through the struct assignment, so no extra clone code was needed; `build.go` needed no change because `compileNodeTargets` already receives the compiled `catalogInfo`, and the narrower `compileTarget` signature removed the risk of passing the metadata fields out of order.
- Deferred items/limitations: the flag is carried but nothing consumes it yet (Task 3 wires the rewriter). `responsesOnly` is copied to every protocol variant, including the Responses variant where it has no effect. No config, sibling repository, `go.mod` or `replace` changes.

---

### Task 3: Drop the unsupported field in the rewriter

**Files:**
- Create: `cuttle/internal/rewriter/stop_sequences.go`
- Modify: `cuttle/internal/rewriter/rewriter.go` (`Options`, request path)
- Modify: `cuttle/internal/gateway/build.go` (`registerRewriter` wiring)
- Test: `cuttle/internal/rewriter/stop_sequences_test.go`

**Interfaces:**
- Produces: `rewriter.Options.DropStopSequences bool`.
- Produces: `func dropStopSequences(body []byte, protocol string) ([]byte, bool)` — deletes `stop` for `chat`, `stop_sequences` for `anthropic`, returns the body unchanged for any other protocol, invalid JSON, or when the field is absent.

- [x] **Step 1: Write failing unit tests** for the helper (chat/anthropic drop, gemini/responses untouched, absent field untouched, invalid JSON untouched) and one Rewrite-level test proving the flag drops the field on a request body while leaving it on a flagged-off rewriter.
- [x] **Step 2: Run them red.**
- [x] **Step 3: Implement the helper and wire the flag in `Rewrite`** after the max-tokens clamp, request direction only, skipping `count_tokens`; log at debug with `sid`/`route`/`node`/`field`.
- [x] **Step 4: Wire `registerRewriter`** from `target.responsesOnly` and run the `internal/rewriter` + `internal/gateway` gates.

**Implementation record — Task 3**

- Date/status: 2026-12-07, DONE. The helper, the `Options.DropStopSequences` flag, the `Rewrite` step and the `registerRewriter` wiring all land; rewriter and gateway gates pass.
- Repository/commit: `cuttle` worktree `/root/code/go-gost/cuttle/.worktrees/fix-drop-stop` (branch `fix/drop-stop-sequences`), implementation commit `8e564ce8` (`fix(rewriter): drop stop sequences for Responses-only models`); this record lands in the following docs commit.
- Files changed: created `internal/rewriter/stop_sequences.go` (`stopField`, `dropStopSequences`); created `internal/rewriter/stop_sequences_test.go` (10 helper subtests, 6 Rewrite-level subtests); `internal/rewriter/rewriter.go` (`Options.DropStopSequences` documented, request-direction step after the max-tokens clamp, debug log carrying `sid`/`route`/`node`/`provider`/`protocol`/`uri`/`field`); `internal/gateway/build.go` (`DropStopSequences: target.responsesOnly`); this plan.
- Tests/commands and results:
  - RED: `GOWORK=off go test ./internal/rewriter -run 'TestDropStopSequences|TestRewriteDropsStopSequences' -count=1` → build failure, `undefined: dropStopSequences` and `unknown field DropStopSequences in struct literal of type Options`.
  - GREEN: same command → PASS (all helper and Rewrite subtests).
  - Package gates: `GOWORK=off go test ./internal/rewriter ./internal/gateway -count=1` → `ok` / `ok` (12.2 s); `gofmt -l internal/rewriter internal/gateway` → no output after formatting; `GOWORK=off go vet ./internal/rewriter ./internal/gateway` → no output.
- Review findings and fixes: the first Rewrite test passed for the wrong reason. `engine.Options.ResolveModel` returns the converter's protocol name, and `provider.Chat` must be mapped to `openai` exactly as `engineProtocol` does; passing `chat` made the engine fall back to an Anthropic conversion, so `stop` disappeared by conversion rather than by the new drop. Fixed by adding an explicit `engineProtocol` per case and by adding a *flag-off* case that asserts the converted body still carries `stop` — that case is what proves the drop, not the conversion.
- Deferred items/limitations: the drop is unconditional per node (it does not inspect the response), so a model that gains a native chat endpoint keeps dropping until its catalog entry changes. Only `stop`/`stop_sequences` are dropped; `n > 1` and `logprobs` are also rejected by the shim but cuttle never synthesizes them (noted for Task 4's README text). No stats field records the drop; it is visible at `log.level: debug` only. No config, sibling repository, `go.mod` or `replace` changes.

---

### Task 4: Prove the production failure is gone end to end

**Files:**
- Test: `cuttle/internal/gateway/stop_sequences_e2e_test.go`
- Modify: `cuttle/README.md` (one short quirks note)

**Interfaces:** no production code change expected; this task exposes the real upstream behavior in a test.

- [x] **Step 1: Write the e2e test** — an `httptest` provider whose `/models` returns the opencode-shaped entry (`api: {"responses": ...}`), whose `/chat/completions` returns `400 {"error":{"type":"invalid_request_error","message":"stop: Responses does not support stop sequences"}}` when the body carries a `stop` field and 200 otherwise; gateway config pins `api: chat`; an Anthropic `/v1/messages` request with `stop_sequences:["</severity>"]` must end 200, and the recorded upstream request must have no `stop` but keep `max_tokens`/`messages`.
- [x] **Step 2: Run it green** (it fails on the parent commit for the right reason — verify with `git stash`/parent checkout if the test compiles without the fix).
- [x] **Step 3: README note** — document that cuttle drops `stop`/`stop_sequences` for models whose catalog lists only the Responses API, and why.
- [x] **Step 4: Full gate** — `GOWORK=off go build ./...`, `go vet ./...`, `go test ./... -count=1`, plus the web gate only if `web/` changed (it must not).

**Implementation record — Task 4**

- Date/status: 2026-12-07, DONE. The end-to-end test reproduces the production failure on the pre-fix build, passes with the fix, and a real request against `opencode.ai` now returns 200.
- Repository/commit: `cuttle` worktree `/root/code/go-gost/cuttle/.worktrees/fix-drop-stop` (branch `fix/drop-stop-sequences`); this task's commit carries the test, the README section and this record.
- Files changed: created `internal/gateway/stop_sequences_e2e_test.go` (fake opencode upstream that rejects `stop`, two nodes — a Responses-only model and a native chat model — one route each, Anthropic requests through the real gateway); `docs/reference.md` (new "Stop sequences" section after "Reasoning effort"; originally drafted against the old `README.md`); this plan.
- Tests/commands and results:
  - RED (proves the test detects the bug): `git checkout 8e564ce8~1 -- internal/gateway/build.go` then `GOWORK=off go test ./internal/gateway -run TestGatewayDropsStopSequencesOnlyForResponsesOnlyModels -count=1` → FAIL, `responses-only status = 400: {"type":"error","error":{"type":"invalid_request_error","message":"stop: Responses does not support stop sequences"}}`; the file was restored afterwards.
  - GREEN: same test with the fix → PASS (0.31 s), including the negative control (the native model keeps `stop` and still gets the upstream 400).
  - Full Go gate with the fix: `GOWORK=off go build ./...`, `GOWORK=off go vet ./...`, `GOWORK=off go test ./... -count=1` → all packages `ok` (gateway 19.7 s, admin 21.1 s, stats 30.6 s); `gofmt -l internal/` → no output. No `web/` file changed, so the web gate was not run.
  - Real upstream: built `/tmp/opencode/cuttle-fix`, ran it with a `/tmp` config (provider `opencode-go`, node model `subq-savant-1.4-free`, `api: chat`, entrypoint `claude-sonnet*`), posted the Claude Code shape `{"model":"claude-sonnet-5","max_tokens":64,"stop_sequences":["</severity>"],...}` to `/v1/messages` → `status=200`, Anthropic message returned, and the debug log shows `drop stop: the target model is served through the Responses API` with `protocol=chat`, `uri=/v1/messages`.
- Review findings and fixes: the first e2e draft relied on `testUpstream`, which intercepts `GET …/models` and returns an empty catalog, so the Responses-only flag would never have been set; the test builds its own `httptest.Server` instead. The negative-control half (native model keeps the field) was added because the positive half alone would also pass if the field never reached the upstream for an unrelated reason.
- Deferred items/limitations: production still runs the old image; shipping needs a push to `main`, CI and `rollout restart`, which is not done here. The drop covers `stop`/`stop_sequences` only. Nothing verifies the field is dropped for a *streaming* Anthropic request (the request body is shaped before the stream starts, so the same code path applies, but it is not covered by a test).

---

## Deployment record

- Date: 2026-12-07. Status: **live in production**.
- Repository/commit: `cuttle` main `2c814f32` (fast-forward from `fix/drop-stop-sequences` after rebasing onto `b7b6cec3`), pushed to `origin/main`.
- CI: run `47778060083` (ci: Go + web) success, run `47778060310` (docker: build and push) success. Image `ghcr.io/ginuerzh/cuttle:latest`, `/api/health` version `main-2c814f3`, commit `2c814f32`, builtAt `2026-12-07T08:11:38Z`.
- Rollout: `kubectl --context pi -n llm rollout restart deploy/llm-gw`, new pod `llm-gw-6b44759c8c-cbn5l`, rollout completed.
- Live verification: `POST /v1/messages` through the production gateway with `model=claude-haiku-4-5`, `max_tokens=64` and `stop_sequences:["</severity>"]` (the exact failing request class, entrypoint `claude-haiku` → route `free` → node `oc-go-free` → `subq-savant-1.4-free`) returned `200` with the model's reply. The previous code failed this request with `400 stop: Responses does not support stop sequences`. Production logs show the upstream call to `opencode.ai` and no `response contains error` line for it.
- Cleanup: worktree `.worktrees/fix-drop-stop` removed, branch `fix/drop-stop-sequences` deleted.
- Notes: production `log.level` is `info`, so the `drop stop ...` debug line does not appear there; absence of the 400 is the observable signal. Free-tier quota: one 7-token request was spent on the verification.
