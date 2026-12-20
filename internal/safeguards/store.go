package safeguards

import "sync"

// Store holds per-request ReviewContext snapshots keyed by gateway session ID
// between the request rewrite and the response/message_delta rewrite.
type Store struct {
	mu    sync.Mutex
	items map[string]*ReviewContext
}

// NewStore creates an empty Store.
func NewStore() *Store {
	return &Store{items: make(map[string]*ReviewContext)}
}

// Put records the ReviewContext for sid.
func (s *Store) Put(sid string, rc *ReviewContext) {
	if s == nil || sid == "" || rc == nil {
		return
	}
	s.mu.Lock()
	s.items[sid] = rc
	s.mu.Unlock()
}

// Take removes and returns the ReviewContext for sid.
func (s *Store) Take(sid string) *ReviewContext {
	if s == nil || sid == "" {
		return nil
	}
	s.mu.Lock()
	rc := s.items[sid]
	delete(s.items, sid)
	s.mu.Unlock()
	return rc
}
