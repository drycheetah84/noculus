package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A bridge lets somebody help with a headset that is connected to another
// computer. "noculus-patcher bridge" runs there, asks for work and decides by
// itself what it does; its owner gives the code to the helper. The server only
// passes requests and answers on and keeps nothing after the bridge closed.

const (
	bridgeLife  = 3 * time.Hour
	bridgeQuiet = 75 * time.Second // the computer went away
	bridgeWait  = 25 * time.Second // of one request, below every proxy's limit
	maxBridges  = 8
	maxResults  = 16
	bridgeBody  = 12 << 20
)

type bridgeJob struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // shell or screenshot
	Command string `json:"command,omitempty"`
}

type bridgeResult struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Refused string `json:"refused,omitempty"` // why it didn't run
	Output  []byte `json:"output"`
}

type bridge struct {
	host, code [32]byte
	born, seen time.Time
	ip         string // of the computer
	jobs       chan bridgeJob
	open       map[string]chan bridgeResult // filled once
	order      []string
}

type bridges struct {
	mu  sync.Mutex
	all []*bridge
}

var bridgeSecretRE = regexp.MustCompile(`^[a-z2-7]{32}$`)

func bridgeSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return strings.ToLower(base32.StdEncoding.EncodeToString(b))
}

// near is whether a computer in the same network has a bridge open.
func (l *bridges) near(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.all {
		if sameHome(b.ip, ip) {
			return true
		}
	}
	return false
}

// find returns the live bridge of a secret, as its computer or its helper.
func (l *bridges) find(secret string, host bool) *bridge {
	h := sha256.Sum256([]byte(secret))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep()
	for _, b := range l.all {
		if host && b.host == h || !host && b.code == h {
			if host {
				b.seen = time.Now()
			}
			return b
		}
	}
	return nil
}

func (l *bridges) sweep() {
	kept := l.all[:0]
	for _, b := range l.all {
		if time.Since(b.born) < bridgeLife && time.Since(b.seen) < bridgeQuiet {
			kept = append(kept, b)
		}
	}
	clear(l.all[len(kept):])
	l.all = kept
}

func (s *Server) bridgeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /bridge", s.bridgeOpen)
	mux.HandleFunc("DELETE /bridge", s.bridgeClose)
	mux.HandleFunc("POST /bridge/next", s.bridgeNext)
	mux.HandleFunc("POST /bridge/run", s.bridgeRun)
	mux.HandleFunc("GET /bridge/result/{id}", s.bridgeResult)
	mux.HandleFunc("GET /bridge/notes", func(w http.ResponseWriter, r *http.Request) {
		if b := s.bridgeOf(w, r, false); b != nil {
			s.bridges.mu.Lock()
			ip := b.ip
			s.bridges.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"notes": s.chatNotes.near(ip)})
		}
	})
}

func (s *Server) bridgeOpen(w http.ResponseWriter, r *http.Request) {
	key := "bridge|" + clientIP(r)
	if !s.codes.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many bridges. Try again later.", "TooManyRequests", 429)
		return
	}
	s.codes.Fail(key)
	// After a restart of the server a computer opens its bridge again, with the
	// secrets it had.
	var again struct{ Host, Code string }
	if err := decodeJSONBody(r, &again, 1<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	host, code := bridgeSecret(), bridgeSecret()
	if again.Host != "" || again.Code != "" {
		if !bridgeSecretRE.MatchString(again.Host) || !bridgeSecretRE.MatchString(again.Code) || again.Host == again.Code || s.bridges.find(again.Host, true) != nil || s.bridges.find(again.Code, false) != nil {
			writeAPIError(w, http.StatusBadRequest, "This bridge can't be opened again.", "BadRequest", 400)
			return
		}
		host, code = again.Host, again.Code
	}
	b := &bridge{ip: clientIP(r), host: sha256.Sum256([]byte(host)), code: sha256.Sum256([]byte(code)), born: time.Now(), seen: time.Now(), jobs: make(chan bridgeJob, 4), open: map[string]chan bridgeResult{}}
	s.bridges.mu.Lock()
	s.bridges.sweep()
	full := len(s.bridges.all) >= maxBridges
	if !full {
		s.bridges.all = append(s.bridges.all, b)
	}
	s.bridges.mu.Unlock()
	if full {
		writeAPIError(w, http.StatusServiceUnavailable, "Too many people use a bridge right now. Try again later.", "Busy", 503)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"host": host, "code": code, "minutes": int(bridgeLife.Minutes())})
}

