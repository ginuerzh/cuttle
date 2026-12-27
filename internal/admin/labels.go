package admin

import (
	"context"
	"encoding/json"

	"github.com/ginuerzh/cuttle/internal/identity"
	"github.com/ginuerzh/cuttle/internal/stats"
)

// labelSet resolves entity ids to display names for the statistics surfaces.
// Every kind maps an id to the last name the console showed for it.
type labelSet struct {
	Provider   map[string]string
	Node       map[string]string
	Route      map[string]string
	Entrypoint map[string]string
	GatewayKey map[string]string
}

// newLabelSet merges the labels the store kept with the current configuration.
// The store knows the names of entities that have since been deleted or
// renamed, and the config is the authority for everything it still lists, so
// the config wins on a conflict.
func (s *Server) newLabelSet(ctx context.Context) labelSet {
	var l labelSet
	if s.stats != nil {
		stored, err := s.stats.Labels(ctx)
		if err != nil {
			s.log.Warnf("load entity labels: %v", err)
		} else {
			l = labelSetFrom(stored)
		}
	}

	s.mu.Lock()
	current := s.cfg.LabelsByID()
	s.mu.Unlock()
	l.apply(labelSetFrom(current))
	return l
}

// labelSetFrom groups the store and config label maps by entity kind.
func labelSetFrom(labels map[string]map[string]string) labelSet {
	return labelSet{
		Provider:   labels[string(identity.Provider)],
		Node:       labels[string(identity.Node)],
		Route:      labels[string(identity.Route)],
		Entrypoint: labels[string(identity.Entrypoint)],
		GatewayKey: labels[string(identity.GatewayKey)],
	}
}

// apply overlays other on l. Names from other win, and a nil map in l takes
// other's map.
func (l *labelSet) apply(other labelSet) {
	for _, item := range []struct {
		dst *map[string]string
		src map[string]string
	}{
		{&l.Provider, other.Provider},
		{&l.Node, other.Node},
		{&l.Route, other.Route},
		{&l.Entrypoint, other.Entrypoint},
		{&l.GatewayKey, other.GatewayKey},
	} {
		if len(item.src) == 0 {
			continue
		}
		if *item.dst == nil {
			*item.dst = make(map[string]string, len(item.src))
		}
		for id, name := range item.src {
			(*item.dst)[id] = name
		}
	}
}

// label resolves id in m. An id the labels do not know is shown as itself, so
// a stats row never loses its reference when the entity is gone.
func label(m map[string]string, id string) string {
	if id == "" {
		return ""
	}
	if name := m[id]; name != "" {
		return name
	}
	return id
}

func (l labelSet) provider(id string) string   { return label(l.Provider, id) }
func (l labelSet) node(id string) string       { return label(l.Node, id) }
func (l labelSet) route(id string) string      { return label(l.Route, id) }
func (l labelSet) entrypoint(id string) string { return label(l.Entrypoint, id) }
func (l labelSet) gatewayKey(id string) string { return label(l.GatewayKey, id) }

// requestView is one request row with the display names of the entities it
// refers to: a row stores ids, and the labels come from the current config,
// then the last known name, then the raw id.
type requestView struct {
	stats.Request
	ProviderName   string `json:"providerName"`
	NodeName       string `json:"nodeName"`
	RouteName      string `json:"routeName"`
	GatewayKeyName string `json:"gatewayKeyName"`
	// Attempts shadows stats.Request.Attempts, which is a write-side field. The
	// request detail fills it; the list leaves it empty, so the key stays out of
	// list payloads.
	Attempts []attemptView `json:"attempts,omitempty"`
	// Subagent and SubagentSource shadow the row fields, which carry json:"-".
	// The request detail fills both; the list leaves them zero so the keys stay
	// out of list payloads.
	Subagent       *bool  `json:"subagent,omitempty"`
	SubagentSource string `json:"subagentSource,omitempty"`
	// Audit extracts shadow the json:"-" row fields; the request detail fills
	// them, the list leaves them zero so the keys stay out of list payloads.
	CacheWriteTokens *int64          `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  *int64          `json:"reasoningTokens,omitempty"`
	GenParams        string          `json:"genParams,omitempty"`
	ContentCounts    string          `json:"contentCounts,omitempty"`
	SystemSHA256     string          `json:"systemSha256,omitempty"`
	SystemTokens     *int64          `json:"systemTokens,omitempty"`
	AuditEvidence    json.RawMessage `json:"auditEvidence,omitempty"`
	AuditState       string          `json:"auditState,omitempty"`
}

// withAudit exposes the row's audit extracts for the detail payload.
func (v *requestView) withAudit() {
	if v.Request.CacheWriteTokens != 0 {
		cw := v.Request.CacheWriteTokens
		v.CacheWriteTokens = &cw
	}
	if v.Request.ReasoningTokens != 0 {
		rt := v.Request.ReasoningTokens
		v.ReasoningTokens = &rt
	}
	v.GenParams = v.Request.GenParams
	v.ContentCounts = v.Request.ContentCounts
	v.SystemSHA256 = v.Request.SystemSHA256
	if v.Request.SystemTokens != 0 {
		st := v.Request.SystemTokens
		v.SystemTokens = &st
	}
	v.AuditState = v.Request.ToolAuditState
	v.AuditEvidence = v.Request.AuditEvidence
}

// withSubagent exposes the row's class fields for the detail payload. The
// pointer is set for both classes; the source stays empty for a lead request.
func (v *requestView) withSubagent() {
	subagent := v.Request.Subagent
	v.Subagent = &subagent
	v.SubagentSource = v.Request.SubagentSource
}

func (l labelSet) requestView(row stats.Request) requestView {
	return requestView{
		Request:        row,
		ProviderName:   l.provider(row.Provider),
		NodeName:       l.node(row.Node),
		RouteName:      l.route(row.Route),
		GatewayKeyName: l.gatewayKey(row.GatewayKey),
	}
}

// attemptView is one discarded attempt with the display names of the route,
// node and provider that served it.
type attemptView struct {
	stats.Attempt
	ProviderName string `json:"providerName"`
	NodeName     string `json:"nodeName"`
	RouteName    string `json:"routeName"`
}

func (l labelSet) attemptView(row stats.Attempt) attemptView {
	return attemptView{
		Attempt:      row,
		ProviderName: l.provider(row.Provider),
		NodeName:     l.node(row.Node),
		RouteName:    l.route(row.Route),
	}
}
