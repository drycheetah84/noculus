package auth

import (
	"sync"
	"time"
)

// Limiter counts failed attempts per key and blocks a key for the rest of
// the window once it has too many. The zero value is ready to use.
type Limiter struct {
	mu   sync.Mutex
	hits map[string]*attempts
}

type attempts struct {
	n     int
	until time.Time
}

const (
	limitWindow   = 15 * time.Minute
	limitFailures = 10
	limitKeys     = 50000
)

// Allow reports whether another attempt may be made.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.hits[key]
	return a == nil || time.Now().After(a.until) || a.n < limitFailures
}

// Fail records a failed attempt.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.hits == nil || len(l.hits) > limitKeys {
		live := map[string]*attempts{}
		for k, a := range l.hits {
			if now.Before(a.until) && a.n >= limitFailures {
				live[k] = a
			}
		}
		l.hits = live
	}
	a := l.hits[key]
	if a == nil || now.After(a.until) {
		a = &attempts{until: now.Add(limitWindow)}
		l.hits[key] = a
	}
	a.n++
}

// Reset forgets a key after a success.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}
