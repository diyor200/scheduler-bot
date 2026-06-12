package main

import (
	"sync"
	"time"
)

type Step int

const (
	StepIdle Step = iota
	StepAwaitMessage
	StepAwaitGroup
	StepAwaitTime
	StepAwaitDays
	StepConfirm
)

// Session holds the in-progress setup state for one user
type Session struct {
	Step       Step
	Message    string
	GroupID    int64
	GroupTitle string
	Hour       int
	Minute     int
	Weekdays   []time.Weekday
	UpdatedAt  time.Time
}

type SessionStore struct {
	mu       sync.Mutex
	sessions map[int64]*Session
}

func NewSessionStore() *SessionStore {
	return &SessionStore{
		sessions: make(map[int64]*Session),
	}
}

func (s *SessionStore) Get(userID int64) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[userID]
	if !ok {
		return nil
	}
	return sess
}

func (s *SessionStore) Set(userID int64, sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess.UpdatedAt = time.Now()
	s.sessions[userID] = sess
}

func (s *SessionStore) Delete(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, userID)
}

func (s *SessionStore) GetOrCreate(userID int64) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[userID]
	if !ok {
		sess = &Session{Step: StepIdle, UpdatedAt: time.Now()}
		s.sessions[userID] = sess
	}
	return sess
}
