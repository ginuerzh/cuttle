package stats

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/ginuerzh/cuttle/internal/agent"
)

type timelineReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Dispatch has a separate identity per invocation, even for a resumed agent.
// A missing End is not proof that the child is still running.
type Dispatch struct {
	CallID string `json:"callId"`
	Parent string `json:"parent"`
	Child  string `json:"child,omitempty"`
	Start  int    `json:"start"`
	End    int    `json:"end,omitempty"`
}

type ToolTimeline struct {
	ConversationToolAudit
	Turns      int              `json:"turns"`
	BucketSize int              `json:"bucketSize"`
	Density    []int            `json:"density"`
	Activity   map[string][]int `json:"activity"`
	Dispatches []Dispatch       `json:"dispatches"`
}

// Keep large payloads off the index path. Only heuristic pairing and explicit
// dispatch references need their stored text to compute the index.
var dispatchNames = []string{"agent", "task", "spawn_agent", "spawnagent", "delegate_task", "dispatch_agent", "resume_agent"}

const toolColumns = `scope, call_id, request_id, conversation_id, agent_id, tool_name,`
const toolTail = `result_truncated, result_request_id, is_error, pairing, source, ts, COALESCE(response_ordinal,0),
 COALESCE(arguments_fingerprint,''), '', COALESCE(result_status,'') FROM request_tool_calls `

func (s *Store) Timeline(ctx context.Context, id string) (*ToolTimeline, error) {
	if id == "" {
		return nil, errors.New("missing conversation")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	turns, err := loadAuditTurns(ctx, tx, id, -1)
	if err != nil {
		return nil, err
	}
	names := "('" + strings.Join(dispatchNames, "','") + "')"
	rows, err := tx.QueryContext(ctx, `SELECT `+toolColumns+`
 CASE WHEN pairing='heuristic' OR lower(tool_name) IN `+names+` THEN arguments ELSE '' END,
 arguments_truncated,
 CASE WHEN lower(tool_name) IN `+names+` THEN result ELSE '' END, `+toolTail+`
 WHERE conversation_id=? ORDER BY ts, response_ordinal IS NULL,response_ordinal,call_id`, id)
	if err != nil {
		return nil, err
	}
	raw, err := scanTools(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return makeTimeline(turns, raw), nil
}

func makeTimeline(turns []auditTurn, raw []ToolCall) *ToolTimeline {
	n := len(turns)
	step := max(1, (n+199)/200)
	out := &ToolTimeline{ConversationToolAudit: buildConversationToolAudit(turns, raw, false, false),
		Turns: n, BucketSize: step, Density: make([]int, (n+step-1)/step), Activity: map[string][]int{}, Dispatches: []Dispatch{}}
	if out.Completeness.Gaps == nil {
		out.Completeness.Gaps = []ToolAuditGap{}
	}
	byRequest := make(map[string]int, n)
	for i, t := range turns {
		byRequest[t.RequestID] = i + 1
		key := auditThreadKey(t)
		out.Activity[key] = append(out.Activity[key], i+1)
	}
	for i := range out.Calls {
		c := &out.Calls[i]
		c.Turn = c.OriginTurn
		if c.Turn == 0 {
			c.Turn = byRequest[c.RequestID]
		}
		c.ResultTurn = byRequest[c.ResultRequestID]
		if c.Turn > 0 {
			out.Density[(c.Turn-1)/step]++
		}
		if slices.Contains(dispatchNames, strings.ToLower(c.ToolName)) {
			parent := "unknown"
			if c.Turn > 0 && !c.OriginUnknown {
				parent = auditThreadKey(turns[c.Turn-1])
			}
			d := Dispatch{CallID: c.CallID, Parent: parent, Start: c.OriginTurn, End: c.ResultTurn}
			if child := dispatchChild(*c); child != "" {
				key := "agent:" + agent.AgentIdentity(child)
				if _, ok := out.Activity[key]; ok && key != parent {
					d.Child = key
				}
			}
			out.Dispatches = append(out.Dispatches, d)
		}
		c.Arguments, c.Result, c.ConversationID, c.AgentID = "", "", "", ""
	}
	sort.SliceStable(out.Calls, func(i, j int) bool { return out.Calls[i].Turn < out.Calls[j].Turn })
	sort.SliceStable(out.Dispatches, func(i, j int) bool { return out.Dispatches[i].Start < out.Dispatches[j].Start })
	// A later identical call is evidence of another attempt, not of causality.
	type signature struct{ thread, name, arguments string }
	successes := make(map[signature]int)
	for i := len(out.Calls) - 1; i >= 0; i-- {
		c := &out.Calls[i]
		if c.OriginTurn == 0 || c.ArgumentsFingerprint == "" || c.Orphan || (c.OriginSubagent && c.OriginAgentID == "") {
			continue
		}
		k := signature{c.OriginAgentID, c.ToolName, c.ArgumentsFingerprint}
		if c.IsError || c.ResultStatus == "error" {
			if j, ok := successes[k]; ok && out.Calls[j].Turn > c.Turn {
				c.LaterSuccessID = out.Calls[j].CallID
			}
		} else if c.ResultStatus == "success" && c.ResultRequestID != "" {
			successes[k] = i
		}
	}
	return out
}

// Match only explicit references. A tool result can contain quoted prompts,
// unrelated IDs or overlapping siblings. Never infer ownership from timing.
func dispatchChild(c ToolChainCall) string {
	var ref string
	conflict := false
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		if ref != "" && v != ref {
			conflict = true
		}
		ref = v
	}
	read := func(text string, input bool) {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(text), &obj) == nil {
			for _, k := range []string{"agentId", "agent_id", "resume"} {
				if k == "resume" && !input {
					continue
				}
				var v string
				if json.Unmarshal(obj[k], &v) == nil {
					add(v)
				}
			}
		} else if !input {
			for _, line := range strings.Split(text, "\n") {
				if v, ok := strings.CutPrefix(strings.TrimSpace(line), "agentId:"); ok {
					if fields := strings.Fields(v); len(fields) > 0 {
						add(fields[0])
					}
				}
			}
		}
	}
	if !c.ArgumentsTruncated {
		read(c.Arguments, true)
	}
	if !c.ResultTruncated && c.ResultRequestID != "" {
		read(c.Result, false)
	}
	if conflict {
		return ""
	}
	return ref
}

