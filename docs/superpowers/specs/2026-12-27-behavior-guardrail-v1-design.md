# Agent behavior diagnostics for Cuttle (V1)

**Proposed** · 2026-12-27 · [PR #21](https://github.com/ginuerzh/cuttle/pull/21)

An operator running several coding agents needs to know **which run deserves attention, what changed, and where to check the evidence**. V1 adds three signals to Sessions. An operator can inspect a suspected loop, investigate lost prompt reuse, or review a potentially destructive tool request without watching each terminal.

| Question | Evidence shown | Operator decision |
| --- | --- | --- |
| Is a worker making progress? | Repeating calls, changes in inputs and results, elapsed time and tokens since the first repeat | Inspect the worker and decide whether to stop it in the client |
| Why did uncached input grow? | Two comparable turns, usage counters, actual route, node, provider, model and retry history | Check routing or prompt changes before changing a policy |
| What did the model ask to do? | Tool, reason for the flag, originating request and any reported result | Verify intent and outcome in the execution environment |

## 1. Evidence and limits

- A [Cuttle deployment sample](2026-11-19-subagent-tiered-routing-design.md#L47-L58) attributed 12,779 of 20,958 requests to subagents. The [conversation design](2026-12-12-conversation-observability-phase2-design.md#L11-L15) already asks whether node switches coincide with cache drops. Neither source measures wasted tokens.
- OpenCode users reported [364 repeated calls in a background task](https://github.com/anomalyco/opencode/issues/45442) and [alternating calls across steps](https://github.com/anomalyco/opencode/issues/47759). A [Claude Code report](https://github.com/anthropics/claude-code/issues/83913) describes cache rewrites with unchanged tools and system text. These are regression scenarios. The frequency, cost and usefulness of intervention for Cuttle users remain open questions.
- [Tool audit extraction](2026-12-18-tool-audit-extraction-design.md#L14-L24) deliberately relies on the next request to recover many calls. When a client exits, the last streamed call can be missing. [Tool chain](2026-12-18-tool-audit-views-design.md#L15-L23) already shows evidence within a known conversation. The new value is finding the right conversation and turn.

**Observe only.** Keep forwarding, retries, tool IDs, commands and existing `safeguards` behavior unchanged. No additional model calls, inline authorization, command wrapping, backups, replay or full-stream retention. Native review defaults to passthrough. The optional classifier batches calls. Its 30-second setting caps a review attempt. Measure actual latency separately. A diagnostic label never skips review.

## 2. First implementation PR — Capture the evidence

### 2.1 Assemble calls on the client-facing response

In `internal/rewriter`, feed the same converted response bytes used by [response extraction](../../../internal/rewriter/rewriter.go#L261-L268) into a bounded `internal/toolaudit` collector. Parse alongside forwarding. Never hold a frame for a future decision. Keep non-streaming extraction and request-history recovery. Separate collectors by request and upstream attempt. Only the final attempt contributes response calls and usage to diagnostics. Keep diagnostic counters separate from the current per-request maxima across frames. Clear state on completion, cancellation, error and retry.

| Client protocol | V1 coverage | Incomplete cases |
| --- | --- | --- |
| Anthropic Messages | Join `input_json_delta` by block index from start to stop. Preserve ID, name and complete input, including empty objects. | Open blocks or malformed input leave a gap. A completed sibling remains visible. |
| OpenAI Chat Completions | Join `delta.tool_calls` by choice and tool index. Retain fragmented names and arguments. Finalize on a compatible choice finish. | A missing finish, conflicting identity or invalid arguments leave a gap. |
| OpenAI Responses | Keep fully assembled calls in `response.completed`, `response.incomplete` and `response.failed`. Deduplicate by call ID. | Mark missing terminal evidence or unfinished items as partial. V1 does not reconstruct every delta. |
| Gemini | Retain assembled non-streaming calls and existing request-side recovery with heuristic pairing. | Mark unsupported streamed calls as unknown. Exclude ambiguous pairs from sequence detection. |

Keep the existing 8 KiB per argument/result and 256 rows per request. Bound in-flight assembly by both bytes and call count. Record overflow and truncation explicitly, then continue forwarding. Never infer completion from a partial JSON prefix. Do not couple collection to classifier enablement or change native verdict precedence.

### 2.2 Keep observation and outcome separate

- **Proposed** means a complete tool request appeared in the client-facing response. Delivery, approval and execution remain unconfirmed. **Recovered** means a later request supplied the call. Keep its `source` and attributed origin separate from the request where it first appeared.
- **Result reported** links to `result_request_id`. Show an error only when explicitly reported. Chat and Responses can have a result without a structured error flag. A false default for `is_error` cannot establish success. With no result, show pending at the tail or missing when a subsequent turn should have provided one.
- Preserve `complete`, `gapped` and `unknown` for audit coverage. Evaluate tail evidence against the **originating response**. A recovered call from the preceding turn must not satisfy the current tail check. Compare complete call IDs individually in fixtures, including mixed complete and partial siblings.

### 2.3 Persist facts, derive diagnoses

Keep [the existing tables](../../../internal/stats/store.go#L365-L385). Use existing SQLite retention and additive, idempotent migrations via `ensureColumns`. New fields are nullable. Legacy or unavailable evidence remains unknown. Respect `stats.toolAudit: false` and skipped requests. Do not expand body capture.

| Existing table | Additional facts for V1 |
| --- | --- |
| `requests` | Presence of each cache usage counter, normalized diagnostic input and reads from the final attempt, ordered tool-definition fingerprint, and response assembly coverage including gap reasons. Keep request-level evidence even when no tool is called. |
| `request_tool_calls` | Origin order within a response, argument and result fingerprints when complete, plus explicit result status when available. Retain existing source, pairing and truncation markers. |

Compare tool definitions in order, including schemas. Record the observation point and compare like with like. Compute the tool fingerprint before conversion so it is comparable across route changes. The current `system_sha256` normalizes whitespace on inbound text. Neither fingerprint proves an identical upstream prefix. Version the fingerprint format, retain no extra plaintext, and omit digests from summaries. Derive diagnoses at read time so rule changes can be evaluated against the same facts.

## 3. Second implementation PR — Find anomalies across conversations

### 3.1 Compare only related events

Partition by gateway key ID (or the anonymous scope), nonempty conversation ID and reliable agent thread. Use the main thread or a stable agent ID. A shared key identifies a caller group. An undifferentiated subagent bucket cannot identify an individual worker. Suppress cross-turn inference for unknown or conflicting identity. Keep individual request evidence accessible.

Use [the existing thread attribution](../../../internal/stats/audit.go#L423-L470) within that scope. Check the origin and result request identities before pairing. Never join on a shared call ID alone.

Use `ts` and `seq` for turn order and response ordinals for call order. Join results back to the originating call, deduplicate replayed history and count each request's tokens once. Do not count discarded `request_attempts` as turns or attribute a token bill to them. Break comparisons at unresolved gaps, ambiguous parallel order or a window that lacks the required history. A missing tool result affects loop analysis only. It does not invalidate a complete usage comparison. Show coverage and exclusions alongside findings.

### 3.2 Suspected repeated work (`tool_loop`)

Use the tool name and normalized complete arguments as the call signature. Normalize JSON object key order while preserving strings and array order. A file path or a tool name alone is insufficient. As an initial hypothesis, look for three consecutive copies of a one- or two-call sequence, including `A B A B A B` across turns. Compare corresponding results and errors in each cycle.

- Surface a suspected loop when inputs and reported outcomes repeat without observable progress. Show the repeating segment, duration, call count and observed token totals. Merge overlapping windows into one incident.
- End the incident on progress, changed inputs or an identifiable new user instruction. Suppress expected polling where identifiable. If outcomes are missing or truncated, show repetition as inconclusive and exclude it from actionable alerts.
- Validate with the OpenCode patterns above. In the [public SWE-agent repair trace](https://github.com/SWE-agent/SWE-agent/blob/3ea751c087f32b16e039a2233dd6eefecef325d5/tests/test_data/trajectories/gpt4__swe-bench-dev-easy_first_only__default__t-0.00__p-0.95__c-3.00__install-1/pydicom__pydicom-1458.traj#L40-L69), three edits fail and the fourth succeeds. Changing edits to one path, advancing CI polls and parallel workers must not be classified as a stuck run.

### 3.3 Lost prompt reuse (`cache_drop`)

Evaluate adjacent comparable requests, including text-only turns, using usage from the serving upstream. Distinguish an explicit zero from unavailable counters, including Anthropic `message_start.message.usage`. Define `I` as total input eligible for comparison, `R` as cached reads and `U = I − R` as input outside cache reads. Require `I > 0` and `0 ≤ R ≤ I`.

[Current stats](../../../internal/stats/facts.go#L108-L120) already include Anthropic reads in input and track writes separately. For diagnostics, include separately reported Anthropic cache creation once when building total input. OpenAI-style prompt totals already include cached input. Require known accounting semantics for both turns. Keep the existing usage charts and rollups unchanged. Never translate a token delta directly into savings.

1. **Detect the symptom.** Start with prior `R ≥ 4096`, a drop of at least 25 percentage points in `R / I`, and growth of at least 2048 in `U`. These are calibration values. Flag likely compaction separately and exclude it from the initial detector. A changed prompt fingerprint is never required.
2. **Explain the evidence.** Show both request IDs, input, reads, writes, ratios, elapsed time and changes in recorded route, node, provider, model, retries or fingerprints. Surface upstream diagnostics when already present. A node switch is a correlation. Only cite expiry with supporting evidence. If no explanation is supported, show **unknown**. History changes may be invisible without capture.
3. **Check the limits.** Consecutive reads can stay flat while writes recur. Report this as a known blind spot of the initial detector. Track it in the missed-case sample before adding a separate rule.

| Fixture, shown as reads / total input | Expected result |
| --- | --- |
| 8,192 / 10,000 → 0 / 10,000, new node, unchanged prompt | Flag. Show the node change and 8,192 more input tokens outside cache reads. |
| 8,192 / 10,000 → 3,072 / 3,200, changed system text | Suppress. The hit rate rose from 81.92% to 96% and `U` fell from 1,808 to 128. |
| Same drop as the first row, no tool calls and no observed cause | Flag at request level. Link both turns and show unknown cause. |
| Missing usage, unsupported accounting or overlapping unrelated threads | Skip comparison and count the exclusion. |

### 3.4 Potentially destructive requests (`risky_tool`)

Start with explicit destructive operations on recognized tools, such as forced history changes or resource deletion. Match the operation in the tool's structured input. Quoted examples in chat, file content and tool output must not trigger a flag. Show the rule, redacted target if reliable, origin and result status. Treat unknown tools as unclassified. Do not mark test execution as read-only. A model proposal alone cannot establish that files changed, and nearby file and network operations cannot establish data transfer. Defer sensitive-data correlation and all automated enforcement.

### 3.5 One path from discovery to evidence

Add an optional `diagnostic` filter and summary to [Sessions](../../../web/src/pages/Requests.tsx#L1337-L1378) and `GET /api/stats/conversations`. Support `tool_loop`, `cache_drop` and `risky_tool`. Preserve the default [API](../../../internal/admin/server.go) response when the filter is absent. Apply key, time and type filters before pagination. Order by most recent incident and carry the selected scope through drill-down.

- Compute candidates in bounded batches over the selected window with enough prior context to evaluate its first turn. Report incomplete coverage when limits are reached. Never scan the full history on each notification refresh.
- Return the kind, affected thread, first and last request IDs, evidence IDs, observed metrics and coverage caveats. Keep credentials, raw arguments and results out of summaries and notifications. Leave ungrouped calls in request detail.
- Selecting a cache event opens `ConversationCurve` at the changed request. Selecting a tool event opens `ToolChain` at its origin with a link to the result when available. Fall back to request detail if the turn is outside the loaded window. Keep existing completeness warnings visible. Reuse the notification bell for validated summaries. No second timeline or separate inbox.

## 4. Validation and release decisions

**The capture change can ship independently.** Compare against the existing extractor on the same fixtures. Count expected, recovered, missing and duplicate complete calls by protocol and source. Require one row per identifiable complete call in supported, within-limit fixtures and explicit gaps for partial cases. Test no next turn, interrupted streams, interleaved calls, protocol conversion, retry, cancellation, disabled audit, legacy rows and repeated migrations. Verify byte-equivalent client output with and without collection and unchanged native and classifier verdicts.

**Validate the diagnostic view against the current UI.** Use the same investigation tasks in both versions of Sessions. Use a fixed local upstream and matched concurrency to measure client-side first useful output, end-to-end P95, memory and SQLite growth. Report absolute and relative changes. The gateway's first-frame timestamp alone cannot measure added client latency.

**Decide on external alerts after a pilot.** Observe at least seven days and 100 distinct eligible conversations with stable identity and enough evidence for at least one detector. Include main and background work. Review deduplicated findings and a stratified sample of unflagged sessions. Record confirmed cases, false positives, missed cases, inconclusive evidence and whether the operator could act. Separate real traffic from synthetic and published fixtures. Tune on one period and evaluate frozen rules on a later period.

| Proposed pilot target | Measurement |
| --- | --- |
| Loop precision ≥ 90% | Confirmed no-progress incidents divided by all reviewed loop flags. Count inconclusive flags in the denominator. |
| Cache explanations ≥ 80% | Reviewed cache flags with a corroborated explanation divided by all reviewed cache flags. Coincidence alone does not qualify. |
| Median time to evidence ≤ 10 seconds | From the Sessions list to identifying the correct originating turn. Compare with the existing UI and record wrong selections. |
| End-to-end P95 increase < 1% | Matched client measurements against baseline. Repeat runs and report variation. |
| Demonstrated utility | Document a real case where the operator could intervene, the evidence used and the outcome. Report actual savings only with a defensible comparison. |

Report sample counts and uncertainty per signal, including the share of traffic excluded for missing data. Keep the pilot report free of raw session content. Empty or sparse samples are inconclusive. If a signal is noisy or lacks actionable examples, keep it exploratory or remove it. Passing the pilot permits a separate proposal for opt-in, deduplicated and redacted Webhook notifications. Hard blocking requires a separate proposal with demonstrated user demand, a defined enforcement boundary and client compatibility tests. Neither ships in V1.