// bridgeOf answers for secrets that belong to no open bridge.
func (s *Server) bridgeOf(w http.ResponseWriter, r *http.Request, host bool) *bridge {
	key := "bridgeguess|" + clientIP(r)
	if !s.codes.Allow(key) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many wrong codes. Try again later.", "TooManyRequests", 429)
		return nil
	}
	b := s.bridges.find(extractBearerToken(r.Header.Get("Authorization")), host)
	if b == nil {
		s.codes.Fail(key)
		writeAPIError(w, http.StatusNotFound, "This bridge is closed.", "NotFound", 404)
	}
	return b
}

func (s *Server) bridgeClose(w http.ResponseWriter, r *http.Request) {
	b := s.bridgeOf(w, r, true)
	if b == nil {
		return
	}
	s.bridges.mu.Lock()
	b.seen = time.Time{}
	s.bridges.sweep()
	s.bridges.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// bridgeNext takes the result of the last job, if any, and waits for another.
func (s *Server) bridgeNext(w http.ResponseWriter, r *http.Request) {
	b := s.bridgeOf(w, r, true)
	if b == nil {
		return
	}
	var res bridgeResult
	if err := decodeJSONBody(r, &res, bridgeBody); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error(), "BadRequest", 400)
		return
	}
	if res.ID != "" {
		s.bridges.mu.Lock()
		c := b.open[res.ID]
		s.bridges.mu.Unlock()
		if c != nil {
			select {
			case c <- res:
			default: // sent twice
			}
		}
	}
	select {
	case j := <-b.jobs:
		writeJSON(w, http.StatusOK, j)
	case <-time.After(bridgeWait):
		writeJSON(w, http.StatusOK, bridgeJob{})
	case <-r.Context().Done():
	}
}

func (s *Server) bridgeRun(w http.ResponseWriter, r *http.Request) {
	b := s.bridgeOf(w, r, false)
	if b == nil {
		return
	}
	var j bridgeJob
	if err := decodeJSONBody(r, &j, 16<<10); err != nil || j.Kind != "shell" && j.Kind != "screenshot" {
		writeAPIError(w, http.StatusBadRequest, "kind must be shell or screenshot", "BadRequest", 400)
		return
	}
	j.ID = bridgeSecret()
	s.bridges.mu.Lock()
	defer s.bridges.mu.Unlock()
	select {
	case b.jobs <- j:
	default:
		writeAPIError(w, http.StatusConflict, "Earlier commands are still waiting.", "Conflict", 409)
		return
	}
	b.open[j.ID] = make(chan bridgeResult, 1)
	if b.order = append(b.order, j.ID); len(b.order) > maxResults {
		delete(b.open, b.order[0])
		b.order = b.order[1:]
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": j.ID})
}

// bridgeResult waits for a result; 202 means ask again. Each is given once.
func (s *Server) bridgeResult(w http.ResponseWriter, r *http.Request) {
	b := s.bridgeOf(w, r, false)
	if b == nil {
		return
	}
	id := r.PathValue("id")
	s.bridges.mu.Lock()
	c := b.open[id]
	s.bridges.mu.Unlock()
	if c == nil {
		writeAPIError(w, http.StatusNotFound, "no such command", "NotFound", 404)
		return
	}
	select {
	case res := <-c:
		s.bridges.mu.Lock()
		delete(b.open, id)
		s.bridges.mu.Unlock()
		writeJSON(w, http.StatusOK, res)
	case <-time.After(bridgeWait):
		writeJSON(w, http.StatusAccepted, map[string]any{"waiting": true})
	case <-r.Context().Done():
	}
}
