// Package rewriter adapts engine.Engine to core/rewriter.Rewriter so gost's
// node-level body rewrites can run in-process.
package rewriter

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-gost/core/logger"
	corerewriter "github.com/go-gost/core/rewriter"
	xctx "github.com/go-gost/x/ctx"
	xlogger "github.com/go-gost/x/logger"

	"github.com/ginuerzh/cuttle/internal/agent"
	"github.com/ginuerzh/cuttle/internal/capture"
	"github.com/ginuerzh/cuttle/internal/effort"
	"github.com/ginuerzh/cuttle/internal/safeguards"
	"github.com/ginuerzh/cuttle/internal/toolaudit"

	"github.com/ginuerzh/llm-api-converter/engine"
)

// Sink receives per-request facts observed by the engine.
type Sink interface {
	Add(sid, provider, protocol string, res engine.Result)
	AddInboundProtocol(sid, protocol string)
	AddRewriteError(sid, stage, direction, ssePhase string, eventIndex int)
	AddUpstreamError(sid, message, typ string)
	AddStreamState(sid, finishReason string, sawDone bool)
	MarkFirstResponse(sid string, at time.Time)
	AddConversationTitle(sid, title string)
	HasConversationTitle(sid string) bool
	IsConversationTitled(conversationID string) bool
	AddToolAudit(sid string, f toolaudit.Facts)
	AddToolAuditState(sid, state string)
	AddUsageDetails(sid string, cacheWrite, reasoning int)
	HasToolAuditCall(scope, callID string) bool
	HasToolAuditResult(scope, callID string) bool
	MarkToolAuditCall(scope, callID string)
	MarkToolAuditResult(scope, callID string)
}

// Options configures one route-scoped body rewriter.
type Options struct {
	Provider    string
	Protocol    string
	Route       string
	Node        string
	TargetModel string
	// MaxOutputTokens caps oversized output-token fields on requests; 0 disables it.
	MaxOutputTokens int
	// ContextLimit is the target model's catalog context window; 0 means unknown.
	ContextLimit int
	// UpstreamEfforts lists the effort levels the target model accepts; nil
	// means the catalog reported no level metadata.
	UpstreamEfforts []string
	// DropStopSequences removes the request's stop-sequence field because the
	// target model is served only through the Responses API, whose shim rejects
	// it. It never affects response bodies or count_tokens requests.
	DropStopSequences bool
	// StripSafeguards removes the top-level safeguards field on requests so it
	// stays paired with stripping dangerous-tool-use-2026-09-03 from
	// anthropic-beta.
	StripSafeguards bool
	// SafeguardsClassifier runs external dangerous-tool-use reviews when a
	// request carries safeguards. Nil disables classifier evaluation.
	SafeguardsClassifier safeguards.Classifier
	SafeguardsLimits     safeguards.Limits
	SafeguardsStore      *safeguards.Store
	// ConversationTitle enables redacted first-turn user title extraction.
	ConversationTitle bool
	// ToolAudit enables structured tool-call and audit-fact extraction.
	ToolAudit bool
	Sink      Sink
	Capture   *capture.Manager
	Logger    logger.Logger
}

// Rewriter is an in-process core/rewriter.Rewriter backed by an engine.
type Rewriter struct {
	eng  *engine.Engine
	opts Options
}

// New creates a Rewriter.
func New(eng *engine.Engine, opts Options) *Rewriter {
	if opts.Logger == nil {
		opts.Logger = xlogger.Nop()
	}
	return &Rewriter{eng: eng, opts: opts}
}

