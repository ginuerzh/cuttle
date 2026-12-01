package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/ginuerzh/cuttle/internal/config"
)

const (
	sessionCookie = "cuttle_session"
	csrfCookie    = "cuttle_csrf"
	csrfHeader    = "X-CSRF-Token"

	loginRateWindow     = time.Minute
	loginRateMaxFails   = 10
	loginRateMaxTracked = 1024
)

func newToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// hashToken keeps raw session tokens out of the database.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isHTTPSRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = proto[:i]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

func loginClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

func (s *Server) loginRateLimited(ip string, now time.Time) bool {
	cutoff := now.Add(-loginRateWindow)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loginAttempts == nil {
		return false
	}
	attempts := pruneTimestamps(s.loginAttempts[ip], cutoff)
	if len(attempts) == 0 {
		delete(s.loginAttempts, ip)
		return false
	}
	s.loginAttempts[ip] = attempts
	return len(attempts) >= loginRateMaxFails
}

func (s *Server) recordLoginFailure(ip string, now time.Time) {
	cutoff := now.Add(-loginRateWindow)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loginAttempts == nil {
		s.loginAttempts = make(map[string][]time.Time)
	}
	if len(s.loginAttempts) >= loginRateMaxTracked {
		for k, v := range s.loginAttempts {
			if kept := pruneTimestamps(v, cutoff); len(kept) == 0 {
				delete(s.loginAttempts, k)
			} else {
				s.loginAttempts[k] = kept
			}
		}
		if len(s.loginAttempts) >= loginRateMaxTracked {
			return
		}
	}
	attempts := pruneTimestamps(s.loginAttempts[ip], cutoff)
	s.loginAttempts[ip] = append(attempts, now)
}

func (s *Server) clearLoginFailures(ip string) {
	s.mu.Lock()
	delete(s.loginAttempts, ip)
	s.mu.Unlock()
}

func pruneTimestamps(ts []time.Time, cutoff time.Time) []time.Time {
	if len(ts) == 0 {
		return nil
	}
	i := 0
	for i < len(ts) && !ts[i].After(cutoff) {
		i++
	}
	if i == len(ts) {
		return nil
	}
	return ts[i:]
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	ip := loginClientIP(r)
	if s.loginRateLimited(ip, now) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}

	var in struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	s.mu.Lock()
	hash := s.passwordHash
	s.mu.Unlock()

	if hash == "" || !config.VerifyPassword(hash, in.Password) {
		s.recordLoginFailure(ip, now)
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	s.clearLoginFailures(ip)

	token := newToken(32)
	csrf := newToken(32)

	ttl := s.ttl
	if in.Remember {
		ttl = s.rememberTTL
	}
	expires := now.Add(ttl)
	// A non-remembered session is a browser-session cookie (MaxAge 0); a
	// remembered one survives both browser restarts and cuttle restarts.
	maxAge := 0
	if in.Remember {
		maxAge = int(ttl.Seconds())
	}

	s.mu.Lock()
	for k, exp := range s.sessions {
		if now.After(exp) {
			delete(s.sessions, k)
		}
	}
	s.sessions[hashToken(token)] = expires
	s.mu.Unlock()

	if in.Remember && s.stats != nil {
		if err := s.stats.PutSession(context.Background(), hashToken(token), expires); err != nil {
			s.log.Warnf("persist session: %v", err)
		}
	}

	secure := isHTTPSRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: csrf, Path: "/",
		Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		hash := hashToken(c.Value)
		s.mu.Lock()
		delete(s.sessions, hash)
		s.mu.Unlock()
		s.closeWS(hash)
		if s.stats != nil {
			if err := s.stats.DeleteSession(context.Background(), hash); err != nil {
				s.log.Warnf("delete session: %v", err)
			}
		}
	}
	secure := isHTTPSRequest(r)
	for _, name := range []string{sessionCookie, csrfCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", Secure: secure, MaxAge: -1})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || !s.validSession(c.Value) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrf, err := r.Cookie(csrfCookie)
			got := r.Header.Get(csrfHeader)
			if err != nil || csrf.Value == "" || subtle.ConstantTimeCompare([]byte(got), []byte(csrf.Value)) != 1 {
				writeError(w, http.StatusForbidden, "csrf token mismatch")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) validSession(token string) bool {
	if token == "" {
		return false
	}
	return s.validSessionHash(hashToken(token))
}

func (s *Server) validSessionHash(key string) bool {
	if key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	exp, ok := s.sessions[key]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(s.sessions, key)
		return false
	}
	return true
}
