package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/stats"
)

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	from, to := parseRange(r)
	sum, err := s.stats.Summary(r.Context(), from, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

// requestFilter builds the stats filter shared by the list and series
// endpoints. ok is false when the request names an entrypoint that no longer
// exists: the caller answers with an empty result instead of an error, exactly
// as the list endpoint always has. An invalid subagent value is a bad request,
// not an empty result, so the handlers reject what parseSubagent returns.
func (s *Server) requestFilter(r *http.Request) (f stats.Filter, ok bool) {
	from, to := parseRange(r)
	q := r.URL.Query()
	f = stats.Filter{
		From:           from,
		To:             to,
		Provider:       q.Get("provider"),
		Model:          q.Get("model"),
		ClientModel:    q.Get("clientModel"),
		Route:          q.Get("route"),
		Node:           q.Get("node"),
		GatewayKey:     q.Get("key"),
		OnlyErrors:     q.Get("errors") == "1",
		Captured:       q.Get("captured") == "1",
		ErrorClass:     q.Get("errorClass"),
		ConversationID: q.Get("conversation"),
		Limit:          atoi(q.Get("limit")),
		Offset:         atoi(q.Get("offset")),
	}
	// The subagent filter is tri-state: absent means either, "1" and "0" select
	// one class. Anything else is rejected by the caller.
	f.Subagent = parseSubagent(q.Get("subagent"))
	// Same tri-state for truncated, plus the two finish filters. "finish" is an
	// exact terminal reason; "early" is the documented heuristic for a subagent
	// turn that stopped on a short, text-only message.
	f.Finish = q.Get("finish")
	f.Truncated = parseSubagent(q.Get("truncated"))
	f.EarlyFinish = q.Get("early") == "1"
	// The entrypoint filter is a client-model match, so it resolves the id
	// against the entrypoint list instead of a stored column. Specificity is
	// precedence (exact > prefix > catchall — see config.OrderEntrypoints),
	// so the globs of every more specific shadow this entry.
	if id := q.Get("entrypoint"); id != "" {
		cfg := s.monitorConfig()
		found := false
		sorted := config.OrderEntrypoints(cfg.Entrypoints)
		for i, ep := range sorted {
			if ep.ID != id {
				continue
			}
			if !ep.EnabledValue() {
				return f, false
			}
			f.ClientModelPatterns = ep.Match
			for _, earlier := range sorted[:i] {
				if !earlier.EnabledValue() {
					continue
				}
				f.ClientModelExcludes = append(f.ClientModelExcludes, earlier.Match...)
			}
			found = true
			break
		}
		if !found {
			return f, false
		}
	}
	if v := q.Get("status"); v != "" {
		f.Status = atoi(v)
	}
	return f, true
}

// validateRequestFilters rejects values the list and series endpoints do not
// understand instead of silently ignoring them. The subagent filter already
// worked that way; truncated and early follow it.
func validateRequestFilters(r *http.Request) string {
	if !validSubagentValue(r.URL.Query().Get("subagent")) {
		return "invalid subagent filter"
	}
	if !validSubagentValue(r.URL.Query().Get("truncated")) {
		return "invalid truncated filter"
	}
	if v := r.URL.Query().Get("early"); v != "" && v != "1" {
		return "invalid early filter"
	}
	return ""
}

// validSubagentValue reports whether ?subagent= carries an accepted value.
// Absent means "either class"; "1" and "0" select one; anything else is a
// client error rather than a silently ignored filter.
func validSubagentValue(v string) bool {
	return v == "" || v == "1" || v == "0"
}

// parseSubagent maps a validated ?subagent= value onto the tri-state filter.
func parseSubagent(v string) *bool {
	switch v {
	case "1":
		yes := true
		return &yes
	case "0":
		no := false
		return &no
	}
	return nil
}

func (s *Server) handleRequests(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	if msg := validateRequestFilters(r); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	f, ok := s.requestFilter(r)
	if !ok {
		writeJSON(w, http.StatusOK, []requestView{})
		return
	}
	rows, err := s.stats.Query(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	labels := s.newLabelSet(r.Context())
	views := make([]requestView, 0, len(rows))
	for _, row := range rows {
		views = append(views, labels.requestView(row))
	}
	writeJSON(w, http.StatusOK, nonNilSlice(views))
}

// seriesResponse is the wire shape of GET /api/stats/series: Bucket is the
// bucket width, each point's Bucket is its start time.
type seriesResponse struct {
	Bucket string              `json:"bucket"`
	Points []stats.SeriesPoint `json:"points"`
}

const (
	defaultSeriesBucket = time.Hour
	minSeriesBucket     = time.Second
	maxSeriesBucket     = 24 * time.Hour
	// maxSeriesPoints bounds the response: the width clamp alone would let a
	// 168h window at 1s ask for ~600k points.
	maxSeriesPoints = 2000
)

// parseBucket parses ?bucket=. An absent value means one hour; a value that
// cannot be parsed is rejected rather than silently coerced, and a valid but
// absurd width is clamped so a typo cannot ask for millions of bars.
func parseBucket(v string) (time.Duration, error) {
	if strings.TrimSpace(v) == "" {
		return defaultSeriesBucket, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("invalid bucket %q", v)
	}
	if d < minSeriesBucket {
		d = minSeriesBucket
	}
	if d > maxSeriesBucket {
		d = maxSeriesBucket
	}
	return d, nil
}

func (s *Server) handleSeries(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	bucket, err := parseBucket(r.URL.Query().Get("bucket"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if msg := validateRequestFilters(r); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	f, ok := s.requestFilter(r)
	if !ok {
		writeJSON(w, http.StatusOK, seriesResponse{Bucket: bucket.String(), Points: []stats.SeriesPoint{}})
		return
	}
	metric := r.URL.Query().Get("metric")
	switch metric {
	case "", "traffic", "tokens", "latency", "quality":
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid metric %q", metric))
		return
	}
	if !f.From.IsZero() && !f.To.IsZero() && f.To.Sub(f.From)/bucket > maxSeriesPoints {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("bucket %s yields more than %d points for this window", bucket, maxSeriesPoints))
		return
	}
	series, err := s.stats.SeriesWithOptions(r.Context(), f, bucket, stats.SeriesOptions{
		IncludeLatency: metric == "latency",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, seriesResponse{Bucket: bucket.String(), Points: nonNilPoints(series.Points)})
}

func (s *Server) handleBreakdown(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	if msg := validateRequestFilters(r); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	q := r.URL.Query()
	groupBy := q.Get("groupBy")
	if groupBy == "" {
		groupBy = "node"
	}
	if !stats.ValidBreakdownGroupBy(groupBy) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid groupBy %q", groupBy))
		return
	}
	limit := atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 6
	}
	if limit > 50 {
		limit = 50
	}
	compare := q.Get("compare") == "1"

	f, ok := s.requestFilter(r)
	if !ok {
		writeJSON(w, http.StatusOK, stats.BreakdownResult{
			GroupBy: groupBy,
			Items:   []stats.BreakdownItem{},
		})
		return
	}
	res, err := s.stats.Breakdown(r.Context(), f, stats.BreakdownOptions{
		GroupBy: groupBy,
		Limit:   limit,
		Compare: compare,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if res.Items == nil {
		res.Items = []stats.BreakdownItem{}
	}
	if len(res.Items) > 0 && (groupBy == "node" || groupBy == "provider" || groupBy == "route" || groupBy == "gateway_key") {
		labels := s.newLabelSet(r.Context())
		for i := range res.Items {
			key := res.Items[i].Key
			switch groupBy {
			case "node":
				res.Items[i].Label = labels.node(key)
			case "provider":
				res.Items[i].Label = labels.provider(key)
			case "route":
				res.Items[i].Label = labels.route(key)
			case "gateway_key":
				res.Items[i].Label = labels.gatewayKey(key)
			}
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConversations(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	if msg := validateRequestFilters(r); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	sort := r.URL.Query().Get("sort")
	if !stats.ValidConversationSort(sort) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid sort %q", sort))
		return
	}
	f, ok := s.requestFilter(r)
	if !ok {
		writeJSON(w, http.StatusOK, stats.ConversationListResult{
			Conversations: []stats.ConversationSummary{},
		})
		return
	}
	res, err := s.stats.Conversations(r.Context(), f, stats.ConversationListOptions{
		Sort:   sort,
		Limit:  f.Limit,
		Offset: f.Offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(res.Conversations) > 0 {
		labels := s.newLabelSet(r.Context())
		for i := range res.Conversations {
			if node := res.Conversations[i].LastNode; node != "" {
				res.Conversations[i].LastNodeName = labels.node(node)
			}
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleConversationDetail(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	var windowFrom, windowTo time.Time
	q := r.URL.Query()
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			windowFrom = t
		}
	}
	if v := q.Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			windowTo = t
		}
	}
	offset, limit := 0, 1000
	for key, dest := range map[string]*int{"turnOffset": &offset, "turnLimit": &limit} {
		if q.Has(key) {
			n, err := strconv.Atoi(q.Get(key))
			if err != nil || n < 0 || (key == "turnLimit" && (n < 1 || n > 1000)) {
				writeError(w, http.StatusBadRequest, "invalid "+key)
				return
			}
			*dest = n
		}
	}
	detail, err := s.stats.ConversationPage(r.Context(), r.PathValue("id"), windowFrom, windowTo, offset, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if detail == nil {
		writeError(w, http.StatusNotFound, "conversation not found")
		return
	}
	labels := s.newLabelSet(r.Context())
	if detail.LastNode != "" {
		detail.LastNodeName = labels.node(detail.LastNode)
	}
	for i := range detail.TurnsList {
		if detail.TurnsList[i].Node != "" {
			detail.TurnsList[i].NodeName = labels.node(detail.TurnsList[i].Node)
		}
		if detail.TurnsList[i].Provider != "" {
			detail.TurnsList[i].ProviderName = labels.provider(detail.TurnsList[i].Provider)
		}
	}
	writeJSON(w, http.StatusOK, detail)
}

// nonNilPoints keeps the payload an array, never null.
func nonNilPoints(points []stats.SeriesPoint) []stats.SeriesPoint {
	if points == nil {
		return []stats.SeriesPoint{}
	}
	return points
}

func (s *Server) handleRequest(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	row, err := s.stats.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if row == nil {
		writeError(w, http.StatusNotFound, "request not found")
		return
	}
	labels := s.newLabelSet(r.Context())
	view := labels.requestView(*row)
	view.withSubagent()
	view.withAudit()
	attempts, err := s.stats.AttemptsForRequest(r.Context(), row.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, attempt := range attempts {
		view.Attempts = append(view.Attempts, labels.attemptView(attempt))
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleErrorSummary(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	from, to := parseRange(r)
	sum, err := s.stats.ErrorSummary(r.Context(), from, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	alerts, err := s.stats.Alerts(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, nonNilSlice(alerts))
}

func parseRange(r *http.Request) (time.Time, time.Time) {
	now := time.Now()
	from := now.Add(-24 * time.Hour)
	to := now

	if v := r.URL.Query().Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			from = t
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			to = t
		}
	}
	return from, to
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	if s.stats == nil {
		writeError(w, http.StatusServiceUnavailable, "stats disabled")
		return
	}
	from, to := parseRange(r)
	cfg := s.monitorConfig()
	g, err := s.stats.GraphWithFilter(r.Context(), from, to, cfg.ResolveEntrypointID, cfg.TopologyIncludes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// monitorConfig copies the topology fields used to attribute and filter
// statistics, so a stats query never holds the admin config lock.
func (s *Server) monitorConfig() *config.Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &config.Config{
		Entrypoints: append([]config.Entrypoint(nil), s.cfg.Entrypoints...),
		Routes:      append([]config.Route(nil), s.cfg.Routes...),
		Nodes:       append([]config.Node(nil), s.cfg.Nodes...),
	}
}