// Rewrite implements core/rewriter.Rewriter.
func (r *Rewriter) Rewrite(ctx context.Context, b []byte, opts ...corerewriter.RewriteOption) ([]byte, error) {
	var ro corerewriter.RewriteOptions
	for _, opt := range opts {
		opt(&ro)
	}

	md, _ := ro.Metadata.(map[string]any)
	meta := engine.Meta{
		SID:        stringValue(md["sid"]),
		Direction:  stringValue(md["direction"]),
		URI:        stringValue(md["uri"]),
		SSEPhase:   stringValue(md["sse_phase"]),
		EventIndex: intValue(md["event_index"]),
	}
	attempt := intValue(md["attempt"])
	isRequest := strings.EqualFold(meta.Direction, "request")
	ceiling := effort.Ceiling(r.opts.UpstreamEfforts)
	clientEffort := requestEffort(meta.Direction, b)
	original := b
	inbound := inboundProtocol(meta.URI)
	if inbound != "" && r.opts.Sink != nil {
		r.opts.Sink.AddInboundProtocol(meta.SID, inbound)
	}
	if meta.Direction == "request" && r.opts.Protocol == "anthropic" && r.opts.TargetModel != "" && isCountTokensURI(meta.URI) {
		b = replaceModelField(b, r.opts.TargetModel)
	}
	convID := agent.ConversationIDFromClientID(string(xctx.ClientIDFromContext(ctx)))
	if isRequest && r.opts.ConversationTitle && r.opts.Sink != nil && !isCountTokensURI(meta.URI) &&
		!r.opts.Sink.HasConversationTitle(meta.SID) &&
		(convID == "" || !r.opts.Sink.IsConversationTitled(convID)) {
		if title := extractConversationTitle(meta.URI, original); title != "" {
			r.opts.Sink.AddConversationTitle(meta.SID, title)
		}
	}
	if isRequest && r.opts.Sink != nil {
		state := toolaudit.AuditStateOff
		if isCountTokensURI(meta.URI) {
			state = toolaudit.AuditStateSkipped
		} else if r.opts.ToolAudit {
			state = toolaudit.AuditStateOK
		}
		r.opts.Sink.AddToolAuditState(meta.SID, state)
	}
	if isRequest && r.opts.ToolAudit && r.opts.Sink != nil && !isCountTokensURI(meta.URI) {
		r.extractToolAuditRequest(meta, original, convID)
	}
	if isRequest && r.opts.SafeguardsClassifier != nil && r.opts.SafeguardsStore != nil && !isCountTokensURI(meta.URI) {
		if rc, ok := safeguards.Extract(original, r.opts.SafeguardsLimits); ok {
			r.opts.SafeguardsStore.Put(meta.SID, rc)
		}
	}
	if isRequest && r.opts.StripSafeguards && !isCountTokensURI(meta.URI) {
		if stripped, ok := stripSafeguardsField(b); ok {
			b = stripped
		}
	}
	if isRequest && !isCountTokensURI(meta.URI) {
		b = r.clampRequestEffort(meta, b, ceiling, clientEffort)
	}

	if strings.EqualFold(meta.Direction, "response") &&
		meta.SSEPhase != "" &&
		!strings.EqualFold(meta.SSEPhase, "end") &&
		r.opts.Sink != nil {
		r.opts.Sink.MarkFirstResponse(meta.SID, time.Now())
	}

	res, err := r.eng.Rewrite(ctx, b, meta)
	if strings.EqualFold(meta.Direction, "response") && r.opts.Sink != nil {
		if message, typ := extractErrorSummary(b); message != "" {
			r.opts.Sink.AddUpstreamError(meta.SID, message, typ)
		}
		if meta.SSEPhase != "" {
			if reason, done := extractStreamState(b); reason != "" || done {
				r.opts.Sink.AddStreamState(meta.SID, reason, done)
			}
		} else if len(b) > 0 {
			// A non-streaming response arrives as one body with no SSE phase,
			// so it used to be skipped entirely and the row kept an empty
			// finish_reason even though the body carries one.
			if reason, _ := extractStreamState(b); reason != "" {
				r.opts.Sink.AddStreamState(meta.SID, reason, false)
			}
		}
		if strings.EqualFold(meta.SSEPhase, "end") {
			// The end phase carries no upstream body; a stream that reached it
			// was delivered whole, so record the terminal even when the
			// upstream never sent an explicit finish marker.
			r.opts.Sink.AddStreamState(meta.SID, "", true)
		}
		if r.opts.ToolAudit && !isCountTokensURI(meta.URI) {
			if u := toolaudit.ExtractUsage(b); u.HasAny() {
				r.opts.Sink.AddUsageDetails(meta.SID, u.CacheWrite, u.Reasoning)
			}
		}
	}
	if err != nil {
		r.captureRewrite(meta, original, nil, res, attempt)
		stage := rewriteStage(meta.Direction, meta.SSEPhase)
		if r.opts.Sink != nil {
			r.opts.Sink.AddRewriteError(meta.SID, stage, meta.Direction, meta.SSEPhase, meta.EventIndex)
		}
		r.opts.Logger.WithFields(map[string]any{
			"sid":              meta.SID,
			"route":            r.opts.Route,
			"node":             r.opts.Node,
			"provider":         r.opts.Provider,
			"inbound_protocol": inbound,
			"protocol":         r.opts.Protocol,
			"error_stage":      stage,
			"direction":        meta.Direction,
			"uri":              meta.URI,
			"sse_phase":        meta.SSEPhase,
			"event_index":      meta.EventIndex,
		}).Errorf("rewrite %s: %v", meta.Direction, err)
		return original, err
	}
	if isRequest && !isCountTokensURI(meta.URI) {
		res.Data = r.clampRequestEffort(meta, res.Data, ceiling, clientEffort)
	}
	if strings.EqualFold(meta.Direction, "response") && meta.SSEPhase == "" {
		if shaped := shapeOverflow(res.Data, inbound, r.opts.ContextLimit); shaped != nil {
			res.Data = shaped
		}
	}
	if strings.EqualFold(meta.Direction, "response") && r.opts.SafeguardsClassifier != nil && r.opts.SafeguardsStore != nil && !isCountTokensURI(meta.URI) {
		if meta.SSEPhase == "" {
			if rc := r.opts.SafeguardsStore.Take(meta.SID); rc != nil {
				verdict := r.opts.SafeguardsClassifier.Evaluate(ctx, rc)
				if injected, ok := safeguards.InjectNonStreaming(res.Data, verdict); ok {
					res.Data = injected
				}
			}
		} else if safeguards.IsMessageDelta(res.Data) {
			if rc := r.opts.SafeguardsStore.Take(meta.SID); rc != nil {
				verdict := r.opts.SafeguardsClassifier.Evaluate(ctx, rc)
				if injected, ok := safeguards.InjectMessageDelta(res.Data, verdict); ok {
					res.Data = injected
				}
			}
		} else if strings.EqualFold(meta.SSEPhase, "end") {
			// Ensure contexts are released even if the stream ended without message_delta.
			_ = r.opts.SafeguardsStore.Take(meta.SID)
		}
	}
	if strings.EqualFold(meta.Direction, "request") && r.opts.MaxOutputTokens > 0 && !isCountTokensURI(meta.URI) {
		clamped, err := clampMaxTokens(res.Data, r.opts.Protocol, r.opts.MaxOutputTokens)
		if err != nil {
			r.opts.Logger.WithFields(map[string]any{
				"sid":       meta.SID,
				"route":     r.opts.Route,
				"node":      r.opts.Node,
				"provider":  r.opts.Provider,
				"protocol":  r.opts.Protocol,
				"direction": meta.Direction,
				"uri":       meta.URI,
			}).Debugf("clamp max tokens: %v", err)
		} else {
			res.Data = clamped
		}
	}
	if strings.EqualFold(meta.Direction, "request") && r.opts.DropStopSequences && !isCountTokensURI(meta.URI) {
		dropped, field := dropStopSequences(res.Data, r.opts.Protocol)
		if field != "" {
			res.Data = dropped
			r.opts.Logger.WithFields(map[string]any{
				"sid":      meta.SID,
				"route":    r.opts.Route,
				"node":     r.opts.Node,
				"provider": r.opts.Provider,
				"protocol": r.opts.Protocol,
				"uri":      meta.URI,
				"field":    field,
			}).Debugf("drop %s: the target model is served through the Responses API", field)
		}
	}
	r.captureRewrite(meta, original, res.Data, res, attempt)
	if strings.EqualFold(meta.Direction, "response") && r.opts.ToolAudit && r.opts.Sink != nil && !isCountTokensURI(meta.URI) {
		// Read the client-facing body so response-side call ids match what the
		// client replays in the next turn's request history.
		if calls := toolaudit.ExtractResponseCalls(res.Data, meta.SSEPhase); len(calls) > 0 {
			r.opts.Sink.AddToolAudit(meta.SID, toolaudit.Facts{Calls: calls})
		}
	}
	if clientEffort != "" {
		res.Effort = clientEffort
	}
	if r.opts.Sink != nil {
		r.opts.Sink.Add(meta.SID, r.opts.Provider, r.opts.Protocol, res)
	}
	return res.Data, nil
}

