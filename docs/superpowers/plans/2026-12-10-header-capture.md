# Per-Request Header Capture Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store a header snapshot for every recorded request, with both the pre- and post-rewrite sides, selected by a `capture.mode` ladder whose rungs differ only in which bodies are stored.

**Architecture:** `stats.capture.mode` becomes `off < header < errors < sample`; from `header` upward every recorded request gets a `request_captures` row, and only the bodies vary. The snapshot is synthesized in `stats.Recorder.Record` — not in the capture session, which only exists for node-routed requests and is bounded by `maxSessions`. The header set is every header by default and narrows to `capture.headerNames` when that list is non-empty, clipped by a 16 KiB per-row budget.

**Tech Stack:** Go 1.27 (stdlib only, no new deps), SQLite via the existing store, React 18 + Ant Design 5 + Vitest for the console.

**Spec:** `docs/superpowers/specs/2026-12-10-header-capture-design.md`

## Global Constraints

- Every Go command runs with `GOWORK=off` from `/root/code/go-gost/cuttle`: `GOWORK=off go build ./...`, `GOWORK=off go vet ./...`, `GOWORK=off go test ./<pkg> -count=1`.
- Web gate before any Go build that embeds the console: `cd web && npx tsc --noEmit && npm test && npm run build`.
- No sibling-repository edits (`../x`, `../core`, `../llm-api-converter`) and no `go.mod` change.
- Code, comments, docs and commit messages are English. UI source strings are Chinese and every one needs an `en-US.ts` entry.
- Never weaken an existing assertion. `internal/stats/recorder_test.go:386-393` (credentials absent) is **inverted deliberately** in Task 3; say so in that commit message.
- Every commit leaves `GOWORK=off go build ./... && go test ./...` green. Tasks are ordered for that reason; do not reorder them.
- Commit after each task, including its Implementation record. Never push.

## Review Focus

Each line is a condition the spec implies but does not spell out, and each has a test assigned to the task that owns the code.

1. A recorded row whose `ro.HTTP` is nil (dial failure before an HTTP object, non-HTTP protocol) — must not panic and must not write an all-empty capture row. *(Task 5)*
2. A client sending a 1 MiB header block — the snapshot must clip at the budget, stay deterministic, and keep the row within it. *(Tasks 3, 5)*
3. Multi-value headers such as `set-cookie` with embedded commas — joined in received order, never dropped or reordered. *(Task 3)*
4. An admin `PUT /api/stats/capture` that omits `headerNames` (older console bundle) — must keep the stored list instead of silently widening to every header. *(Task 1)*
5. An unrouted 502 (draft entrypoint, no node, `Manager.Start` never called) — must still get a snapshot. *(Task 5)*

---

### Task 1: `header` mode and `headerNames` in config, with tri-state admin save

