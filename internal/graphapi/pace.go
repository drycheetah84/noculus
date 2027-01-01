package graphapi

import (
	"sync"
	"time"
)

// pace limits how many messages somebody can send. A few in a row are fine.
type pace struct {
	mu   sync.Mutex
	last map[string][]time.Time
}

const (
	paceTime = time.Minute
	paceMost = 30
)

func (p *pace) allow(user string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		p.last = map[string][]time.Time{}
	}
	if len(p.last) > 10000 { // forget those who stopped writing
		for u, l := range p.last {
			if now.Sub(l[len(l)-1]) > paceTime {
				delete(p.last, u)
			}
		}
	}
	l := p.last[user]
	for len(l) > 0 && now.Sub(l[0]) > paceTime {
		l = l[1:]
	}
	if len(l) >= paceMost {
		p.last[user] = l
		return false
	}
	p.last[user] = append(l, now)
	return true
}