func (r *Rewriter) clampRequestEffort(meta engine.Meta, body []byte, ceiling, clientEffort string) []byte {
	clamped, changes, err := clampEffortDetails(body, ceiling)
	if err != nil {
		r.opts.Logger.WithFields(map[string]any{
			"sid":   meta.SID,
			"route": r.opts.Route,
			"node":  r.opts.Node,
		}).Debugf("clamp effort: %v", err)
		return body
	}
	if len(changes) == 0 {
		return body
	}
	r.opts.Logger.WithFields(map[string]any{
		"sid":           meta.SID,
		"route":         r.opts.Route,
		"node":          r.opts.Node,
		"client_effort": clientEffort,
		"changes":       changes,
	}).Debugf("clamp effort")
	return clamped
}

func (r *Rewriter) extractToolAuditRequest(meta engine.Meta, body []byte, convID string) {
	f := toolaudit.ExtractRequest(meta.URI, body)
	filtered := toolaudit.Facts{
		GenParams:     f.GenParams,
		ContentCounts: f.ContentCounts,
		SystemSHA256:  f.SystemSHA256,
		SystemTokens:  f.SystemTokens,
	}
	// Conversationless requests have no scope to deduplicate across turns;
	// the seen sets stay untouched and the per-request PK upsert keeps rows
	// idempotent.
	for _, c := range f.Calls {
		if convID != "" && r.opts.Sink.HasToolAuditCall(convID, c.CallID) {
			continue
		}
		filtered.Calls = append(filtered.Calls, c)
	}
	for _, res := range f.Results {
		if convID != "" && r.opts.Sink.HasToolAuditResult(convID, res.CallID) {
			continue
		}
		filtered.Results = append(filtered.Results, res)
	}
	if filtered.HasAny() {
		r.opts.Sink.AddToolAudit(meta.SID, filtered)
	}
}

