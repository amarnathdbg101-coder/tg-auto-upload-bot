package botx

import (
	"sync"
	"time"
)

// SessionKey (ChatID, UserID) pair ko uniquely identify karta hai taaki group chats me bhi
// har user ki alag conversation state rahe.
type SessionKey struct {
	ChatID int64
	UserID int64
}

// SessionState user ki current conversation step aur temporary form data hold karta hai.
type SessionState struct {
	Step      string
	Data      map[string]any
	expiresAt time.Time
}

// SessionStore thread-safe, TTL-bounded in-memory FSM state store hai (zero memory leak).
type SessionStore struct {
	mu          sync.RWMutex
	ttl         time.Duration
	sessions    map[SessionKey]SessionState
	lastCleanup time.Time
}

// NewSessionStore ek TTL-enabled SessionStore banata hai (default: 15m).
func NewSessionStore(ttl time.Duration) *SessionStore {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &SessionStore{
		ttl:         ttl,
		sessions:    make(map[SessionKey]SessionState),
		lastCleanup: time.Now(),
	}
}

// Get O(1) me user ki active session state return karta hai (expired hone par false).
func (s *SessionStore) Get(chatID, userID int64) (SessionState, bool) {
	key := SessionKey{ChatID: chatID, UserID: userID}
	now := time.Now()

	s.mu.RLock()
	st, ok := s.sessions[key]
	s.mu.RUnlock()
	if !ok {
		return SessionState{}, false
	}
	if now.After(st.expiresAt) {
		s.Clear(chatID, userID)
		return SessionState{}, false
	}
	if len(st.Data) > 0 {
		cloned := make(map[string]any, len(st.Data))
		for k, v := range st.Data {
			cloned[k] = v
		}
		st.Data = cloned
	}
	return st, true
}

// Set user ki conversation step update karta hai aur TTL refresh karta hai.
func (s *SessionStore) Set(chatID, userID int64, step string, data map[string]any) {
	key := SessionKey{ChatID: chatID, UserID: userID}
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	// Bounded O(1) incremental sweep (max 32 expired sessions per Set)
	if now.Sub(s.lastCleanup) >= s.ttl {
		checked := 0
		for k, st := range s.sessions {
			if now.After(st.expiresAt) {
				delete(s.sessions, k)
			}
			checked++
			if checked >= 32 {
				break
			}
		}
		s.lastCleanup = now
	}

	s.sessions[key] = SessionState{
		Step:      step,
		Data:      data,
		expiresAt: now.Add(s.ttl),
	}
}

// Clear user ki conversation state delete karta hai.
func (s *SessionStore) Clear(chatID, userID int64) {
	key := SessionKey{ChatID: chatID, UserID: userID}
	s.mu.Lock()
	delete(s.sessions, key)
	s.mu.Unlock()
}

// Deduplicator O(1) me duplicate UpdateIDs (e.g. Telegram webhook retries) detect karta hai.
type Deduplicator struct {
	mu          sync.Mutex
	ttl         time.Duration
	seen        map[int64]time.Time
	lastCleanup time.Time
}

// NewDeduplicator ek TTL-bounded update deduplicator banata hai.
func NewDeduplicator(ttl time.Duration) *Deduplicator {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &Deduplicator{
		ttl:         ttl,
		seen:        make(map[int64]time.Time),
		lastCleanup: time.Now(),
	}
}

// SeenOrMark check karta hai ki updateID pehle aa chuka hai ya nahi; naya ho toh mark karke false deta hai.
func (d *Deduplicator) SeenOrMark(updateID int64) bool {
	if updateID == 0 {
		return false
	}
	now := time.Now()

	d.mu.Lock()
	defer d.mu.Unlock()

	if now.Sub(d.lastCleanup) >= d.ttl {
		checked := 0
		for id, exp := range d.seen {
			if now.After(exp) {
				delete(d.seen, id)
			}
			checked++
			if checked >= 64 {
				break
			}
		}
		d.lastCleanup = now
	}

	if exp, ok := d.seen[updateID]; ok && now.Before(exp) {
		return true
	}
	d.seen[updateID] = now.Add(d.ttl)
	return false
}