**Files:**
- Modify: `internal/config/config.go` (`Capture` struct `:102-107`, `applyDefaults` `:616-628`, `Validate` `:1055-1068`)
- Modify: `internal/admin/handlers_capture.go:63-77`
- Test: `internal/config/config_test.go`, `internal/admin/server_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `config.Capture` gains `HeaderNames *[]string` with `yaml:"headerNames" json:"headerNames,omitempty"`. Nil means "no narrowing" (every header); a non-nil empty slice also means every header; a non-empty slice is the exact set.
  - Valid `capture.mode` values: `off`, `header`, `errors`, `sample`.
  - Unexported `normalizeHeaderNames(in []string) []string` — trim, lower-case, drop empties, dedupe keeping first order.
  - Unexported `validHeaderName(name string) bool` — RFC 7230 token characters minus `$`, so a literal `$` can never be mistaken for env expansion later.

- [ ] **Step 1: Write the failing config test**

`TestCaptureHeaderModeAndNames` in `internal/config/config_test.go`:
- mode `header` parses and survives `applyDefaults` unchanged;
- mode `bogus` errors with a message containing `stats.capture.mode`;
- `headerNames: [" X-Corp-Trace ", "x-corp-trace", "Accept"]` normalizes to `["x-corp-trace", "accept"]`;
- `headerNames: ["bad name"]`, `[""]`, `["a", ""]`, `["a$b"]` and a name containing `\x00` each error with a message naming `stats.capture.headerNames`;
- absent `headerNames` leaves the field nil.

- [ ] **Step 2: Run it and watch it fail**

Run: `GOWORK=off go test ./internal/config -run TestCaptureHeaderModeAndNames -count=1`
Expected: FAIL — `header` is rejected by the existing mode switch.

- [ ] **Step 3: Implement the field, normalization and validation**

Add the field; validate every raw entry with `validHeaderName` (blank after trim, `$`, control characters and non-token characters all error, wherever the entry appears) and only then normalize with `normalizeHeaderNames` (trim, lower-case, dedupe keeping first order); add `"header"` to the mode switch and change its message to `stats.capture.mode must be off, header, errors or sample`.

- [ ] **Step 4: Run it and watch it pass**

Run: `GOWORK=off go test ./internal/config -run TestCaptureHeaderModeAndNames -count=1`
Expected: PASS.

- [ ] **Step 5: Write the failing admin tri-state test**

Extend the `PUT /api/stats/capture` test in `internal/admin/server_test.go`: store `headerNames: ["x-a"]`; PUT `{"mode":"header","sampleRate":0.01,"maxBytes":65536,"retain":"24h"}` (no `headerNames`) and read the config back — still `["x-a"]`; PUT with `"headerNames": []` and expect nil or empty (every header); PUT with `["x-b"]` and expect exactly that.

- [ ] **Step 6: Run it and watch it fail**

Run: `GOWORK=off go test ./internal/admin -run TestPutStatsCapture -count=1`
Expected: FAIL — the handler replaces the whole struct, so the first PUT clears the list.

- [ ] **Step 7: Preserve stored names on an absent field**

In `handlePutStatsCapture`'s `mutate` closure, copy the stored `HeaderNames` into `in` when `in.HeaderNames == nil`. Keep `[]` as a real explicit value.

- [ ] **Step 8: Run it and watch it pass**

Run: `GOWORK=off go test ./internal/config ./internal/admin -count=1`
Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/config internal/admin
git commit -m "feat(config): add header capture mode and header name list"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, b0ae0604.
- Files actually changed: `internal/config/config.go` (`Capture.HeaderNames *[]string`, `validHeaderName`, `normalizeHeaderNames`, `header` mode with raw-entry validation then normalization in `Validate`), `internal/admin/handlers_capture.go` (preserve stored `HeaderNames` when the PUT field is absent), `internal/config/config_test.go` (`TestCaptureHeaderModeAndNames`), `internal/admin/server_test.go` (tri-state steps in `TestPutStatsCapture`), and this plan record.
- Tests/commands and results: RED `GOWORK=off go test ./internal/config -run TestCaptureHeaderModeAndNames -count=1` → build failed (`HeaderNames undefined`); GREEN same → ok. RED `GOWORK=off go test ./internal/admin -run TestPutStatsCapture -count=1` → FAIL (`headerNames after {"mode":"header",...} = <nil>, want [x-a]`); GREEN same → ok. Gate `GOWORK=off go test ./internal/config ./internal/admin -count=1` → both ok; `GOWORK=off go build ./...` → ok.
- Review findings and fixes: none yet (controller review pending). Self-review note: normalization runs inside `Validate` after raw validation, because `Load` and the admin path both run `applyDefaults` before `Validate` — normalizing in `applyDefaults` would drop blank entries before they could be rejected.
- Deferred items/limitations: none. Nothing reads `HeaderNames` yet (Tasks 2 and 5 wire it through).

---

### Task 2: header policy on the capture manager, and the retention warning

**Files:**
- Modify: `internal/capture/capture.go` (`Policy` `:44-51`, `SetPolicy` `:121-128`)
- Modify: `internal/gateway/gateway.go:354-365` (`capturePolicy`) and `:421-424` (apply)
- Test: `internal/capture/capture_test.go`, `internal/gateway/gateway_test.go`

**Interfaces:**
- Consumes: `config.Capture.HeaderNames` from Task 1.
- Produces:
  - `capture.Policy` gains `HeaderNames []string`.
  - `func (m *Manager) HeadersEnabled() bool` — true for `header`, `errors` and `sample`; false for `off` and empty.
  - `func (m *Manager) HeaderNames() []string` — a copy; nil when unnarrowed.
  - `func captureRetainWarning(captureRetain, retainRequests time.Duration) string` in package gateway — "" when `captureRetain <= retainRequests` or `retainRequests` is zero, otherwise a message naming both durations.

- [ ] **Step 1: Write the failing tests**

`TestHeadersEnabledFollowsMode`: `off`/"" → false; `header`, `errors`, `sample` and their upper-case/space-padded forms → true.
`TestHeaderNamesReturnsCopy`: set `["x-a"]`, mutate the returned slice, assert a second call still returns `["x-a"]`.
`TestCaptureRetainWarning`: `24h` vs `168h` → ""; `200h` vs `168h` → non-empty containing both durations; `200h` vs `0` → "".

- [ ] **Step 2: Run them and watch them fail**

Run: `GOWORK=off go test ./internal/capture -run 'TestHeadersEnabled|TestHeaderNames' -count=1`
Expected: FAIL — methods undefined.

- [ ] **Step 3: Implement the accessors, the plumbing and the warning**

`HeadersEnabled` reads `m.policy.Mode` under the existing mutex with the same lower/trim treatment `Start` uses. `SetPolicy` stores a copy of `HeaderNames`. `capturePolicy` passes the names through (dereference the pointer; nil stays nil). In the apply path, log `captureRetainWarning(...)` at warn level when non-empty.

- [ ] **Step 4: Run and watch them pass**

Run: `GOWORK=off go test ./internal/capture ./internal/gateway -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/capture internal/gateway
git commit -m "feat(capture): expose header policy and warn on capture retention"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, b830f3f1.
- Files actually changed: `internal/capture/capture.go` (`Policy.HeaderNames`, copy-on-store in `NewManager`/`SetPolicy`, `HeadersEnabled`, `HeaderNames`), `internal/capture/capture_test.go` (`TestHeadersEnabledFollowsMode`, `TestHeaderNamesReturnsCopy`), `internal/gateway/gateway.go` (`capturePolicy` passes `HeaderNames` through, `captureRetainWarning`, warn in the apply path), `internal/gateway/gateway_test.go` (`TestCaptureRetainWarning`, `TestCapturePolicyPassesHeaderNames`), and this plan record.
- Tests/commands and results: RED `GOWORK=off go test ./internal/capture -run 'TestHeadersEnabled|TestHeaderNames' -count=1` → build failed (methods/field undefined); RED `GOWORK=off go test ./internal/gateway -run 'TestCaptureRetainWarning|TestCapturePolicyPassesHeaderNames' -count=1` → build failed (warning/field undefined). GREEN `GOWORK=off go test ./internal/capture ./internal/gateway -count=1` → both ok; `GOWORK=off go build ./...` → ok; `GOWORK=off go vet ./internal/capture/... ./internal/gateway/...` → ok.
- Review findings and fixes: none yet (controller review pending). Self-review note: copying in `NewManager` as well as `SetPolicy` keeps the same no-alias invariant for a freshly constructed manager.
- Deferred items/limitations: nothing consumes `HeadersEnabled`/`HeaderNames` yet (Task 5 wires them into the recorder); behaviour is unchanged apart from the new retention warning on apply.