func (r *Rewriter) captureRewrite(meta engine.Meta, original, rewritten []byte, res engine.Result, attempt int) {
	if r.opts.Capture == nil || meta.SID == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(meta.Direction), "request") {
		model := res.ClientModel
		if model == "" {
			model = requestModel(meta.URI, original)
		}
		if _, ok := r.opts.Capture.Start(meta.SID, r.opts.Route, r.opts.Node, r.opts.Provider, model); !ok {
			return
		}
		r.opts.Capture.Offer(meta.SID, "request", original, rewritten, "", 0, attempt)
		return
	}
	r.opts.Capture.Offer(meta.SID, "response", original, rewritten, meta.SSEPhase, meta.EventIndex, attempt)
}

// requestEffort returns the explicit effort level on a request body, preserving
// levels such as xhigh and max that the engine normalizes into a band for
// routing. Stats show the level the client actually selected.
func requestEffort(direction string, body []byte) string {
	if !strings.EqualFold(strings.TrimSpace(direction), "request") || len(body) == 0 {
		return ""
	}
	var v struct {
		ReasoningEffort string `json:"reasoning_effort"`
		Reasoning       struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
		GenerationConfig struct {
			ThinkingConfig struct {
				ThinkingLevel string `json:"thinkingLevel"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return ""
	}
	for _, s := range []string{
		v.ReasoningEffort,
		v.Reasoning.Effort,
		v.OutputConfig.Effort,
		v.GenerationConfig.ThinkingConfig.ThinkingLevel,
	} {
		if level := effortLevel(s); level != "" {
			return level
		}
	}
	return ""
}

// effortLevel normalizes an explicit effort string. "minimal" is an OpenAI
// level below "low" and stays reported as low, matching the engine band.
func effortLevel(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minimal", "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	case "xhigh":
		return "xhigh"
	case "max":
		return "max"
	}
	return ""
}

func requestModel(uri string, body []byte) string {
	var v struct {
		Model string `json:"model"`
	}
	if len(body) > 0 && json.Unmarshal(body, &v) == nil && v.Model != "" {
		return v.Model
	}
	const prefix = "/v1beta/models/"
	if i := strings.Index(uri, prefix); i >= 0 {
		rest := uri[i+len(prefix):]
		if j := strings.IndexByte(rest, ':'); j > 0 {
			return rest[:j]
		}
	}
	return ""
}

func inboundProtocol(uri string) string {
	if i := strings.IndexByte(uri, '?'); i >= 0 {
		uri = uri[:i]
	}
	switch {
	case uri == "/v1/chat/completions":
		return "openai-chat"
	case uri == "/v1/responses":
		return "openai-responses"
	case uri == "/v1/messages":
		return "anthropic"
	case uri == "/v1/messages/count_tokens":
		return "anthropic"
	case strings.HasPrefix(uri, "/v1beta/models/"):
		return "gemini"
	default:
		return ""
	}
}

// isCountTokensURI reports the Anthropic token-counting path, ignoring a query
// string.
func isCountTokensURI(uri string) bool {
	if i := strings.IndexByte(uri, '?'); i >= 0 {
		uri = uri[:i]
	}
	return uri == "/v1/messages/count_tokens"
}

// replaceModelField replaces only the top-level model field. The body is
// returned unchanged when it is not JSON, has no model field, or the target
// model is empty.
func replaceModelField(body []byte, model string) []byte {
	if len(body) == 0 || model == "" {
		return body
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return body
	}
	if _, ok := raw["model"]; !ok {
		return body
	}
	v, err := json.Marshal(model)
	if err != nil {
		return body
	}
	raw["model"] = v
	out, err := json.Marshal(raw)
	if err != nil {
		return body
	}
	return out
}

func rewriteStage(direction, ssePhase string) string {
	if strings.EqualFold(strings.TrimSpace(direction), "request") {
		return "request_rewrite"
	}
	if strings.TrimSpace(ssePhase) != "" {
		return "stream_rewrite"
	}
	return "response_rewrite"
}

func stringValue(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	case fmt.Stringer:
		return t.String()
	}
	return ""
}

func intValue(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}
