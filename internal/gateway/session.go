package gateway

import (
	"net/http"

	"github.com/ginuerzh/cuttle/internal/agent"
)

// clientIDFromRequest returns the hashed identity of the conversation a
// request belongs to. An empty result means the client named no session; the
// selector then falls back to weighted random selection.
func clientIDFromRequest(req *http.Request) string {
	if req == nil {
		return ""
	}
	conv, ag := agent.SessionIdentity(req.Header)
	if conv == "" {
		return ""
	}
	id := "cuttle:" + conv
	if ag != "" {
		id += "|agent:" + ag
	}
	return id
}
