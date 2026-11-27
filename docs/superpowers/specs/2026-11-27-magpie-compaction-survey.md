# Magpie's context compaction — implementation survey

Status: survey only. No code changes.
Date: 2026-11-27
Source: local mirror `/root/code/magpie`, HEAD `8f76b4568` (2026-11-27),
pulled from `e17b6cefc` before this review.

## 1. Verdict

Magpie has context compaction, but not as one gateway-side summarizer. It is
four cooperating mechanisms:

1. **Make the client compact at the right window** — write Claude Code's,
   Codex's and DSH's own compaction settings so the agent compacts the model it
   is actually routed to.
2. **Recognize the agent's compaction request and route it cheaply** — a
   routing rule can send the summarize call to a smaller model.
3. **For Codex, own the compaction when the provider cannot** — either relay
   the provider's native sealed compaction, or produce magpie's own summary
   item, with a fallback ladder and a failure guard.
4. **Deflect overflow** — skip routing members whose window is too small, shape
   overflow errors so the client compacts, and fit requests under a provider's
   byte cap by dropping old images.

The architectural choice that matters: **magpie does not re-summarize a
conversation per turn.** The compacted state lives in the client and comes back
as a compaction item or a summary message. The gateway only summarizes when the
client explicitly asks for a compaction.

## 2. Compaction-request detection and routing

`internal/gateway/compacting.go` classifies a request as an agent compacting its
conversation. It matches the system prompt or the last user message against a
table of known agent prompts (Claude Code, OpenCode, Pi, Gemini CLI, Qwen Code,
Minis, Kimi Code, Alma, Codex, DeepSeek Harness). Matching is bounded to the
first 2048 bytes (`compactLead`) so a quoted prompt deep in a memory or note
does not classify every turn as a compaction.

The flag feeds several decisions:

- `internal/provider/grouprule.go` has `Rule.Compact`: "the agent is compacting
  its conversation — which a cheaper, faster model can do in place of the one
  the conversation is on".
- `internal/gateway/rules.go` applies the first matching `Compact` rule on its
  own, not as the turn's decision, and skips candidate models whose known
  context is smaller than the request (a summary request is as large as the
  conversation). The smart-group template adds such a rule by default for its
  low model (`grouptemplate.go`).
- A compaction answered by a rule does not move affinity, the conversation's
  stick or the turn's size accounting (`gateway.go` `if hit == nil || !hit.Compact`).
- `internal/gateway/prefill.go` does not prefill a compaction request: a
  conversation ending with the assistant turn gets the "write the summary"
  line instead.
