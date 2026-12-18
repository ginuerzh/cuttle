package stats

import (
	"context"
	"strings"
	"time"

	"github.com/ginuerzh/cuttle/internal/agent"
)

const (
	maxConversationTurns  = 1000
	compactionMinPrevIn   = 20_000
	compactionDropNum     = 6 // 60%
	compactionDropDen     = 10
)

// ConversationSummary aggregates one multi-turn conversation in a filtered window.
type ConversationSummary struct {
	ConversationID string    `json:"conversationId"`
	Title          string    `json:"title,omitempty"`
	FirstTS        time.Time `json:"firstTs"`
	LastTS         time.Time `json:"lastTs"`
	Turns          int64     `json:"turns"`
	MainTurns      int64     `json:"mainTurns"`
	SubagentTurns  int64     `json:"subagentTurns"`
	Errors         int64     `json:"errors"`
	Retries        int64     `json:"retries"`
	Truncated      int64     `json:"truncated"`
	InputTokens    int64     `json:"inputTokens"`
	OutputTokens   int64     `json:"outputTokens"`
	CachedTokens   int64     `json:"cachedTokens"`
	CacheHitRate   float64   `json:"cacheHitRate"`
	PeakInput      int64     `json:"peakInput"`
	DistinctNodes  int       `json:"distinctNodes"`
	Compactions    int       `json:"compactions"`
	Client         string    `json:"client,omitempty"`
	ClientModel    string    `json:"clientModel,omitempty"`
	LastNode       string    `json:"lastNode,omitempty"`
	LastNodeName   string    `json:"lastNodeName,omitempty"`
}

// ConversationListOptions controls sorting and pagination for Store.Conversations.
type ConversationListOptions struct {
	Sort   string
	Limit  int
	Offset int
}

// ConversationListResult holds the paginated conversations and the count of
// matching requests that carried no conversation identity header.
type ConversationListResult struct {
	Conversations  []ConversationSummary `json:"conversations"`
	UngroupedCount int64                 `json:"ungroupedCount"`
}

// ConversationTurn is one chronologically ordered request inside a conversation.
type ConversationTurn struct {
	Turn           int       `json:"turn"`
	RequestID      string    `json:"requestId"`
	TS             time.Time `json:"ts"`
	Subagent       bool      `json:"subagent,omitempty"`
	AgentID        string    `json:"agentId,omitempty"`
	ClientModel    string    `json:"clientModel,omitempty"`
	Model          string    `json:"model,omitempty"`
	Node           string    `json:"node,omitempty"`
	NodeName       string    `json:"nodeName,omitempty"`
	Provider       string    `json:"provider,omitempty"`
	ProviderName   string    `json:"providerName,omitempty"`
	Status         int       `json:"status"`
	Error          string    `json:"error,omitempty"`
	ErrorClass     string    `json:"errorClass,omitempty"`
	DurationMS     int64     `json:"durationMs"`
	TTFTMS         int64     `json:"ttftMs,omitempty"`
	InputTokens    int64     `json:"inputTokens"`
	OutputTokens   int64     `json:"outputTokens"`
	CachedTokens   int64     `json:"cachedTokens"`
	Retries        int       `json:"retries,omitempty"`
	FinishReason   string    `json:"finishReason,omitempty"`
	AuditState     string    `json:"auditState,omitempty"`
	Truncated      bool      `json:"truncated,omitempty"`
	CompactionDrop bool      `json:"compactionDrop,omitempty"`
	InWindow       bool      `json:"inWindow"`
}

// ConversationDetail holds the full-retention timeline and summary of one conversation.
type ConversationDetail struct {
	ConversationSummary
	TurnsList      []ConversationTurn `json:"turnsList"`
	TruncatedTurns bool               `json:"truncatedTurns,omitempty"`
}

// ValidConversationSort reports whether sort is an accepted order key.
func ValidConversationSort(sort string) bool {
	switch sort {
	case "", "last_ts", "input_tokens", "turns", "errors":
		return true
	default:
		return false
	}
}

