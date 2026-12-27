package stats

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-gost/core/logger"
	"github.com/go-gost/core/recorder"
	xlogger "github.com/go-gost/x/logger"
	xrecorder "github.com/go-gost/x/recorder"

	"github.com/ginuerzh/cuttle/internal/agent"
	"github.com/ginuerzh/cuttle/internal/capture"
	"github.com/ginuerzh/cuttle/internal/toolaudit"
)

// Recorder implements core/recorder.Recorder for the forward handler.
type Recorder struct {
	store   *Store
	facts   *Facts
	log     logger.Logger
	capture *capture.Manager
}

// recordedAttempt, recordedHTTP and recordedAttemptHost decode the discarded
// attempts an upstream retry leaves in the recorder payload. The mapping is
// local on purpose: cuttle is pinned to an x version whose recorder package has
// no attempt type, and a payload from an older x simply has no http.attempts.
type recordedAttempt struct {
	Attempt        int                 `json:"attempt"`
	Node           string              `json:"node"`
	StatusCode     int                 `json:"statusCode"`
	Error          string              `json:"error,omitempty"`
	DurationMS     int64               `json:"durationMs"`
	BytesIn        int64               `json:"bytesIn"`
	BytesOut       int64               `json:"bytesOut"`
	ResponseHeader map[string][]string `json:"responseHeader,omitempty"`
	ResponseBody   []byte              `json:"responseBody,omitempty"`
}

type recordedHTTP struct {
	Attempts []recordedAttempt `json:"attempts"`
}

type recordedAttemptHost struct {
	HTTP *recordedHTTP `json:"http"`
}

// decodeAttempts maps the recorded attempts onto the parent request, falling
// back to its route, node and provider for any component an attempt did not
// name.
func decodeAttempts(req Request, b []byte, headersEnabled bool, headerNames []string) []Attempt {
	var host recordedAttemptHost
	if err := json.Unmarshal(b, &host); err != nil || host.HTTP == nil || len(host.HTTP.Attempts) == 0 {
		return nil
	}
	out := make([]Attempt, 0, len(host.HTTP.Attempts))
	for _, a := range host.HTTP.Attempts {
		route, provider, node := parseNodeName(a.Node)
		if route == "" {
			route = req.Route
		}
		if provider == "" {
			provider = req.Provider
		}
		if node == "" {
			node = req.Node
		}
		msg := firstNonEmpty(a.Error, attemptMessage(a.ResponseBody))
		var responseHeaders map[string]string
		if headersEnabled {
			responseHeaders = captureHeaders(http.Header(a.ResponseHeader), headerNames)
		}
		out = append(out, Attempt{
			RequestID:       req.ID,
			Attempt:         a.Attempt,
			TS:              req.TS,
			Route:           route,
			Node:            node,
			Provider:        provider,
			GatewayKey:      req.GatewayKey,
			Status:          a.StatusCode,
			Error:           msg,
			ErrorClass:      ClassifyError(a.StatusCode, msg, ""),
			DurationMS:      a.DurationMS,
			BytesIn:         a.BytesIn,
			BytesOut:        a.BytesOut,
			ResponseHeaders: responseHeaders,
			BodyPreview:     string(a.ResponseBody),
		})
	}
	return out
}

// NewRecorder creates a recorder that writes one request row per call.
func NewRecorder(store *Store, facts *Facts, log logger.Logger, captureMgr *capture.Manager) *Recorder {
	if log == nil {
		log = xlogger.Nop()
	}
	return &Recorder{store: store, facts: facts, log: log, capture: captureMgr}
}

// Record implements recorder.Recorder.
// parseNodeName splits <route>/<provider>/<node>[/<key>].
func parseNodeName(name string) (route, provider, node string) {
	parts := strings.Split(name, "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", name, ""
	}
	if len(parts) == 1 {
		return "", parts[0], ""
	}
	route, provider = parts[0], parts[1]
	if len(parts) >= 3 {
		node = parts[2]
	}
	return route, provider, node
}

