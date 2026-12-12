package admin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
)

type captureRuleInput struct {
	Route       string `json:"route"`
	Node        string `json:"node"`
	Provider    string `json:"provider"`
	ClientModel string `json:"clientModel"`
	Reason      string `json:"reason"`
	Limit       int    `json:"limit"`
	TTLSeconds  int    `json:"ttlSeconds"`
}

func (s *Server) handleListCaptures(w http.ResponseWriter, r *http.Request) {
	if s.capture == nil {
		writeError(w, http.StatusServiceUnavailable, "capture manager is not available")
		return
	}
	writeJSON(w, http.StatusOK, nonNilSlice(s.capture.Rules()))
}

func (s *Server) handleCreateCapture(w http.ResponseWriter, r *http.Request) {
	if s.capture == nil {
		writeError(w, http.StatusServiceUnavailable, "capture manager is not available")
		return
	}
	var in captureRuleInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.TTLSeconds <= 0 {
		writeError(w, http.StatusBadRequest, "ttlSeconds must be positive")
		return
	}
	route := strings.TrimSpace(in.Route)
	node := strings.TrimSpace(in.Node)
	provider := strings.TrimSpace(in.Provider)
	if route != "" || node != "" || provider != "" {
		// A rule is scoped by entity id: a display name would never match,
		// and an unknown id would silently capture nothing.
		s.mu.Lock()
		routeFound := route == "" || routeIndexByID(s.cfg, route) >= 0
		nodeFound := node == "" || nodeIndexByID(s.cfg, node) >= 0
		providerFound := provider == "" || providerIndexByID(s.cfg, provider) >= 0
		s.mu.Unlock()
		if !routeFound {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("route %q does not exist", route))
			return
		}
		if !nodeFound {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("node %q does not exist", node))
			return
		}
		if !providerFound {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("provider %q does not exist", provider))
			return
		}
	}
	rule, err := s.capture.AddRule(in.Route, in.Node, in.Provider, in.ClientModel, in.Reason, in.Limit,
		time.Duration(in.TTLSeconds)*time.Second)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

func (s *Server) handlePutStatsCapture(w http.ResponseWriter, r *http.Request) {
	var in config.Capture
	if err := decode(w, r, &in); err != nil {
		return
	}
	err := s.mutate(func(c *config.Config) error {
		// headerNames is tri-state: an absent field (nil pointer from an
		// older console) keeps the stored list instead of silently
		// widening to every header, while an explicit [] stays a real
		// value meaning every header.
		if in.HeaderNames == nil && c.Stats.Capture.HeaderNames != nil {
			v := append([]string(nil), (*c.Stats.Capture.HeaderNames)...)
			in.HeaderNames = &v
		}
		c.Stats.Capture = in
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteCapture(w http.ResponseWriter, r *http.Request) {
	if s.capture == nil {
		writeError(w, http.StatusServiceUnavailable, "capture manager is not available")
		return
	}
	if !s.capture.RemoveRule(r.PathValue("id")) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("capture rule %q not found", r.PathValue("id")))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