- Stats record it as `callKind=compact` (Codex's `x-openai-subagent: compact`,
  DSH's `x-deepseek-harness-compact` header, or the prompt match).

This is cheap, stateless and directly portable: no model call and no state, just
classification plus a routing decision.

## 3. Client-side window orchestration

Magpie is a desktop app, so it edits local agent configuration:

- **Claude Code**: sets `CLAUDE_CODE_MAX_CONTEXT_TOKENS` to the real window,
  `CLAUDE_CODE_AUTO_COMPACT_WINDOW` to `settings.WorkingWindow` (272000 by
  default; `FullContext` leaves it out), a per-model
  `modelSettings.<id>.autoCompactWindow` when Claude Desktop runs several models
  at one top-level window, and `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` for the trigger
  percentage (`internal/agent/claude.go`, `claude_budget.go`).
- **Codex**: writes `[features.async_compaction]` plus
  `model_async_compact_threshold_percent`, and
  `model_providers.<magpie>.capabilities.remote_compaction = "v2"`, so Codex's
  background compaction runs against magpie's provider
  (`internal/agent/codex_async.go`, `tune.go`). It only writes the table on
  Codex versions that read it; older ones get the bare boolean.
- **DSH**: writes its `compaction-basic` threshold (`internal/agent/dsh.go`).

This is why magpie rarely needs to compact for Claude Code or Codex: the client
does it, at the window magpie knows is correct. A server-side gateway like
cuttle cannot edit the client's files, so this mechanism is not directly
portable.

## 4. Codex: native pass-through or magpie-owned summary

Codex's Responses API compacts by appending `{"type":"compaction_trigger"}` and
expecting exactly one `compaction` item back. Magpie has two modes per provider
(`provider.Provider.NativeCompaction`, default **off**):

### Native

- Only for providers that carry Codex's compaction and speak Responses
  (`CarriesCompaction`): a Responses base URL, a ChatGPT account, GitHub
  Copilot's GPT models.
- The trigger goes as Codex sent it; the sealed item goes back as it came.
- The item is encrypted by the key or account that wrote it. `compactions.json`
  remembers `sha256(encrypted_content) → {who, provider, model, at}` for 30 days
  (1024 entries). Later requests carrying it are pinned to that writer; if it
  cannot be asked, the request is refused — never dropped, never sent to another
  provider to be refused, never replaced by a summary unasked.
- A routing group compacts natively only when every member can; otherwise
  magpie's portable summary is used.

### Magpie-owned

- `codexCompact` (`internal/gateway/codex_backend.go`) asks the model for a
  summary and wraps it as
  `encrypted_content = "magpie1:" + base64(summary)`, with Codex's own
  `summary_prefix.md` text; `internal/codexsummary` reads it back.
- Because only magpie can read `magpie1:`, a later request to a provider that
  cannot is rewritten: the compaction item becomes Codex's own summary user
  message ("Another language model started to solve this problem…"). OpenAI's
  own sealed items are passed through only to OpenAI.
- A summary ask offers no tools (`tools: []`, `additional_tools` removed), so
  the model cannot answer with a tool call instead of a summary.

### Failure ladder (the interesting engineering)

1. Ask normally.
2. If the endpoint is missing (404/405/501), an input item kind is refused, the
   developer/system roles are refused, the request is too large, or a stream
   broke: ask again with the conversation flattened to plain text (last 400,000
   characters).
3. If that fails too, times out (`compactWithin` = 4 minutes; Codex gives up at
   5), or the model writes no summary: **compact without a model** — keep the
   latest 80,000 characters of user messages plus the last reply, labelled as a
   local compaction.
4. Guard: after 3 consecutive failures of one conversation/model within 5
   minutes, answer the next request immediately with a 400 and ask no model
   until 5 minutes pass. Conversation identity is Codex's `prompt_cache_key`.
5. A streamed summary must arrive whole; a cut stream is not installed.

Also relays or emulates OpenAI's unary `POST /v1/responses/compact`
(`internal/gateway/responses_compact.go`): a key provider gets it relayed; a
ChatGPT/Copilot account has no such route, so magpie asks the equivalent
`/responses` trigger and gathers the result.

## 5. Overflow and size handling

- **Window-aware routing** (`roomy` in `fallback.go`): before sending, estimate
  the request (`bytes/4` over text, tool args and schemas) and leave out
  candidates whose known window is smaller; move a conversation that outgrows
  its member; ask such a member only as a last resort. The trace shows the
  request was passed over for its length.
- **Overflow errors are shaped for the client**: a too-long prompt is returned
  with the protocol's own words/fields (`context_length_exceeded` for OpenAI,
  `prompt is too long` for Anthropic, Gemini's shape), and for Codex it is sent
  inside the stream even before the stream began, because Codex only compacts on
  a streamed 413/`context_length_exceeded`, not on an HTTP status.
- **Byte-cap fitting** (`body_cap.go`): learns a provider's request-byte cap from
  a refusal, then drops the oldest images (replacing each with a text note) to
  3/4 of the cap. Text and the latest user images are kept. When that is not
  enough, the agent gets a 413 telling it to compact; Codex then retries the
  summary as text and finally compacts locally.

## 6. Sessions and observability

- Claude Code's compact boundary and Codex's `compacted` line are understood by
  the session readers: a migrated session starts from the last compaction and
  carries the post-compaction messages. Opaque/encrypted compactions are not
  carried across agents; only magpie's own readable summary is
  (`internal/sessions/carry_convert.go`, `codex_portable.go`).
- Strict affinity keeps a session's compaction on the same account (Claude Code
  compacts under the session's own id); a fork is found by hashing the history
  through the first answer. Compaction rule requests are exempt from moving the
  stick.
- `callKind=compact` is recorded for the requests view; DSH's
  `x-deepseek-harness-compact` marks a compaction even without a recognizable
  prompt.

## 7. What is portable to cuttle

**Cheap and high value**

- Compaction-request detection + a route/binding rule that sends it to a cheap
  model. Stateless; maybe a week with tests. Matches cuttle's existing
  `when: subagent` binding concept.
- Overflow-error shaping per protocol so Claude Code/Codex/OpenCode actually
  compact. Small; fixes a real gap when cuttle translates protocols.
- Window metadata on the compiled route (cuttle already parses
  `provider.Model.Context`, but `catalogModel` drops it) — prerequisite for both
  routing away from too-small nodes and any future compaction.

**Medium**

- A detection table for the agents cuttle actually serves, kept as data, with a
  lead bound like `compactLead`.
- "Skip nodes whose window is smaller than the estimate" — needs a cuttle-level
  candidate filter or ordering, which x's selector does not provide out of the
  box; the alternative is to return a clear overflow error (above).

**Expensive / not worth it for cuttle now**

- Synthetic `magpie1:`-style compaction items: only meaningful for Responses
  clients that expect a `compaction` item (Codex), and they need the whole
  route/native-writer pinning machinery. Cuttle's clients are mostly Claude
  Code; its converter has no compaction item model.
- The full failure ladder, plain-text re-ask, local summary, and guard: proven
  and valuable, but they exist because Codex asks for a summary of the whole
  conversation and cannot proceed without one. That is a larger product
  commitment than "compress when too long".
- Editing client config files — magpie is a desktop app; cuttle is a server.

## 8. Numbers worth remembering

| Item | Value |
| --- | --- |
| Prompt-match lead | 2048 bytes |
| Default working window | 272,000 tokens |
| Codex summary deadline | 4 minutes (Codex gives up at 5) |
| Failure guard | 3 consecutive failures / 5 minutes |
| Plain-text summary input cap | 400,000 chars (newest kept) |
| Local summary cap | 80,000 chars of user messages |
| Sealed-writer memory | 30 days, 1024 items, `compactions.json` |
| Magpie compaction item | `magpie1:` + base64(summary) |
| Commit subjects containing "compact" since 2026-08-01 | ~468 (maturity proxy, not all feature commits) |

## 9. Sources

- `internal/gateway/compacting.go` — detection table and lead bound.
- `internal/gateway/rules.go`, `internal/provider/grouprule.go`,
  `internal/provider/grouptemplate.go` — `Rule.Compact` routing.
- `internal/agent/claude.go`, `internal/agent/claude_budget.go`,
  `internal/agent/codex_async.go`, `internal/agent/tune.go`,
  `internal/agent/dsh.go` — client-side window orchestration.
- `internal/gateway/native_compaction.go`, `internal/codexsummary/`,
  `internal/gateway/codex_backend.go` (`codexCompact`, `plainCompact`,
  `localSummary`), `internal/gateway/codex_compact_guard.go`,
  `internal/gateway/responses_compact.go` — Codex compaction.
- `internal/gateway/body_cap.go`, `internal/gateway/fallback.go` (`roomy`),
  `docs/subsystems/gateway-routing.md` — overflow and byte-cap handling.
- `docs/subsystems/gateway-sessions.md` — compaction boundaries in session
  carry and fork tracking.
