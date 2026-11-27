# Context compaction in cuttle — feasibility assessment

Status: evaluation only. No code changes.
Date: 2026-11-27

## 1. Question

Can cuttle compact conversation context, where would that live, what does it cost,
and should it be built at all? "Compaction" here means reducing the history a
model sees (summary or structured edits) when a conversation approaches a
model's context window — not compressing HTTP bodies or stats data.

## 2. Summary

- **Feasible, but not a small feature.** The data plane has exactly one place to
  do it (`internal/rewriter`), and the request body is available there. What does
  not exist is any conversation state, any outbound model-call path on the data
  plane, and any per-model context-window metadata in the compiled gateway.
- **Provider-native compaction is now real** (Anthropic `compact_20260112` and
  on-demand `compaction`; OpenAI Responses `context_management` and
  `/responses/compact`). Cuttle's same-protocol path is byte-preserving, so
  native compaction mostly works today. Its cross-protocol converters, however,
  do not model compaction fields or blocks and silently drop them.
- **The best first step is compatibility plus deterministic context editing,
  not an LLM summarizer.** Summarization is the expensive, risky 20% of the
  value; clearing old tool results/thinking is the cheap 80%.
- **Full auto-compaction is roughly 6–10 engineer-weeks** in this repository's
  test/invariant style. The dominating risks are prompt-cache destruction,
  repeated per-turn summarization, client double-compaction, and protocol-illegal
  history edits — not the model call itself.
- **Recommendation: gate the work on measured demand.** Add a context-length
  error class, query the existing request rows, and only proceed if overflow is
  material. Then ship P0 (compatibility) and P1 (deterministic editing). Treat
  P2 (LLM summarization) as opt-in, never default-on.

## 3. What cuttle has today

| Concern | Current state | Evidence |
| --- | --- | --- |
| Request hook | Per-node body rewriter, called for requests and responses, with the whole non-streaming body | `internal/rewriter/rewriter.go` `Rewrite`; x `forwarder.newRewriteBody` |
| Body limit | Chunked non-streaming bodies over **1 MiB** bypass the rewriter entirely (passthrough) | x `defaultMaxChunkSize = 1 << 20`; `HTTPBodyRewriteConfig.MaxChunkSize` exists but cuttle never sets it (`internal/gateway/build.go`) |
| Same-protocol path | Byte-preserving passthrough; only `model` and missing max-token fields change | converter `Convert` → `passthrough` |
| Cross-protocol path | Typed conversion; unknown top-level fields and unknown content block types are not carried | `convert/types.go` `AnthropicContent` has no compaction block type |
| Model metadata | Provider catalog parses `limit.context` (`provider.Model.Context`) but the gateway compiles only `Output` and `Efforts` | `internal/provider/models.go`; `internal/gateway/catalog_limits.go` `catalogModel` |
| Token counting | Heuristic estimate (MAPE ~14%, 1.1 safety factor), used only for Anthropic `count_tokens` when the target cannot count natively | `internal/tokenest`; `count_tokens_policy.go` |
| Conversation identity | Hashed session headers for sticky routing only; no history store | `internal/gateway/session.go` |
| Converter session state | Per-request stream state, 1,000 entries, 5-minute stale eviction — not a conversation log | converter `convert.SessionStore` |
| Upstream call path | Catalog, balance and admin provider-test calls only; no model call on the data plane | `internal/provider`; admin provider test |
| Deadlines | `gateway.readTimeout` (60s default, 1–300s) is x's upstream **response-header** deadline | `internal/gateway/gateway.go` metadata |
| Stats | `requests.input_tokens` recorded; error classes have no context-length class | `internal/stats/store.go`; `errorclass.go` |
| Data-plane models endpoint | None | no `/v1/models` outside the admin API |

Two structural consequences:

1. A compaction call inside `Rewrite` runs inside the upstream header deadline and
   is re-entered on every x retry attempt. It must be memoized per `sid`/attempt
   and must fit the deadline.
2. Any feature that wants to reward a second turn with a cheaper request needs
   state keyed by conversation, because the client's next request re-sends its
   own uncompacted history. Nothing in the current codebase provides that.

## 4. Three layers of "compaction"

### L0 — native pass-through (small, compatibility work)

**What already works:** an Anthropic request that carries `context_management`
or `compaction` is forwarded unchanged when the target is Anthropic-wire
(including third-party `/v1/messages` endpoints); the same is true for an
OpenAI Responses request carrying `context_management`. The byte-preserving
passthrough means cuttle does not strip them.

**What breaks:** when the route changes protocol (Anthropic ↔ chat ↔ Responses ↔
Gemini), the typed converters do not know compaction fields, compaction input
items, or `compaction` content blocks. They are dropped. If the client has
already pruned the summarized messages (as the Anthropic on-demand flow
requires), that is silent total context loss. Opaque/signed compaction items
cannot be translated or fabricated at all: OpenAI items are encrypted, Anthropic
blocks are signed.