const MaxTimelineBatch = 64

// TimelinePayloads retrieves only the visible rows, using the scoped primary key.
func (s *Store) TimelinePayloads(ctx context.Context, id string, ids []string) ([]ToolCall, error) {
	if id == "" || len(ids) == 0 || len(ids) > MaxTimelineBatch {
		return nil, errors.New("invalid timeline selection")
	}
	args := []any{id, id}
	for _, v := range ids {
		args = append(args, v)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+toolColumns+`arguments,arguments_truncated,result,`+toolTail+
		` WHERE scope=? AND conversation_id=? AND call_id IN (?`+strings.Repeat(",?", len(ids)-1)+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTools(rows)
}

// asciiLower folds only ASCII A-Z to match SQLite's built-in lower().
func asciiLower(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			if b.Len() == 0 {
				b.Grow(len(s))
				b.WriteString(s[:i])
			}
			b.WriteByte(c + ('a' - 'A'))
		} else if b.Len() > 0 {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

// Search the retained text without sending every argument and result to the browser.
func (s *Store) TimelineMatches(ctx context.Context, id, query string) ([]string, error) {
	q := asciiLower(query)
	rows, err := s.db.QueryContext(ctx, `SELECT call_id FROM request_tool_calls WHERE conversation_id=? AND
 (instr(lower(tool_name),?) OR instr(lower(call_id),?) OR instr(lower(arguments),?) OR instr(lower(result),?))`,
		id, q, q, q, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		matches = append(matches, key)
	}
	return matches, rows.Err()
}
