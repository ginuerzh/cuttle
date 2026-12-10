package gateway

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ginuerzh/cuttle/internal/capture"
	"github.com/ginuerzh/cuttle/internal/version"
)

// TestHeaderSnapshotShowsForwardedDifference proves the stored header
// snapshot's two request sides are the client's original headers and the
// headers actually forwarded upstream, not two copies of the inbound set:
// the client sends its own User-Agent and Accept-Encoding, while the
// forwarded side carries the gateway User-Agent and no Accept-Encoding.
func TestHeaderSnapshotShowsForwardedDifference(t *testing.T) {
	up := testUpstream(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer up.Close()

	cfg := testConfig(up.URL)
	cfg.Stats.Path = filepath.Join(t.TempDir(), "stats.sqlite")
	cfg.Stats.Capture.Mode = "header"
	gw := startGateway(t, cfg)

	req, err := http.NewRequest(http.MethodPost,
		"http://"+gw.Addr().String()+"/v1/chat/completions",
		strings.NewReader(`{"model":"deepseek-chat","messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "distinctive-client/7.7")
	// Set explicitly so net/http does not transparently decompress: the
	// gateway is expected to strip it before forwarding (see build.go).
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	row := waitRow(t, gw)
	var cap *capture.Capture
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := gw.Stats().GetCapture(context.Background(), row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if c != nil {
			cap = c
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no header snapshot recorded for the request")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if cap.RequestHeaders["accept-encoding"] != "gzip" {
		t.Fatalf("client accept-encoding = %q, want gzip (requestHeaders=%+v)", cap.RequestHeaders["accept-encoding"], cap.RequestHeaders)
	}
	if cap.RequestHeaders["user-agent"] != "distinctive-client/7.7" {
		t.Fatalf("client user-agent = %q, want distinctive-client/7.7 (requestHeaders=%+v)", cap.RequestHeaders["user-agent"], cap.RequestHeaders)
	}
	if v, ok := cap.RequestHeadersForwarded["accept-encoding"]; ok && v != "" {
		t.Fatalf("forwarded accept-encoding = %q, want absent/empty (requestHeadersForwarded=%+v)", v, cap.RequestHeadersForwarded)
	}
	wantUA := "cuttle/" + version.Current().Version
	if cap.RequestHeadersForwarded["user-agent"] != wantUA {
		t.Fatalf("forwarded user-agent = %q, want %q (requestHeadersForwarded=%+v)", cap.RequestHeadersForwarded["user-agent"], wantUA, cap.RequestHeadersForwarded)
	}
	if cap.RequestHeadersForwarded["user-agent"] == "distinctive-client/7.7" {
		t.Fatal("forwarded side is a copy of the client headers")
	}
	// header mode stores headers only, never bodies.
	if cap.RequestOriginal != "" || cap.RequestRewritten != "" ||
		cap.ResponseOriginal != "" || cap.ResponseRewritten != "" {
		t.Fatalf("header mode stored bodies: %+v", cap)
	}
}
