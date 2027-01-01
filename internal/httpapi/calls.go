package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/quest-private/meta-backend/internal/calls"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

// Calls on the website. The browser sends its description of the connection
// with the request to join, and asks for news after that. The room is the
// party, which headsets use too.

const (
	newsWait = 20 * time.Second // that a request for news stays open
	callGone = 50 * time.Second // without a request for news, the page is gone
)

// RunCalls opens the port for sound and pictures until ctx ends.
func (s *Server) RunCalls(ctx context.Context) {
	if s.Cfg.CallsListen == "" {
		return
	}
	udp, err := net.ListenPacket("udp", s.Cfg.CallsListen)
	if err != nil {
		s.Log.Error("no calls: the port can't be used", "err", err)
		return
	}
	tcp, err := net.Listen("tcp", s.Cfg.CallsListen)
	if err != nil {
		s.Log.Warn("calls only work over UDP", "err", err)
		tcp = nil
	}
	c, err := calls.New(calls.Config{UDP: udp, TCP: tcp, PublicIP: s.Cfg.CallsIP})
	if err != nil {
		s.Log.Error("no calls", "err", err)
		return
	}
	s.calls.Store(c)
	s.Log.Info("calls are open", "addr", s.Cfg.CallsListen)
	<-ctx.Done()
	c.Close()
}

// callsInUse counts how many connections a user has in a party, because only
// the last one to end takes them out of it.
type callsInUse struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *callsInUse) add(user, party string, d int) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	k := user + " " + party
	c.n[k] += d
	if c.n[k] <= 0 {
		delete(c.n, k)
		return 0
	}
	return c.n[k]
}

// joinRoom adds a connection to the call of a party that the user is in.
func (s *Server) joinRoom(u store.User, party, offer string, to calls.Events) (p *calls.Peer, answer, id string, err error) {
	c := s.calls.Load()
	if c == nil {
		return nil, "", "", graphapi.UserError("This server has no calls.")
	}
	name := u.DisplayName
	if name == "" {
		name = u.Username
	}
	id = u.OculusID + ":" + randomHex(8)
	s.inCall.add(u.ID, party, 1)
	p, answer, err = c.Join(party, calls.Person{ID: id, User: u.OculusID, Name: name}, offer, to)
	if err != nil {
		s.leftRoom(u.ID, party)
	}
	if errors.Is(err, calls.ErrFull) {
		err = graphapi.UserError("The call is full.")
	}
	return p, answer, id, err
}

func (s *Server) leftRoom(user, party string) {
	if s.inCall.add(user, party, -1) > 0 {
		return
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := s.Graph.LeaveCall(ctx, user, party); err != nil {
		s.Log.Error("still in the party after a call", "err", err)
	}
}

type webCall struct {
	s     *Server
	id    string
	user  store.User
	party string
	peer  *calls.Peer

	mu    sync.Mutex
	news  []map[string]any
	first int           // number of news[0]
	more  chan struct{} // closed when there is more
	asked time.Time
	over  bool
}

type webCalls struct {
	mu sync.Mutex
	m  map[string]*webCall
}

func (w *webCall) tell(kind string, what any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.news = append(w.news, map[string]any{"kind": kind, "data": what})
	if len(w.news) > 200 {
		w.news, w.first = w.news[1:], w.first+1
	}
	close(w.more)
	w.more = make(chan struct{})
}

func (w *webCall) Offer(sdp string)        { w.tell("offer", sdp) }
func (w *webCall) People(p []calls.Person) { w.tell("people", p) }
func (w *webCall) Left() {
	w.tell("over", nil)
	w.s.leftRoom(w.user.ID, w.party)
	time.AfterFunc(newsWait, func() {
		w.s.webCalls.mu.Lock()
		delete(w.s.webCalls.m, w.id)
		w.s.webCalls.mu.Unlock()
	})
	w.mu.Lock()
	w.over = true
	w.mu.Unlock()
}

// watch ends the call of a page that was closed without a word.
func (w *webCall) watch() {
	for {
		time.Sleep(callGone / 5)
		w.mu.Lock()
		over, gone := w.over, time.Since(w.asked) > callGone
		w.mu.Unlock()
		if over {
			return
		}
		if gone {
			w.peer.Leave()
			return
		}
	}
}

func (s *Server) callRoutes(on func(string, webHandler)) {
	on("POST /web/chats/{id}/call", func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
		var req struct{ SDP string }
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		if s.calls.Load() == nil {
			return nil, graphapi.UserError("This server has no calls.")
		}
		party, err := s.Graph.StartCall(r.Context(), u, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		w := &webCall{s: s, id: randomHex(16), user: u, party: party, more: make(chan struct{}), asked: time.Now()}
		p, answer, me, err := s.joinRoom(u, party, req.SDP, w)
		if errors.Is(err, calls.ErrOffer) {
			s.Log.Info("a browser's call didn't fit", "err", err)
			err = graphapi.UserError("Your browser can't make calls here.")
		}
		if err != nil {
			return nil, err
		}
		w.peer = p
		s.webCalls.mu.Lock()
		if s.webCalls.m == nil {
			s.webCalls.m = map[string]*webCall{}
		}
		s.webCalls.m[w.id] = w
		s.webCalls.mu.Unlock()
		go w.watch()
		return map[string]any{"id": w.id, "sdp": answer, "me": me}, nil
	})
	with := func(f func(*http.Request, *webCall) (any, error)) webHandler {
		return func(_ http.ResponseWriter, r *http.Request, u store.User) (any, error) {
			s.webCalls.mu.Lock()
			w := s.webCalls.m[r.PathValue("call")]
			s.webCalls.mu.Unlock()
			if w == nil || w.user.ID != u.ID {
				return nil, store.ErrNotFound
			}
			return f(r, w)
		}
	}
	on("GET /web/calls/{call}", with(func(r *http.Request, w *webCall) (any, error) {
		var after int
		_ = json.Unmarshal([]byte(r.URL.Query().Get("after")), &after)
		end := time.After(newsWait)
		for {
			w.mu.Lock()
			w.asked = time.Now()
			news, next, more := w.news[min(max(after-w.first, 0), len(w.news)):], w.first+len(w.news), w.more
			w.mu.Unlock()
			if len(news) > 0 {
				return map[string]any{"news": news, "next": next}, nil
			}
			select {
			case <-more:
			case <-end:
				return map[string]any{"news": []any{}, "next": next}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
	}))
	on("POST /web/calls/{call}", with(func(r *http.Request, w *webCall) (any, error) {
		var req struct {
			Answer        string
			State         bool
			Muted, Camera bool
		}
		if err := readWeb(r, &req); err != nil {
			return nil, err
		}
		if req.Answer != "" {
			if err := w.peer.Answer(req.Answer); err != nil {
				return nil, graphapi.UserError("The call got confused. Join again.")
			}
		}
		if req.State {
			w.peer.State(req.Muted, req.Camera)
		}
		return nil, nil
	}))
	on("DELETE /web/calls/{call}", with(func(_ *http.Request, w *webCall) (any, error) {
		w.peer.Leave()
		return nil, nil
	}))
}

// callOf says who is in the call of a chat, for its page.
func (s *Server) callOf(ctx context.Context, chat string) []string {
	out := []string{}
	c := s.calls.Load()
	p, err := s.Store.PartyByGroup(ctx, chat)
	if c == nil || err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, x := range c.People(p.ID) {
		if !seen[x.User] {
			seen[x.User] = true
			out = append(out, x.Name)
		}
	}
	return out
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
