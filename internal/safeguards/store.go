package safeguards

import (
	"sync"
	"time"
)

const (
	defaultStoreTTL      = 10 * time.Minute
	defaultStoreMaxItems = 4096
)

type storeEntry struct {
	rc        *ReviewContext
	createdAt time.Time
}

// Store holds per-request ReviewContext snapshots keyed by gateway session ID
// between the request rewrite and the response/message_delta rewrite. Expired
// entries are swept on Put so aborted requests cannot leak memory.
type Store struct {
	mu       sync.Mutex
	items    map[string]storeEntry
	ttl      time.Duration
	maxItems int
	now      func() time.Time
}

// NewStore creates an empty Store with default TTL and capacity bounds.
func NewStore() *Store {
	return &Store{
		items:    make(map[string]storeEntry),
		ttl:      defaultStoreTTL,
		maxItems: defaultStoreMaxItems,
		now:      time.Now,
	}
}

// Put records the ReviewContext for sid.
func (s *Store) Put(sid string, rc *ReviewContext) {
	if s == nil || sid == "" || rc == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if s.maxItems > 0 && len(s.items) >= s.maxItems {
		s.evictLocked(now)
	}
	s.items[sid] = storeEntry{rc: rc, createdAt: now}
}

// Take removes and returns the ReviewContext for sid.
func (s *Store) Take(sid string) *ReviewContext {
	if s == nil || sid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.items[sid]
	if !ok {
		return nil
	}
	delete(s.items, sid)
	if s.ttl > 0 && s.now().Sub(entry.createdAt) > s.ttl {
		return nil
	}
	return entry.rc
}

func (s *Store) evictLocked(now time.Time) {
	oldestSID := ""
	var oldestTime time.Time
	for sid, entry := range s.items {
		if s.ttl > 0 && now.Sub(entry.createdAt) > s.ttl {
			delete(s.items, sid)
			continue
		}
		if oldestSID == "" || entry.createdAt.Before(oldestTime) {
			oldestSID = sid
			oldestTime = entry.createdAt
		}
	}
	if s.maxItems > 0 && len(s.items) >= s.maxItems && oldestSID != "" {
		delete(s.items, oldestSID)
	}
}
