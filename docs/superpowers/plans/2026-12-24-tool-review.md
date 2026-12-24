# Claude Code tool review

## Plan

1. Resolve the target protocol even if the client and target model names match.
2. Separate transcript history from the calls emitted by the current message.
3. Preserve native decisions and review complete pending calls by exact ID.
4. Test streaming, ordinary responses, provider conversion, caller policy and error handling.

## Implementation record

- Use the resolver protocol for identical, case-only and aliased model names (ginuerzh/llm-api-converter#2). Removed the temporary v0.8.2 model map.
- Native Anthropic targets default to passthrough. Route overrides still take precedence. Other protocols strip the paired beta token and request field.
- Classifier mode now parses the array request, collects client-facing tool blocks including SSE fragments, and sends one batch of complete calls. Defective calls and missing verdicts cannot obtain approval. Existing native decisions take precedence.
- Added optional per-route gateway key controls and per-caller budgets. See the configuration reference for restart semantics and data handling.
- Exercise a fixed-length Chat Completions stream through conversion and classification (go-gost/x#180). Verify HTTP/1.1 framing, the client tool ID, the verdict and one final message_stop.

## Verification

Upgrade both modules together and commit go.mod and go.sum together. Confirm both selected versions with `GOWORK=off go list -mod=readonly -m github.com/ginuerzh/llm-api-converter github.com/go-gost/x`. Run the web build, Go build, vet and full Go tests in the repository root with GOWORK=off. Run the focused race suite on config, safeguards, rewriter and gateway. TestAutoReview and TestReviewConvertedChat exercise the gateway against local HTTP servers. They require no live provider credentials. Client eligibility and live Anthropic review require separate deployment checks.