---

### Task 3: collect every header, bounded, and flip the credential assertions

**Files:**
- Rewrite: `internal/stats/headers.go`
- Modify: `internal/stats/recorder.go:87` (attempt rows) and `:204-205` (capture headers) — pass `nil` names for now
- Test: `internal/stats/headers_test.go` (new), `internal/stats/recorder_test.go:386-393`

**Interfaces:**
- Consumes: nothing.
- Produces:
  - `const maxHeaderSnapshotBytes = 16 << 10`.
  - `type headerBudget struct { left int; truncated bool }`, `func newHeaderBudget() *headerBudget`, `func (b *headerBudget) capture(h http.Header, names []string) map[string]string`.
  - `func captureHeaders(h http.Header, names []string) map[string]string` — one fresh budget, for callers that do not share one.
  - The old `headerExact`, `headerPrefixes` and `allowedHeader` are deleted; `names == nil` or empty means every header.

- [ ] **Step 1: Write the failing collector tests**

`internal/stats/headers_test.go`, table-driven:
- nil or empty header map → nil;
- `names == nil` → every header, keys lower-cased, values joined with `", "`;
- `names == []string{"accept"}` → only `accept`;
- `set-cookie: ["a=1, x", "b=2"]` → one key, value `a=1, x, b=2`, order preserved;
- a header map whose charged size (`len(name)+len(value)+4` per pair) sums past `maxHeaderSnapshotBytes` keeps whole pairs until the budget is exhausted, sets `truncated`, keeps the charged sum within the budget, and yields the same key set on a second run over the same input;
- a listed name absent from the map is simply absent.

- [ ] **Step 2: Run and watch them fail**

Run: `GOWORK=off go test ./internal/stats -run TestCaptureHeaders -count=1`
Expected: FAIL — `captureHeaders` takes one argument.

- [ ] **Step 3: Implement the collector and update the two call sites**

Copy in sorted name order so the clip is deterministic; charge `len(name)+len(value)+4` per pair against `left`; mark `truncated` and stop when the next pair would exceed it. Return nil when nothing was copied. Pass `nil` from `recorder.go` for now: the policy wiring is Task 5's job.

- [ ] **Step 4: Run and watch them pass**

Run: `GOWORK=off go test ./internal/stats -run TestCaptureHeaders -count=1`
Expected: PASS.

- [ ] **Step 5: Invert the credential assertions**

In `recorder_test.go:386-393`, the capture now stores `authorization` and `set-cookie` because nothing is filtered. Replace those two "must not contain" assertions with assertions that they **are** present with the expected values, and add a comment that the inverted expectation is the intended behavior of this change.

- [ ] **Step 6: Run the package and the full gate**

Run: `GOWORK=off go test ./internal/stats -count=1 && GOWORK=off go build ./... && GOWORK=off go test ./... -count=1`
Expected: PASS. Any other test that pinned the old allowlist is updated here too; name each one in the commit message so the behavior change stays auditable.

- [ ] **Step 7: Commit**

