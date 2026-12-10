package access

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"
)

const (
	AdminCookieName      = "whippet_admin_session"
	AdminSessionLifetime = 8 * time.Hour
	maxAdminSessions     = 256
)

type Sessions struct {
	mu       sync.Mutex
	items    map[[32]byte]Session
	viewerMu sync.Mutex
	viewers  map[*viewerGrant]struct{}
}

type Session struct {
	UserID    string
	ExpiresAt time.Time
	reportKey [sha256.Size]byte
}

func NewSessions() *Sessions {
	return &Sessions{items: make(map[[32]byte]Session), viewers: make(map[*viewerGrant]struct{})}
}

func (s *Sessions) Issue(userID, replace string) (string, bool) {
	unlock := s.LockViewers()
	defer unlock()
	value, ok := s.issue(time.Now(), userID, replace)
	if ok {
		s.closeSessionViewersLocked(replace)
	}
	return value, ok
}

func (s *Sessions) issue(now time.Time, userID, replace string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for hash, session := range s.items {
		if !now.Before(session.ExpiresAt) {
			delete(s.items, hash)
		}
	}
	replaceHash := sha256.Sum256([]byte(replace))
	if _, replacing := s.items[replaceHash]; len(s.items) >= maxAdminSessions && !replacing {
		return "", false
	}
	var secret [64]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", false
	}
	value := base64.RawURLEncoding.EncodeToString(secret[:32])
	session := Session{UserID: userID, ExpiresAt: now.Add(AdminSessionLifetime)}
	copy(session.reportKey[:], secret[32:])
	delete(s.items, replaceHash)
	s.items[sha256.Sum256([]byte(value))] = session
	return value, true
}

func (s *Sessions) Lookup(value string, now time.Time) (Session, bool) {
	return s.lookupHash(sha256.Sum256([]byte(value)), now)
}

func (s *Sessions) lookupHash(hash [sha256.Size]byte, now time.Time) (Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.items[hash]
	if ok && !now.Before(session.ExpiresAt) {
		delete(s.items, hash)
		return Session{}, false
	}
	return session, ok
}

func (s *Sessions) Revoke(value string) {
	unlock := s.LockViewers()
	defer unlock()
	if value == "" {
		return
	}
	s.mu.Lock()
	delete(s.items, sha256.Sum256([]byte(value)))
	s.mu.Unlock()
	s.closeSessionViewersLocked(value)
}
