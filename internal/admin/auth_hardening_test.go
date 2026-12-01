package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLoginRateLimiting(t *testing.T) {
	srv, _, _, _ := newTestAdmin(t)
	h := srv.Handler()

	for i := 0; i < loginRateMaxFails; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"wrong"}`))
		req.RemoteAddr = "192.0.2.10:12345"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"pass"}`))
	req.RemoteAddr = "192.0.2.10:12346"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited status = %d, want 429", rec.Code)
	}

	// A different IP is unaffected.
	other := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"pass"}`))
	other.RemoteAddr = "192.0.2.11:12345"
	otherRec := httptest.NewRecorder()
	h.ServeHTTP(otherRec, other)
	if otherRec.Code != http.StatusNoContent {
		t.Fatalf("other IP status = %d, want 204", otherRec.Code)
	}
}

func TestLoginSecureCookieFollowsHTTPS(t *testing.T) {
	srv, _, _, _ := newTestAdmin(t)
	h := srv.Handler()

	httpReq := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"pass"}`))
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, httpReq)
	if httpRec.Code != http.StatusNoContent {
		t.Fatalf("http login status = %d, want 204", httpRec.Code)
	}
	for _, c := range httpRec.Result().Cookies() {
		if c.Secure {
			t.Fatalf("cookie %s unexpectedly marked Secure over plain HTTP", c.Name)
		}
	}

	httpsReq := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"pass"}`))
	httpsReq.Header.Set("X-Forwarded-Proto", "https")
	httpsRec := httptest.NewRecorder()
	h.ServeHTTP(httpsRec, httpsReq)
	if httpsRec.Code != http.StatusNoContent {
		t.Fatalf("https login status = %d, want 204", httpsRec.Code)
	}
	cookies := httpsRec.Result().Cookies()
	if len(cookies) < 2 {
		t.Fatalf("expected session and csrf cookies, got %d", len(cookies))
	}
	for _, c := range cookies {
		if !c.Secure {
			t.Fatalf("cookie %s missing Secure flag under X-Forwarded-Proto: https", c.Name)
		}
	}
}

func TestLoginPrunesExpiredSessions(t *testing.T) {
	srv, _, _, _ := newTestAdmin(t)
	srv.mu.Lock()
	srv.sessions["expired-token"] = time.Now().Add(-time.Minute)
	srv.sessions["active-token"] = time.Now().Add(time.Hour)
	srv.mu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"pass"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login status = %d, want 204", rec.Code)
	}

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if _, ok := srv.sessions["expired-token"]; ok {
		t.Fatal("expired session was not pruned on login")
	}
	if _, ok := srv.sessions["active-token"]; !ok {
		t.Fatal("active session was unexpectedly removed")
	}
}