func conversationOrderBy(sort string) string {
	switch sort {
	case "input_tokens":
		return "agg.input_tokens DESC, agg.last_ts DESC"
	case "turns":
		return "agg.turns DESC, agg.last_ts DESC"
	case "errors":
		return "agg.errors DESC, agg.last_ts DESC"
	default:
		return "agg.last_ts DESC"
	}
}

func isCompactionDrop(prevMainInput, curInput int64) bool {
	return prevMainInput >= compactionMinPrevIn &&
		curInput > 0 &&
		curInput*compactionDropDen <= prevMainInput*compactionDropNum
}

func calcCacheHitRate(inputTokens, cachedTokens int64) float64 {
	if inputTokens <= 0 || cachedTokens <= 0 {
		return 0
	}
	if cachedTokens >= inputTokens {
		return 1
	}
	return float64(cachedTokens) / float64(inputTokens)
}

func appendWhereClause(where, extra string) string {
	if where == "" {
		return " WHERE " + extra
	}
	return where + " AND " + extra
}

// Conversations aggregates multi-turn conversations matching f (excluding rows
// without a conversation_id) and separately counts ungrouped matching rows.
func (s *Store) Conversations(ctx context.Context, f Filter, opt ConversationListOptions) (ConversationListResult, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := max(opt.Offset, 0)

	where, args := f.where()
	res := ConversationListResult{
		Conversations: []ConversationSummary{},
	}

	// Count matching requests without a conversation_id.
	ungroupedWhere := appendWhereClause(where, "conversation_id = ''")
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM requests`+ungroupedWhere, args...).Scan(&res.UngroupedCount); err != nil {
		return res, err
	}

	groupedWhere := appendWhereClause(where, "conversation_id != ''")
	q := `SELECT
		agg.conversation_id,
		COALESCE(c.title, ''),
		agg.first_ts,
		agg.last_ts,
		agg.turns,
		agg.main_turns,
		agg.subagent_turns,
		agg.errors,
		agg.retries,
		agg.truncated,
		agg.input_tokens,
		agg.output_tokens,
		agg.cached_tokens,
		agg.peak_input,
		agg.distinct_nodes
	FROM (
		SELECT
			conversation_id,
			MIN(ts) AS first_ts,
			MAX(ts) AS last_ts,
			COUNT(*) AS turns,
			SUM(CASE WHEN subagent = 0 THEN 1 ELSE 0 END) AS main_turns,
			SUM(CASE WHEN subagent = 1 THEN 1 ELSE 0 END) AS subagent_turns,
			SUM(CASE WHEN ` + failedExpr + ` THEN 1 ELSE 0 END) AS errors,
			COALESCE(SUM(retries), 0) AS retries,
			SUM(CASE WHEN truncated = 1 THEN 1 ELSE 0 END) AS truncated,
			COALESCE(SUM(input_tokens), 0) AS input_tokens,
			COALESCE(SUM(output_tokens), 0) AS output_tokens,
			COALESCE(SUM(cached_tokens), 0) AS cached_tokens,
			COALESCE(MAX(input_tokens), 0) AS peak_input,
			COUNT(DISTINCT CASE WHEN node != '' THEN node END) AS distinct_nodes
		FROM requests` + groupedWhere + `
		GROUP BY conversation_id
	) agg
	LEFT JOIN conversations c ON c.conversation_id = agg.conversation_id
	ORDER BY ` + conversationOrderBy(opt.Sort) + `
	LIMIT ? OFFSET ?`

	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, q, qArgs...)
	if err != nil {
		return res, err
	}
	defer rows.Close()

	indexByID := make(map[string]int)
	var ids []any
	for rows.Next() {
		var item ConversationSummary
		var firstMS, lastMS int64
		if err := rows.Scan(
			&item.ConversationID,
			&item.Title,
			&firstMS,
			&lastMS,
			&item.Turns,
			&item.MainTurns,
			&item.SubagentTurns,
			&item.Errors,
			&item.Retries,
			&item.Truncated,
			&item.InputTokens,
			&item.OutputTokens,
			&item.CachedTokens,
			&item.PeakInput,
			&item.DistinctNodes,
		); err != nil {
			return res, err
		}
		item.FirstTS = time.UnixMilli(firstMS).UTC()
		item.LastTS = time.UnixMilli(lastMS).UTC()
		item.CacheHitRate = calcCacheHitRate(item.InputTokens, item.CachedTokens)
		indexByID[item.ConversationID] = len(res.Conversations)
		ids = append(ids, item.ConversationID)
		res.Conversations = append(res.Conversations, item)
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	rows.Close()
	if len(ids) == 0 {
		return res, nil
	}

	// Enrich returned page with compaction counts, client label, model, and last node.
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	detailWhere := appendWhereClause(where, "conversation_id IN ("+placeholders+")")
	detailArgs := append(append([]any{}, args...), ids...)
	turnRows, err := s.db.QueryContext(ctx, `SELECT conversation_id, subagent, input_tokens, user_agent, client_model, node
		FROM requests`+detailWhere+` ORDER BY conversation_id ASC, ts ASC, seq ASC`, detailArgs...)
	if err != nil {
		return res, err
	}
	defer turnRows.Close()

	prevMain := make(map[string]int64, len(ids))
	for turnRows.Next() {
		var convID, ua, clientModel, node string
		var subagent int
		var inputTokens int64
		if err := turnRows.Scan(&convID, &subagent, &inputTokens, &ua, &clientModel, &node); err != nil {
			return res, err
		}
		idx, ok := indexByID[convID]
		if !ok {
			continue
		}
		item := &res.Conversations[idx]
		if item.Client == "" && ua != "" {
			if c := agent.ClientOf(ua); c != "" {
				item.Client = c
			}
		}
		if clientModel != "" {
			item.ClientModel = clientModel
		}
		if node != "" {
			item.LastNode = node
		}
		if subagent == 0 {
			if isCompactionDrop(prevMain[convID], inputTokens) {
				item.Compactions++
			}
			if inputTokens > 0 {
				prevMain[convID] = inputTokens
			}
		}
	}
	return res, turnRows.Err()
}

// ConversationDetail returns the full-retention timeline for one conversation
// (capped at 1000 turns). Optional windowFrom/windowTo only annotate each turn's
// InWindow flag without clipping earlier turns so T1 and compaction detection
// stay accurate.
func (s *Store) ConversationDetail(ctx context.Context, conversationID string, windowFrom, windowTo time.Time) (*ConversationDetail, error) {
	if conversationID == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT
		request_id, ts, subagent, agent_id, client_model, model, node, provider,
		status, error, error_class, duration_ms, ttft_ms,
		input_tokens, output_tokens, cached_tokens, retries,
		finish_reason, tool_audit_state, truncated, user_agent
		FROM requests
		WHERE conversation_id = ?
		ORDER BY ts ASC, seq ASC
		LIMIT ?`, conversationID, maxConversationTurns+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	detail := &ConversationDetail{
		ConversationSummary: ConversationSummary{
			ConversationID: conversationID,
		},
		TurnsList: []ConversationTurn{},
	}

	nodes := make(map[string]struct{})
	var prevMainInput int64
	hasWindow := !windowFrom.IsZero() || !windowTo.IsZero()

	for rows.Next() {
		if len(detail.TurnsList) >= maxConversationTurns {
			detail.TruncatedTurns = true
			break
		}
		var turn ConversationTurn
		var tsMS int64
		var subagent, truncated int
		var ua string
		if err := rows.Scan(
			&turn.RequestID,
			&tsMS,
			&subagent,
			&turn.AgentID,
			&turn.ClientModel,
			&turn.Model,
			&turn.Node,
			&turn.Provider,
			&turn.Status,
			&turn.Error,
			&turn.ErrorClass,
			&turn.DurationMS,
			&turn.TTFTMS,
			&turn.InputTokens,
			&turn.OutputTokens,
			&turn.CachedTokens,
			&turn.Retries,
			&turn.FinishReason,
			&turn.AuditState,
			&truncated,
			&ua,
		); err != nil {
			return nil, err
		}
		turn.TS = time.UnixMilli(tsMS).UTC()
		turn.Subagent = subagent != 0
		turn.Truncated = truncated != 0
		turn.Turn = len(detail.TurnsList) + 1

		if !hasWindow {
			turn.InWindow = true
		} else {
			inFrom := windowFrom.IsZero() || !turn.TS.Before(windowFrom)
			inTo := windowTo.IsZero() || turn.TS.Before(windowTo)
			turn.InWindow = inFrom && inTo
		}

		if detail.Turns == 0 {
			detail.FirstTS = turn.TS
		}
		detail.LastTS = turn.TS
		detail.Turns++
		if turn.Subagent {
			detail.SubagentTurns++
		} else {
			detail.MainTurns++
			if isCompactionDrop(prevMainInput, turn.InputTokens) {
				turn.CompactionDrop = true
				detail.Compactions++
			}
			if turn.InputTokens > 0 {
				prevMainInput = turn.InputTokens
			}
		}
		if turn.Status >= 400 || turn.Error != "" {
			detail.Errors++
		}
		detail.Retries += int64(turn.Retries)
		if turn.Truncated {
			detail.Truncated++
		}
		detail.InputTokens += turn.InputTokens
		detail.OutputTokens += turn.OutputTokens
		detail.CachedTokens += turn.CachedTokens
		if turn.InputTokens > detail.PeakInput {
			detail.PeakInput = turn.InputTokens
		}
		if turn.Node != "" {
			nodes[turn.Node] = struct{}{}
			detail.LastNode = turn.Node
		}
		if turn.ClientModel != "" {
			detail.ClientModel = turn.ClientModel
		}
		if detail.Client == "" && ua != "" {
			if c := agent.ClientOf(ua); c != "" {
				detail.Client = c
			}
		}
		detail.TurnsList = append(detail.TurnsList, turn)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if detail.Turns == 0 {
		return nil, nil
	}

	detail.DistinctNodes = len(nodes)
	if detail.TruncatedTurns {
		var lastMS int64
		if err := s.db.QueryRowContext(ctx, `SELECT
			MAX(ts),
			COUNT(*),
			SUM(CASE WHEN subagent = 0 THEN 1 ELSE 0 END),
			SUM(CASE WHEN subagent = 1 THEN 1 ELSE 0 END),
			SUM(CASE WHEN `+failedExpr+` THEN 1 ELSE 0 END),
			COALESCE(SUM(retries), 0),
			SUM(CASE WHEN truncated = 1 THEN 1 ELSE 0 END),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cached_tokens), 0),
			COALESCE(MAX(input_tokens), 0),
			COUNT(DISTINCT CASE WHEN node != '' THEN node END)
		FROM requests WHERE conversation_id = ?`, conversationID).Scan(
			&lastMS,
			&detail.Turns,
			&detail.MainTurns,
			&detail.SubagentTurns,
			&detail.Errors,
			&detail.Retries,
			&detail.Truncated,
			&detail.InputTokens,
			&detail.OutputTokens,
			&detail.CachedTokens,
			&detail.PeakInput,
			&detail.DistinctNodes,
		); err != nil {
			return nil, err
		}
		detail.LastTS = time.UnixMilli(lastMS).UTC()
	}
	detail.CacheHitRate = calcCacheHitRate(detail.InputTokens, detail.CachedTokens)

	var title string
	if err := s.db.QueryRowContext(ctx, `SELECT title FROM conversations WHERE conversation_id = ?`, conversationID).Scan(&title); err == nil {
		detail.Title = title
	}
	return detail, nil
}