**Provider support is not guaranteed.** A third-party Anthropic-compatible
endpoint that has never implemented the beta may reject the field. LiteLLM's
published matrix shows exactly this split and works around it per provider.

**Work:** detect compaction directives/items, pass them through only on a
same-protocol, same-provider-capability route, and otherwise fail loudly or
strip only when the full history is provably present. Needs provider capability
metadata (a new table, or an explicit config flag per provider) and tests per
conversion pair. **~3–5 days.**

### L1 — deterministic context editing (medium, high ROI)

Replace old tool results, and optionally old thinking blocks, with short
placeholders ("[tool result cleared]") while keeping the message/tool-call
structure intact. This is the same primitive as Anthropic's
`clear_tool_uses_20250919`, implemented in-gateway so it works on every upstream.

Why it is attractive:

- No model call, no summary quality problem, no extra spend.
- Agent sessions are dominated by tool output, so the token win is large.
- It can be triggered by a client directive (`context_management.edits`) or by
  cuttle's own threshold.
- It is stateless and idempotent: applying it again to an already-edited history
  is a no-op.

What it must respect: whole tool-call/result pairs (never orphan a `tool_use`),
Anthropic thinking-signature rules, `cache_control` positions, mid-conversation
`role: "system"` messages (Claude Code sends those), and images/documents.
It still changes the prompt prefix, so provider prompt cache is invalidated from
the first edited block onward; the win is usually worth it only for large
edits.

**Work:** four inbound shapes (Anthropic, chat, Responses, Gemini) × parse/edit/
serialize, plus trigger, config, stats, tests. **~1–2 weeks.**

### L2 — LLM summarization (large, risky, conditional value)

Summarize a prefix of the history with a model call and inject the summary as a
normal message, then keep recent turns verbatim. This is a plaintext,
provider-neutral summary — cuttle cannot create signed/encrypted native blocks.

Minimum viable design:

- Trigger: estimated input tokens (existing estimator, biased high) against the
  target model's `limit.context` minus output reserve; configurable ratio.
- Summary model: a configured provider/model/key, not implicitly the target
  model (cost and rate-limit isolation).
- Shape: summary replaces messages `[0..k)` and sits before a verbatim tail;
  the boundary must fall on a legal turn boundary.
- Failure: forward the original body unchanged, log and count the failure. Never
  fail the request because the summarizer failed.
- Client compatibility: if the history already contains a native compaction
  block/item, do not summarize again.

The economic trap: the client does not know cuttle compacted, so its next
request contains the full history again. Without server-side state, cuttle
re-summarizes every over-threshold turn — a full extra model call per turn, plus
it destroys the main model's prompt-cache prefix every turn. With Anthropic-style
pricing, cache reads are ~0.1× input, so losing the cache can multiply main-model
input cost by up to ~10×; per-turn summarization is therefore worse than doing
nothing for long sessions. A summary cache keyed by conversation (session header
+ hash of the summarized prefix) and anchored so the summary is computed once is
mandatory for a default-on design.

Production prior art agrees with that constraint: magpie (surveyed separately)
never re-summarizes per turn. The compacted state lives in the client and comes
back as a native compaction item or a summary message; the gateway summarizes
only when the client asks for a compaction. See
[`2026-11-27-magpie-compaction-survey.md`](2026-11-27-magpie-compaction-survey.md).

**Work:** summarizer call path (auth, timeouts, retries, usage accounting),
per-protocol history surgery, session-anchored cache with bounds and eviction
(in-memory LRU; SQLite if restart/multi-replica survival matters), stats fields,
config, admin/UI, and the count_tokens path so client-side accounting matches.
**~3–5 weeks.**

## 5. Risks, ranked

1. **Prompt-cache destruction / repeated summarization.** The largest cost risk
   and the reason a stateless MVP is a trap.
2. **Protocol-illegal edits.** Orphaned tool calls, stripped thinking signatures,
   moved `cache_control`, or a summary inserted where the API requires a user
   turn produce hard 400s. Each protocol has different rules.
3. **Client double-compaction.** Claude Code, Codex and OpenCode already compact
   (Codex even uses remote compaction on OpenAI). Gateway compaction on top
   wastes tokens and produces summaries of summaries. The gateway cannot see the
   client's compaction decision except when a compaction block appears in the
   history.
4. **Window mismatch is the real use case, and it is narrow.** Claude Code
   assumes the Anthropic window for a recognized model and "cannot detect a
   lower limit the gateway enforces". So routing `claude-*` to a 128k model is
   exactly where requests overflow — but the cleaner fixes are a clear 400, an
   operator-set `CLAUDE_CODE_AUTO_COMPACT_WINDOW`, or advertising real limits.
5. **Latency and deadlines.** A summary call before the main request adds its
   full TTFT to the user's TTFT, under x's response-header deadline. Precomputing
   in the background avoids this but spends tokens speculatively.
6. **State and multi-replica.** A per-conversation cache is process-local unless
   persisted. The current deployment is one replica; scaling out would silently
   make compaction per-replica unless the cache lives in SQLite.