// captureHasBody reports whether c carries any body preview. It is the
// single has_body definition: PutCapture stores it and Record uses it to
// decide whether a capture with no headers is still worth keeping.
func captureHasBody(c *capture.Capture) bool {
	return c.RequestOriginal != "" || c.RequestRewritten != "" ||
		c.ResponseOriginal != "" || c.ResponseRewritten != "" ||
		c.SSEFirstOriginal != "" || c.SSEFirstRewritten != "" ||
		c.SSELastOriginal != "" || c.SSELastRewritten != ""
}

func (r *Recorder) Record(ctx context.Context, b []byte, opts ...recorder.RecordOption) error {
	if r == nil || r.store == nil {
		return nil
	}

	var ro xrecorder.HandlerRecorderObject
	if err := json.Unmarshal(b, &ro); err != nil {
		return err
	}

	status := 0
	if ro.HTTP != nil {
		status = ro.HTTP.StatusCode
	}
	route, provider, node := parseNodeName(ro.Node)
	req := Request{
		ID:         ro.SID,
		SID:        ro.SID,
		TS:         ro.Time,
		Provider:   provider,
		Route:      route,
		Node:       node,
		Status:     status,
		Error:      ro.Err,
		DurationMS: ro.Duration.Milliseconds(),
		BytesIn:    ro.InputBytes,
		BytesOut:   ro.OutputBytes,
		Retries:    ro.Retries,
	}
	req.URI, req.Method, req.ClientIP, req.UserAgent, req.Upstream = requestContext(&ro)
	clientHeaders := clientRequestHeaders(&ro)
	req.SubagentSource, req.Subagent = agent.Classify(clientHeaders)
	req.ConversationID, req.AgentID = agent.SessionIdentity(clientHeaders)
	req.GatewayKey = GatewayKeyIDFromContext(ctx)
	if req.ID == "" {
		req.ID = fmt.Sprintf("%d", time.Now().UnixNano())
	}

	var fact Fact
	if f, ok := r.facts.Take(ro.SID); ok {
		fact = f
		if fact.Provider != "" {
			req.Provider = fact.Provider
		}
		req.Protocol = fact.Protocol
		req.InboundProtocol = fact.InboundProtocol
		req.ErrorStage = fact.ErrorStage
		req.ErrorDirection = fact.ErrorDirection
		req.SSEPhase = fact.SSEPhase
		req.EventIndex = fact.EventIndex
		req.ClientModel = fact.ClientModel
		req.Model = fact.Model
		req.Effort = fact.Effort
		req.InputTokens = int64(fact.InputTokens)
		req.OutputTokens = int64(fact.OutputTokens)
		req.CachedTokens = int64(fact.CachedTokens)
		req.Stream = fact.Stream
		if fact.Stream && !fact.FirstResponseAt.IsZero() {
			ttft := fact.FirstResponseAt.Sub(ro.Time)
			if ttft < 0 {
				ttft = 0
			}
			if ttft > ro.Duration {
				ttft = ro.Duration
			}
			req.TTFTMS = ttft.Milliseconds()
		}
		req.FinishReason = fact.FinishReason
		req.ToolAuditState = fact.ToolAuditState
		req.SawDone = fact.SawDone
		if req.Error == "" && fact.UpstreamError != "" {
			req.Error = fact.UpstreamError
		}
		if !req.Subagent && fact.ConversationTitle != "" {
			req.ConversationTitle = fact.ConversationTitle
		}
	}
	if fact.GenParams != "" {
		req.GenParams = fact.GenParams
	}
	if fact.ContentCounts != "" {
		req.ContentCounts = fact.ContentCounts
	}
	if fact.SystemSHA256 != "" {
		req.SystemSHA256 = fact.SystemSHA256
		req.SystemTokens = int64(fact.SystemTokens)
	}
	req.CacheWriteTokens = int64(fact.CacheWriteTokens)
	req.ReasoningTokens = int64(fact.ReasoningTokens)
	if req.ToolAuditState == "" {
		req.ToolAuditState = toolaudit.AuditStateUnavailable
	}
	req.ErrorClass = ClassifyError(req.Status, req.Error, req.ErrorStage)
	req.ClientStatus = req.Status
	if req.ClientStatus == 0 && req.Error != "" {
		// The forward handler writes a 502 when the upstream produced no
		// response at all; record what the client actually saw.
		req.ClientStatus = 502
	}
	req.Truncated = isTruncation(strings.ToLower(req.Error)) ||
		(req.Stream && req.Error == "" && req.Status == 200 && !req.SawDone && req.FinishReason == "")
	var snap capture.PolicySnapshot
	var cap *capture.Capture
	if r.capture != nil {
		snap = r.capture.PolicySnapshot()
		if c, ok := r.capture.Finish(req.SID); ok {
			cap = c
		} else if snap.HeadersEnabled {
			// No body-capture session: synthesise a headers-only capture so
			// every recorded request carries a snapshot from header upward.
			cap = &capture.Capture{Reason: "mode:" + snap.Mode, Origin: snap.Mode, CreatedAt: time.Now()}
		}
	}
	// Capture attempt headers whenever global headers are enabled or an
	// on-demand capture rule fired for this request.
	req.Attempts = decodeAttempts(req, b, snap.HeadersEnabled || cap != nil, snap.HeaderNames)

	failed := req.Status >= 400 || req.Error != ""
	if cap != nil && cap.OnError && !failed {
		// Errors mode, success: keep the header snapshot, drop the bodies and
		// with them any claim that SSE frames were retained.
		cap = &capture.Capture{Reason: cap.Reason, Origin: cap.Origin, CreatedAt: cap.CreatedAt}
	}
	if cap != nil && ro.HTTP != nil {
		budget := newHeaderBudget()
		cap.RequestHeaders = budget.capture(clientRequestHeaders(&ro), snap.HeaderNames)
		cap.RequestHeadersForwarded = budget.capture(ro.HTTP.Request.Header, snap.HeaderNames)
		if ro.HTTP.OriginalResponse != nil {
			cap.ResponseHeadersOriginal = budget.capture(ro.HTTP.OriginalResponse.Header, snap.HeaderNames)
		}
		cap.ResponseHeaders = budget.capture(ro.HTTP.Response.Header, snap.HeaderNames)
		if budget.truncated {
			cap.TruncatedFields = append(cap.TruncatedFields, capture.FieldHeaderSnapshot)
		}
	}
	if cap != nil && !captureHasBody(cap) &&
		len(cap.RequestHeaders) == 0 && len(cap.RequestHeadersForwarded) == 0 &&
		len(cap.ResponseHeadersOriginal) == 0 && len(cap.ResponseHeaders) == 0 {
		cap = nil
	}

	built := buildToolCallRows(req, fact)
	if fact.AuditEvidence != nil {
		if req.Truncated || ctx.Err() != nil {
			fact.AuditEvidence.Gap("tool_stream_interrupted")
		}
		req.AuditEvidence, _ = json.Marshal(fact.AuditEvidence)
	}
	// The forwarder records a disconnected stream with its original context.
	// Give completed siblings and the gap a bounded chance to reach SQLite.
	if ctx.Err() != nil && fact.AuditEvidence != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
	}
	if err := r.store.Insert(ctx, req); err != nil {
		r.log.Errorf("stats: insert %s: %v", req.ID, err)
		return err
	}
	if len(built) > 0 {
		if err := r.store.PutToolCalls(ctx, toolCallRows(built)); err != nil {
			r.log.Errorf("stats: tool calls %s: %v", req.ID, err)
		} else if req.ConversationID != "" {
			for _, b := range built {
				if b.hasCall {
					r.facts.MarkToolAuditCall(req.ConversationID, b.row.CallID)
				}
				if b.hasResult {
					r.facts.MarkToolAuditResult(req.ConversationID, b.row.CallID)
				}
			}
		}
	}
	if req.ConversationID != "" && req.ConversationTitle != "" && r.facts != nil {
		r.facts.MarkConversationTitled(req.ConversationID)
	}
	if cap != nil {
		if err := r.store.PutCapture(ctx, req.ID, cap); err != nil {
			r.log.Errorf("stats: capture %s: %v", req.ID, err)
		}
	}
	return nil
}