```bash
git add internal/stats
git commit -m "feat(stats): store every header instead of an allowlist

Inverts the assertions that authorization and set-cookie never reach a
capture. Storing them is now the intended default: the header under
investigation during an auth failure is usually the credential itself, and
the operator owns the database.
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, 2b0ff34a, plus a separate fix commit 82a5cc7d (the fix is recorded separately from the task commit).
- Files actually changed: `internal/stats/headers.go` (rewritten: `maxHeaderSnapshotBytes = 16 << 10`, `headerBudget{left, truncated}` with `newHeaderBudget` and `capture(h, names)`, `captureHeaders(h, names)` over one fresh budget; `headerExact`/`headerPrefixes`/`allowedHeader` deleted; sorted-name copy charging `len(name)+len(value)+4`, stopping at the first pair that would exceed the budget), `internal/stats/recorder.go` (three call sites pass `nil` names: attempt response headers and capture request/response headers), `internal/stats/headers_test.go` (replaced `TestCaptureHeadersAllowlist` and `TestCaptureHeadersEmpty` with table-driven `TestCaptureHeaders`, `TestCaptureHeadersBudgetClipsOversizeDeterministically`, `TestCaptureHeadersEmptyValueSlice`), `internal/stats/recorder_test.go` (`TestRecorderCaptureErrorMode`: authorization/set-cookie assertions inverted deliberately), and this plan record.
- Tests/commands and results: RED `GOWORK=off go test ./internal/stats -run TestCaptureHeaders -count=1` → build failed (`too many arguments in call to captureHeaders`, `undefined: maxHeaderSnapshotBytes`/`newHeaderBudget`). GREEN same → PASS (all subtests plus budget and empty-value tests). GREEN `GOWORK=off go test ./internal/stats -run 'TestCaptureHeaders|TestRecorderCaptureErrorMode' -count=1 -v` → PASS; `GOWORK=off go vet ./internal/stats/` → ok. Full gate `GOWORK=off go test ./internal/stats -count=1 && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → all packages PASS.
- Review findings and fixes: 2026-12-10 review fix (see git log for the fix commit). Important: `capture` gated filtering on `len(allowed) > 0` after dropping blank names, so a non-empty blank-only names list (`[]string{""}`, `[]string{" "}`) behaved like nil and stored every header — fail-open on a feature that stores credentials by default, where config validation elsewhere cannot repair the function contract. Fixed by capturing `hasNames := len(names) > 0` before normalisation and gating filtering on it, so a non-empty list that yields an empty exact set stores nothing; the doc comment now states this. Minor coverage added in the same fix: blank-only and whitespace-only table cases in `TestCaptureHeaders`, `TestCaptureHeadersFirstPairExceedsBudget` (first pair alone over budget → nil, `truncated` set, nothing charged), and `TestCaptureHeadersSharedBudgetIsCumulative` (two `capture` calls on one shared `headerBudget` clip against the shared remainder, as Task 5's four-map use requires). The earlier self-review note that a blank-normalizing list behaved like nil/every-header is superseded by this fix.
- Deferred items/limitations: nothing reads `capture.HeaderNames()` yet — the two recorder call sites pass `nil` exactly as briefed; wiring the policy (and sharing one budget across the four capture maps, recording `headerSnapshot` in `TruncatedFields`) is Task 5.

---

### Task 4: capture fields, store columns and the `has_body` marker

**Files:**
- Modify: `internal/capture/capture.go` (`Capture` `:60-80`, field consts `:33-43`)
- Modify: `internal/stats/store.go` (`ensureColumns` `:359-365`, `PutCapture` `:1145-1167`, capture scan `:1219-1224`, `captured` EXISTS `:1091` and `:1111`, `Request` `:66`)
- Test: `internal/stats/store_test.go`

**Interfaces:**
- Consumes: nothing from earlier tasks.
- Produces:
  - `Capture.RequestHeadersForwarded`, `Capture.ResponseHeadersOriginal` — JSON `requestHeadersForwarded`, `responseHeadersOriginal`, `omitempty`.
  - `const capture.FieldHeaderSnapshot = "headerSnapshot"`.
  - `request_captures` columns `request_headers_forwarded TEXT NOT NULL DEFAULT '{}'`, `response_headers_original TEXT NOT NULL DEFAULT '{}'`, `has_body INTEGER NOT NULL DEFAULT 0`.
  - `Request.HasBodyCapture bool` with JSON `hasBodyCapture,omitempty`.
  - `captured=1` selects rows with `has_body = 1`.

- [ ] **Step 1: Write the failing store tests**

`TestCaptureForwardedHeadersRoundtrip`: put a capture with all four maps, read it back via the store's capture read, expect all four.
`TestCapturedFilterMeansBody`: insert a header-only capture and a body capture, `Query` with `Filter{Captured: true}`, expect only the body row; expect `HasBodyCapture` true and false respectively.
`TestOldCaptureRowsReadAsNoBody`: create the table without the new columns, let `ensureColumns` run, then a read yields `HasBodyCapture == false` and no error.

- [ ] **Step 2: Run and watch them fail**

Run: `GOWORK=off go test ./internal/stats -run 'TestCaptureForwardedHeaders|TestCapturedFilter|TestOldCaptureRows' -count=1`
Expected: FAIL — unknown fields, and the filter still matches header-only rows.

- [ ] **Step 3: Implement fields, columns, upsert, scan and the filter**

`PutCapture` computes `has_body` as "any of the eight body-preview columns is non-empty". Add the two maps to the INSERT, the `ON CONFLICT` update list and the scan. Make both `EXISTS(SELECT 1 FROM request_captures ...)` predicates also require `has_body = 1`; leave `Request.HasCapture` as the plain row-exists answer.

- [ ] **Step 4: Run and watch them pass**

Run: `GOWORK=off go test ./internal/stats -count=1`
Expected: PASS.

- [ ] **Step 5: Run the full gate**

Run: `GOWORK=off go build ./... && GOWORK=off go test ./... -count=1`
Expected: PASS. Fix any admin test that assumed a header-only capture counts as captured; do not relax an assertion that is still correct.

- [ ] **Step 6: Commit**

```bash
git add internal/capture/capture.go internal/stats
git commit -m "feat(stats): store forwarded headers and mark rows that carry bodies"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, 788f5596.
- Files actually changed: `internal/capture/capture.go` (`Capture.RequestHeadersForwarded`, `Capture.ResponseHeadersOriginal`, `FieldHeaderSnapshot = "headerSnapshot"`), `internal/stats/store.go` (`Request.HasBodyCapture`, fresh-table and `ensureColumns` additions for `request_headers_forwarded`/`response_headers_original`/`has_body`, `has_body` computed in `PutCapture` and written on insert/upsert, `GetCapture` scan/decode for both new maps, second `has_body = 1` EXISTS in both `Query` and `Get` feeding `HasBodyCapture` while `HasCapture` stays plain row-exists, and `Filter.Captured` requiring `has_body = 1`), `internal/stats/store_test.go` (`TestCaptureForwardedHeadersRoundtrip`, `TestCapturedFilterMeansBody`, `TestOldCaptureRowsReadAsNoBody`), and this plan record. No existing test was changed: the full gate passed with `internal/admin`'s `TestRequestsExposeCapture` unchanged because its capture carries a body preview.
- Tests/commands and results: RED `GOWORK=off go test ./internal/stats -run 'TestCaptureForwardedHeaders|TestCapturedFilter|TestOldCaptureRows' -count=1` → build failed (unknown fields `RequestHeadersForwarded`/`ResponseHeadersOriginal`); GREEN same (`-v`) → all three PASS. `GOWORK=off go test ./internal/stats -count=1` → ok; `GOWORK=off go build ./...` → ok; `GOWORK=off go vet ./...` → ok; `GOWORK=off go test ./... -count=1` → all packages PASS.
- Review findings and fixes: none yet (controller review pending).
- Deferred items/limitations: nothing populates the two new maps yet (Task 5); pre-upgrade capture rows get `has_body = 0` from the additive column default with no backfill, so they read as body-less under `captured=1` even when a body preview survives, per the design's "old rows read as no body" rule.

---

### Task 5: recorder synthesis — the mode ladder

**Files:**
- Modify: `internal/stats/recorder.go:199-224`
- Test: `internal/stats/recorder_test.go`; end-to-end case in `internal/gateway/` beside `stream_compression_test.go`

**Interfaces:**
- Consumes: `Manager.HeadersEnabled()`, `Manager.HeaderNames()`, `newHeaderBudget`, `Capture.RequestHeadersForwarded`/`ResponseHeadersOriginal`, `FieldHeaderSnapshot`.
- Produces: no new exported symbols; the behavior below.

Behavior to pin, all through `Recorder.Record` with a hand-built `xrecorder.HandlerRecorderObject`:
- mode `off`, `ro.HTTP` populated: no row.
- mode `header`, success: one row, four maps filled where sources exist, all body previews empty, `has_body` false.
- mode `header`: no capture session is created — `Manager.Finish(sid)` returns false afterwards, which is how the plan proves `maxSessions` is untouched.
- mode `errors`, success: one row with headers and no bodies.
- mode `errors`, failure: one row with headers and bodies.
- mode `sample`, request the sampler skipped: one header row.
- a matching rule in any mode: exactly one row with bodies and headers.
- `ro.HTTP == nil`: no row, no panic.
- all four maps empty and no bodies: no row.
- unrouted 502 (`ro.HTTP` set, no node, no `Finish` session): header row written.
- `headerNames` nil: `authorization` appears on both request sides and `set-cookie` on the response side.
- `headerNames: ["accept"]`: only `accept` appears in all four maps, and a discarded-attempt row obeys the same set.
- a 64 KiB header map: stored maps stay within budget and `TruncatedFields` contains `headerSnapshot`.

- [ ] **Step 1: Write the failing table test**

`TestRecordHeaderSnapshotByMode` in `internal/stats/recorder_test.go`, one case per bullet, reusing the existing harness and `Facts` setup.

- [ ] **Step 2: Run and watch it fail**

Run: `GOWORK=off go test ./internal/stats -run TestRecordHeaderSnapshotByMode -count=1`
Expected: FAIL — no row is written without a session.

- [ ] **Step 3: Implement the synthesis in `Record`**

Take `Finish`; when it misses and `HeadersEnabled()` is true, build an empty `Capture` with `Reason: "mode:"+mode`; when `OnError && !failed`, rebuild it empty (dropping bodies); then, with `ro.HTTP != nil`, fill the four maps from one `headerBudget` (`clientRequestHeaders`, `Request.Header`, nil-guarded `OriginalResponse.Header`, `Response.Header`) using `HeaderNames()`, append `FieldHeaderSnapshot` when the budget truncated, and finally drop the capture when it holds neither bodies nor headers. Pass `HeaderNames()` at `recorder.go:87` as well so a discarded-attempt row obeys the same set. Leave the `PutCapture` call where it is.

- [ ] **Step 4: Run and watch it pass**

Run: `GOWORK=off go test ./internal/stats -count=1`
Expected: PASS.

- [ ] **Step 5: Write the failing end-to-end test**

`TestHeaderSnapshotShowsForwardedDifference` in `internal/gateway`: gateway with `mode: header`, one node to an `httptest` upstream, a request carrying `Accept-Encoding: gzip` and a distinctive User-Agent. Assert the stored capture has `requestHeaders["accept-encoding"]` and the client User-Agent, and that `requestHeadersForwarded` has neither — the forwarded side carries the gateway User-Agent instead.

- [ ] **Step 6: Run it and watch it fail**

Run: `GOWORK=off go test ./internal/gateway -run TestHeaderSnapshotShowsForwardedDifference -count=1`
Expected: FAIL naming the missing forwarded map.

- [ ] **Step 7: Make it pass**

Task 3's collector plus Step 3 wiring should already satisfy it; fix only what the failure names and add no new mechanism.

- [ ] **Step 8: Run the full gate**

Run: `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`
Expected: all packages PASS.

- [ ] **Step 9: Commit**

```bash
git add internal/stats internal/gateway
git commit -m "feat(stats): snapshot headers for every request, both sides"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, 3a04270f.
- Files actually changed: `internal/stats/recorder.go` (synthesis in `Record`: `Finish` hit keeps its session capture; a miss with `HeadersEnabled()` builds an empty `Capture{Reason: "mode:"+Mode()}`; `OnError && !failed` rebuilds empty, dropping bodies but keeping the snapshot; the four maps filled from one `headerBudget` with `HeaderNames()` — client headers, forwarded request headers, nil-guarded original response headers, delivered response headers — appending `FieldHeaderSnapshot` on truncation; capture dropped when it has neither bodies nor headers via the new `captureHasBody` helper; `decodeAttempts` takes `headerNames` so discarded-attempt rows obey the same set), `internal/stats/store.go` (`PutCapture` now uses `captureHasBody`, one `has_body` definition), `internal/capture/capture.go` (new `Mode()` accessor: one mutex-guarded read returning the policy mode trimmed and lower-cased, the same normalisation `HeadersEnabled` uses — needed because the brief's `Reason: "mode:"+mode` has no cheaper accurate source: `HeadersEnabled()` is a bool, and hardcoding `mode:header` would mislabel synthesised rows under `errors`/`sample`), `internal/stats/recorder_test.go` (`TestRecordHeaderSnapshotByMode` covering every behaviour bullet, plus the `TestRecorderCaptureErrorMode` success assertion updated to the new errors-mode semantics: headers-only row instead of no row), `internal/capture/capture_test.go` (`TestModeReturnsNormalizedMode`), `internal/gateway/header_capture_test.go` (`TestHeaderSnapshotShowsForwardedDifference`), and this plan record.
- Tests/commands and results: RED `GOWORK=off go test ./internal/stats -run TestRecordHeaderSnapshotByMode -count=1 -v` → FAIL as expected (header/sample-skipped/unrouted/narrowed/oversize cases wrote no row; rule case had an empty forwarded map; off/nil-HTTP/empty/errors-failure already passed). GREEN same → all 12 subtests PASS; updated `TestRecorderCaptureErrorMode` PASS. E2E RED (implementation stashed) `GOWORK=off go test ./internal/gateway -run TestHeaderSnapshotShowsForwardedDifference -count=1` → FAIL (`no header snapshot recorded for the request`); GREEN with the synthesis restored → PASS (client side carries `accept-encoding: gzip` and the distinctive User-Agent; forwarded side carries `cuttle/<version>` and no `accept-encoding`). `TestModeReturnsNormalizedMode` PASS. Gate: `GOWORK=off go test ./internal/stats -count=1` ok; `GOWORK=off go test ./internal/gateway -count=1` ok; `GOWORK=off go build ./...` ok; `GOWORK=off go vet ./...` ok; `GOWORK=off go test ./... -count=1` → all packages PASS. The `store.go` dedup was made after the first full gate, so the focused stats tests above were re-run after it (ok); the final full gate was re-run before committing.
- Review findings and fixes: none yet (controller review pending). Self-review: the updated `TestRecorderCaptureErrorMode` assertion is a behaviour change required by this task, not a weakening — it now asserts the success row exists with headers and no bodies. `captureHasBody` centralises the `has_body` rule so the recorder's keep/drop decision and `PutCapture` cannot drift.
- Deferred items/limitations: `HeaderNames()`, `HeadersEnabled()` and `Mode()` are separate mutex-guarded reads, so a concurrent `SetPolicy` landing between them could label or narrow one snapshot with the adjacent policy generation; accepted as a reload-boundary race with no routing effect. Nothing else deferred.

---

### Task 6: console — settings, filter and badge

**Files:**
- Modify: `web/src/api/types.ts` (`Capture`, `Request`), `web/src/api/client.ts:78-85`
- Modify: `web/src/pages/Settings.tsx:85-127`, `web/src/pages/Requests.tsx:333` and `:389`
- Modify: `web/src/locales/en-US.ts`
- Test: `web/src/pages/Settings.dom.test.tsx`, `web/src/pages/Requests.test.ts`

**Interfaces:**
- Consumes: `hasBodyCapture`, `headerNames` from Task 4.
- Produces:
  - `putStatsCapture(input: { mode: string; sampleRate: number; maxBytes: number; retain: string; headerNames: string[] })`.
  - `Request.hasBodyCapture?: boolean`; `Capture.requestHeadersForwarded?`, `responseHeadersOriginal?`.

- [ ] **Step 1: Write the failing web tests**

`Settings.dom.test.tsx`: the mode select offers `off`/`header`/`errors`/`sample`, each with a one-line description; submitting sends `headerNames` as a lower-cased array split from a tags input, and `[]` when the field is empty.
`Requests.test.ts`: "仅捕获正文" still maps to `captured=1`; a row with `hasBodyCapture` renders "已捕获正文" and one without does not.

- [ ] **Step 2: Run and watch them fail**

Run: `cd web && npx vitest run src/pages/Settings.dom.test.tsx src/pages/Requests.test.ts`
Expected: FAIL.

- [ ] **Step 3: Implement the console changes**

Settings: add the `header` option with per-option descriptions, rename the section to `捕获`, add a `headerNames` selector in tags mode with the hint that an empty list stores every header. Requests: drive the badge and label from `hasBodyCapture`, keep the query parameter name `captured`. Add both locale entries.

- [ ] **Step 4: Run and watch them pass**

Run: `cd web && npx vitest run src/pages/Settings.dom.test.tsx src/pages/Requests.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): expose the capture ladder and header names in settings"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, 1bfd9f38.
- Files actually changed: `web/src/api/types.ts` (`ConfigResponse.stats.capture.headerNames`, `RequestCapture.requestHeadersForwarded`/`responseHeadersOriginal`, `RequestRow.hasBodyCapture`), `web/src/api/client.ts` (`putStatsCapture` gains `headerNames: string[]`), `web/src/api/client.test.ts`, `web/src/pages/Settings.tsx` (section renamed to `捕获`, `header` mode with per-option descriptions, `headerNames` tags selector lower-cased/deduped on submit), `web/src/locales/en-US.ts`, `web/src/pages/Requests.tsx` (`仅捕获正文` filter, badge driven by `hasBodyCapture` via `bodyCaptureLabel`), `web/src/requestLabels.ts` (`bodyCaptureLabel`), `web/src/pages/Requests.test.ts`, `web/src/pages/Settings.dom.test.tsx`, and this plan record.
- Tests/commands and results: RED `cd web && npx vitest run src/pages/Settings.dom.test.tsx src/pages/Requests.test.ts` → FAIL (1 of 32 in the Settings file run: `input[placeholder="x-custom, accept"]` was null). GREEN `cd web && npx vitest run src/pages/Settings.dom.test.tsx` → 3 passed. Full web gate `cd web && npx tsc --noEmit && npm test` → ok, 52 test files / 516 tests passed.
- Review findings and fixes: the Settings tags test located the search input by its `placeholder` attribute, but antd v5/rc-select tags mode renders the placeholder as a `.ant-select-selection-placeholder` span, not an input attribute, so the selector could never match. Corrected the locator to the `.ant-select-selection-search-input` inside the form item labelled `请求头名称`, re-querying it after the first tag commits, and carrying `keyCode: 13`/`code: 'Enter'` on the Enter keydown (as `Edit.dom.test.tsx` does). An Escape press closes the dropdown before the second Enter, because the first Enter opens it and rc-select only commits a tag on Enter while closed. The test additionally asserts both names render as tags before submitting; the existing assertion that `putStatsCapture` receives `['x-corp-trace', 'accept']` is unchanged.
- Deferred items/limitations: UI behaviour verified by TypeScript, Vitest and jsdom only; no browser visual check.

---

### Task 7: console — before/after header pairs in the detail drawer

**Files:**
- Modify: `web/src/components/RequestDetail.tsx:160-200`
- Test: `web/src/components/RequestDetail.test.tsx`

**Interfaces:**
- Consumes: the four capture maps from Task 4.
- Produces: no new exports.

- [ ] **Step 1: Write the failing test**

`RequestDetail.test.tsx`: with all four maps present the drawer renders one pair for the request direction (client-sent vs forwarded) and one for the response direction (received vs delivered); a key whose values differ carries the diff marker; a key present on one side only renders with an empty opposite cell; a direction with a single populated map renders without a pair and without a marker.

- [ ] **Step 2: Run and watch it fail**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement the paired rendering**

Render each direction as a two-column list over the sorted union of both maps; empty side renders a dash; marker when values differ. Hide a direction when neither map has entries.

- [ ] **Step 4: Run and watch it pass**

Run: `cd web && npx vitest run src/components/RequestDetail.test.tsx`
Expected: PASS.

- [ ] **Step 5: Run the full web gate**

Run: `cd web && npx tsc --noEmit && npm test && npm run build`
Expected: PASS, bundle written to `../internal/admin/dist`.

- [ ] **Step 6: Commit**

```bash
git add web/src
git commit -m "feat(web): compare request and response headers before and after rewrites"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, 9c5b85af.
- Files actually changed: `web/src/components/RequestDetail.tsx` (new `HeaderDirection` helper rendering each direction paired or flat), `web/src/components/RequestDetail.test.tsx` (three new header-pair tests), `web/src/locales/en-US.ts` (five new entries), and this plan record. No Go files, `pages/`, or sibling repositories touched.
- Tests/commands and results: RED `cd web && npx vitest run src/components/RequestDetail.test.tsx` → 2 failed / 9 passed (paired labels missing; original-only response map not rendered). GREEN same → 11 passed. Full web gate `cd web && npx tsc --noEmit && npm test && npm run build` → tsc ok, 52 test files / 519 tests passed, build ok (bundle to `../internal/admin/dist`, git-ignored).
- Review findings and fixes: none yet (controller review pending). Pair rules settled: both maps non-empty → paired table over the sorted union of keys, missing side shows `—`, a `已变更` tag marks any row whose two values differ (a one-sided key counts as differing); exactly one map populated → flat list sorted by key, with no pair labels and no marker (keeps pre-feature captures readable); neither map → direction hidden. Request pair is 客户端发送 vs 转发到上游 (`requestHeaders` vs `requestHeadersForwarded`); response pair is 上游返回 vs 返回客户端 (`responseHeadersOriginal` vs `responseHeaders`).
- Deferred items/limitations: UI behaviour verified by TypeScript, Vitest and SSR markup only; no browser visual check. A header present with an empty-string value renders an empty cell rather than a dash (missing key only), which is intentional.

---

### Task 8: documentation and the shipped example

**Files:**
- Modify: `docs/reference.md:693-721` and the request-correlation section around `:1354`
- Modify: `AGENTS.md` (Stats invariants and Web invariants)
- Modify: `example.yaml` (capture block) and `README.md` (troubleshooting bullet)

**Interfaces:**
- Consumes: the behavior from Tasks 1–7.
- Produces: no code.

- [ ] **Step 1: Rewrite the reference capture section**

Replace the three-mode table with the four-rung ladder, one row per mode; state that every recorded request gets a snapshot from `header` upward; document `headerNames` as a narrowing list where empty means every header; replace the "Authorization, cookie, set-cookie and API-key headers are never stored" paragraph with the default-is-everything rule, the fact that the forwarded side carries the provider key, the 16 KiB budget, the measured ~1.5-2 KB per snapshot, and the advice to match `capture.retain` to `retainRequests`.

- [ ] **Step 2: Rewrite the two AGENTS.md invariants**

Stats: the ladder, the synthesized snapshot, the empty-means-every-header rule, the provider key on the forwarded side, the 16 KiB clip. Web: the filter and badge mean "has body previews".

- [ ] **Step 3: Update `example.yaml` and README**

`example.yaml`: describe the four modes and show a commented `headerNames`. README: the troubleshooting bullet stops promising an allowlist scrub.

- [ ] **Step 4: Verify the shipped fixture still loads**

Run: `GOWORK=off go test ./internal/config -count=1`
Expected: PASS.

- [ ] **Step 5: Run the full gates**

Run: `cd web && npm run build` then `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1`
Expected: all PASS.

- [ ] **Step 6: Commit**

```bash
git add docs/reference.md AGENTS.md example.yaml README.md
git commit -m "docs: document the capture ladder and per-request header snapshots"
```

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — complete.
- Repo + commit SHA: cuttle, 0947dfe0.
- Files actually changed: `docs/reference.md` (four-rung ladder table and prose, `headerNames`, four header maps, provider key on the forwarded side, 16 KiB clip/`headerSnapshot`, ~1.5-2 KB measured snapshot and ~20 MB/day cost, `capture.retain` vs `retainRequests` advice and apply warning, `captured=1`/`hasBodyCapture` semantics, marker-header and request-correlation wording), `AGENTS.md` (Stats capture invariant rewritten; Web Sessions body-capture filter/badge invariant added), `example.yaml` (ladder comments and commented `headerNames`), `README.md` (troubleshooting bullet no longer promises allowlist scrubbing), and this plan record.
- Tests/commands and results: `GOWORK=off go test ./internal/config -count=1` → ok (`example.yaml` still loads unchanged). `cd web && npm run build` → ok. `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → all packages ok.
- Review findings and fixes: none (docs-only; controller review pending). Removed the false absolutes ("never stored" credential headers, "Never capture headers", allowlist scrub) in favour of the default-is-everything rule with `headerNames` as the narrowing control.
- Deferred items/limitations: none.

---

### Fix wave: whole-branch review fixes

**Implementation record** (fill in when the task is done):
- Date/status: 2026-12-10 — done.
- Repo + commit SHA: cuttle, see git log for this task's commit.
- Files actually changed: `internal/stats/recorder.go` (attempt headers gated on `HeadersEnabled`), `internal/admin/handlers.go` (`PUT /api/config` preserves `Capture.HeaderNames` when absent), `internal/stats/recorder_test.go` (off/header attempt-header cases, dial-failure case, discarded-attempts test now uses header mode), `internal/stats/store_test.go` (`has_body` flips on header-only replace), `internal/admin/server_test.go` (`PUT /api/config` without `headerNames` keeps the stored list), `docs/reference.md` (headerNames keeps exactly the listed names and nothing else; response maps equally sensitive when an upstream echoes a credential), and this plan record (all task SHAs filled in).
- Tests/commands and results: `GOWORK=off go test ./internal/stats ./internal/admin -count=1` → both ok. `cd web && npm run build` → ok. `GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./... -count=1` → all packages ok.
- Review findings and fixes: off-mode discarded attempts stored every response header; `PUT /api/config` silently cleared `headerNames`; plan records carried no SHAs. All fixed in this wave; Task 3's fix commit 82a5cc7d remains separate from its task commit 2b0ff34a. The pre-existing `TestRecorderRecordsDiscardedAttempts` used a nil capture manager (now off-equivalent for attempt headers), so it now runs under header mode to keep its header assertions.
- Deferred items/limitations: none.

---

### SHA note after the merge

PR #1 (`feat/header-capture`) was merged with a rebase, so every commit on the
branch was rewritten. The SHAs quoted in the records above therefore no longer
resolve on `main`; this is the one-to-one mapping, oldest first.

| Original | On `main` |
| --- | --- |
| `93c3c039` (pre-flight plan fix) | `59269fbf` |
| `b0ae0604` (Task 1) | `ef5f2401` |
| `b830f3f1` (Task 2) | `470d765d` |
| `2b0ff34a` (Task 3) | `669bb116` |
| `82a5cc7d` (Task 3 fix) | `4de6c037` |
| `788f5596` (Task 4) | `810c4226` |
| `3a04270f` (Task 5) | `7d9657b8` |
| `1bfd9f38` (Task 6) | `f10b5366` |
| `9c5b85af` (Task 7) | `89c54c51` |
| `0947dfe0` (Task 8) | `b27ab43c` |
| `fb25bb8f` (whole-branch fix wave) | `927e7755` |
| `2e275efa` (PR review findings, maintainer) | `feddcbe5` |