7. **Opaque native items.** Cannot be translated across providers, cannot be
   fabricated. Any design that pretends otherwise is unsound.
8. **Observability.** Without a `compacted` flag, tokens before/after and a
   summary-call outcome, operators cannot tell whether a bad answer came from
   lossy compaction. Capture already stores original and rewritten bodies, which
   helps debugging but is bounded and off by default.
9. **1 MiB bypass.** Long conversations can exceed the rewriter limit on chunked
   bodies; compaction would silently not run. Raising `MaxChunkSize` costs memory
   per in-flight request and should be a deliberate, bounded choice.

## 6. Effort estimate

Estimates for one engineer already familiar with the repository, including tests
and the web console where config is exposed. Not measured.

| Phase | Scope | Estimate |
| --- | --- | --- |
| P0 | Error class, demand query, catalog `Context`, `MaxChunkSize`, native-field detection, same/cross-protocol compatibility tests, docs | 3–5 days |
| P1 | Deterministic tool-result/thinking editing for the four inbound protocols, trigger + config + stats | 1–2 weeks |
| P2 | LLM summarization, summary model config/call path, session-anchored cache, injection per protocol, count_tokens consistency, admin/UI, tests | 3–5 weeks |
| P3 | Gateway-initiated auto-fit policy per entrypoint/binding, interaction with retries and background precompute | 1–2 weeks |
| **Total** | P0–P3 production-grade | **~6–10 weeks** |

## 7. Recommendation

1. **Measure first (P0).** Add an `upstream_context_length` error class and run
   against `stats.sqlite`:
   - how many 400s mention context length / max tokens, per route and model;
   - the distribution of `input_tokens` by target model, to see how many
     requests land above ~80% of a known window.
   If the volume is negligible, stop here and keep the clear error.
2. **Guarantee native compatibility (P0).** Same-protocol bodies must keep
   passing through untouched, including compaction fields and blocks; tests per
   pair. Cross-protocol routes must not silently lose a compaction block — either
   forward the full history when it is present, or fail with a message that says
   why. Do not inject beta headers globally.
3. **Ship deterministic editing before any summarizer (P1).** It covers the
   dominant agent workload at a fraction of the complexity and has no model-call
   cost or quality liability.
4. **Route the client's own compaction request cheaply (P1, optional).** Detect
   the agent's summarize call (system prompt / last user message, bounded lead)
   and send it to a cheap model through a binding or route rule. Stateless,
   roughly a week, and it cuts the most expensive single request a long session
   makes. Magpie ships this as a routing rule; cuttle's `when`-conditioned
   bindings are a natural fit.
5. **Make summarization opt-in and anchored (P2).** Follow the client directive
   (`context_management`) where the provider cannot do it natively; otherwise a
   per-route opt-in. Never default-on. Require a configured summary model. Cache
   the summary per conversation/prefix and inject it once, not per turn.
6. **Prefer fixing window mismatch at the edge** when that is the actual driver:
   document the target window, return a 400 that names it, and support the
   client's own auto-compact override. A data-plane models endpoint with real
   `limit.context` would let self-configuring clients compact correctly, but is
   a separate feature.

## 8. Open questions

- Which clients actually overflow in production: Claude Code with a mapped
  smaller model, plain SDK clients, or subagents with independent windows?
  (`requests.subagent` already exists.)
- Is a multi-replica deployment planned? This decides whether the summary cache
  can be process-local.
- Is cuttle allowed to spend provider tokens on behalf of a request, and how
  should that usage be attributed (gateway key, route, none)?
- Should compaction be a gateway-wide policy, per entrypoint, or per route? The
  binding model already has `when`, so a per-binding switch is possible.

## 9. Sources

- Anthropic, Compaction overview / threshold / on-demand:
  <https://platform.claude.com/docs/en/build-with-claude/compaction>,
  <https://platform.claude.com/docs/en/build-with-claude/compaction-threshold>,
  <https://platform.claude.com/docs/en/build-with-claude/compaction-on-demand>
- Anthropic, Context editing:
  <https://platform.claude.com/docs/en/build-with-claude/context-editing>
- OpenAI, Compaction (server-side, `/responses/compact`, compaction items):
  <https://developers.openai.com/api/docs/guides/compaction>
- OpenRouter, Responses compaction pass-through caveat:
  <https://openrouter.ai/docs/api_reference/responses/compaction>
- LiteLLM, Claude Code context management and native compaction:
  <https://docs.litellm.ai/docs/claude_code_context_management>,
  <https://docs.litellm.ai/docs/auto_router/feature_history>
- OpenRouter, context compression (middle-out):
  <https://openrouter.ai/docs/guides/features/message-transforms>
- Claude Code, context window and gateway window mismatch:
  <https://code.claude.com/docs/en/context-window>,
  <https://code.claude.com/docs/en/llm-gateway-protocol>
- Claude Code, prompt caching behavior through gateways:
  <https://code.claude.com/docs/en/prompt-caching>
