package stats

import (
	"context"
	"database/sql"
	"time"
)

// ToolCall is one extracted tool invocation stored in request_tool_calls.
type ToolCall struct {
	ResultCallID         string `json:"resultCallId,omitempty"`
	Scope                string `json:"-"`
	ResponseOrdinal      int    `json:"responseOrdinal,omitempty"`
	ArgumentsFingerprint string `json:"-"`
	ResultFingerprint    string `json:"-"`
	ResultStatus         string `json:"resultStatus,omitempty"`
	CallID               string `json:"callId"`
	RequestID            string `json:"requestId"`
	ConversationID       string `json:"conversationId,omitempty"`
	AgentID              string `json:"agentId,omitempty"`
	ToolName             string `json:"toolName"`
	Arguments            string `json:"arguments,omitempty"`
	ArgumentsTruncated   bool   `json:"argumentsTruncated,omitempty"`
	Result               string `json:"result,omitempty"`
	ResultTruncated      bool   `json:"resultTruncated,omitempty"`
	ResultRequestID      string `json:"resultRequestId,omitempty"`
	IsError              bool   `json:"isError,omitempty"`
	Pairing              string `json:"pairing,omitempty"`
	// Source is the call provenance: "response" when the call was extracted
	// from the response, "request" when it arrived in the request, and ""
	// for legacy rows written before the column existed.
	Source string    `json:"source,omitempty"`
	TS     time.Time `json:"ts"`
}

// PutToolCalls upserts tool-call rows. The first observation wins for the call
// identity fields and the source provenance; a later observation fills in the
// result when it was absent.
func (s *Store) PutToolCalls(ctx context.Context, calls []ToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range calls {
		ts := c.TS
		if ts.IsZero() {
			ts = time.Now()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO request_tool_calls
			(scope, call_id, request_id, conversation_id, agent_id, tool_name, arguments,
			 arguments_truncated, result, result_truncated, result_request_id, is_error, pairing, source, ts,
			response_ordinal, arguments_fingerprint, result_fingerprint, result_status)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,0),NULLIF(?,''),NULLIF(?,''),NULLIF(?,''))
			ON CONFLICT(scope, call_id) DO UPDATE SET
				tool_name = CASE WHEN request_tool_calls.tool_name = '' THEN excluded.tool_name ELSE request_tool_calls.tool_name END,
				arguments = CASE WHEN request_tool_calls.arguments = '' THEN excluded.arguments ELSE request_tool_calls.arguments END,
				arguments_fingerprint = CASE WHEN request_tool_calls.arguments = '' THEN excluded.arguments_fingerprint ELSE request_tool_calls.arguments_fingerprint END,
				arguments_truncated = CASE WHEN request_tool_calls.arguments = '' THEN excluded.arguments_truncated ELSE request_tool_calls.arguments_truncated END,
				pairing = CASE WHEN request_tool_calls.pairing = '' THEN excluded.pairing ELSE request_tool_calls.pairing END,
				result = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.result ELSE request_tool_calls.result END,
				result_fingerprint = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.result_fingerprint ELSE request_tool_calls.result_fingerprint END,
				result_status = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.result_status ELSE request_tool_calls.result_status END,
				result_truncated = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.result_truncated ELSE request_tool_calls.result_truncated END,
				result_request_id = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.result_request_id ELSE request_tool_calls.result_request_id END,
				is_error = CASE WHEN request_tool_calls.result_request_id = '' AND excluded.result_request_id != '' THEN excluded.is_error ELSE request_tool_calls.is_error END`,
			c.Scope, c.CallID, c.RequestID, c.ConversationID, c.AgentID, c.ToolName, c.Arguments,
			boolInt(c.ArgumentsTruncated), c.Result, boolInt(c.ResultTruncated), c.ResultRequestID,
			boolInt(c.IsError), c.Pairing, c.Source, ts.UnixMilli(), c.ResponseOrdinal, c.ArgumentsFingerprint, c.ResultFingerprint, c.ResultStatus); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ToolCallsByConversation returns the conversation's tool calls in time order.
func (s *Store) ToolCallsByConversation(ctx context.Context, conversationID string, limit int) ([]ToolCall, bool, error) {
	return s.toolCallsQuery(ctx, `WHERE conversation_id = ? ORDER BY ts ASC, response_ordinal IS NULL, response_ordinal ASC, call_id ASC`, conversationID, limit)
}

// ToolCallsByRequest returns the tool calls first seen in one request.
func (s *Store) ToolCallsByRequest(ctx context.Context, requestID string, limit int) ([]ToolCall, bool, error) {
	return s.toolCallsQuery(ctx, `WHERE request_id = ? ORDER BY ts ASC, response_ordinal IS NULL, response_ordinal ASC, call_id ASC`, requestID, limit)
}

func (s *Store) toolCallsQuery(ctx context.Context, where string, arg any, limit int) ([]ToolCall, bool, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT scope, call_id, request_id, conversation_id, agent_id,
		tool_name, arguments, arguments_truncated, result, result_truncated, result_request_id,
		is_error, pairing, source, ts, COALESCE(response_ordinal,0),
		COALESCE(arguments_fingerprint,''),COALESCE(result_fingerprint,''),COALESCE(result_status,'')
		FROM request_tool_calls `+where+` LIMIT ?`, arg, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out, err := scanTools(rows)
	if err != nil {
		return nil, false, err
	}
	truncated := len(out) > limit
	if truncated {
		out = out[:limit]
	}
	return out, truncated, nil
}

func scanTools(rows *sql.Rows) ([]ToolCall, error) {
	out := []ToolCall{}
	for rows.Next() {
		var c ToolCall
		var argsTrunc, resTrunc, isErr int
		var ts int64
		if err := rows.Scan(&c.Scope, &c.CallID, &c.RequestID, &c.ConversationID, &c.AgentID,
			&c.ToolName, &c.Arguments, &argsTrunc, &c.Result, &resTrunc, &c.ResultRequestID,
			&isErr, &c.Pairing, &c.Source, &ts, &c.ResponseOrdinal, &c.ArgumentsFingerprint, &c.ResultFingerprint, &c.ResultStatus); err != nil {
			return nil, err
		}
		c.ArgumentsTruncated = argsTrunc != 0
		c.ResultTruncated = resTrunc != 0
		c.IsError = isErr != 0
		c.TS = time.UnixMilli(ts).UTC()
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
