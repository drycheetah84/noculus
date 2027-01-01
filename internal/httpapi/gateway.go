package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/quest-private/meta-backend/internal/dgw"
	"github.com/quest-private/meta-backend/internal/graphapi"
)

// The headset's Presence service keeps a live connection to
// gateway.facebook.com for online status, parties and calls. Headsets flashed
// with --presence open it to this server instead: one POST that stays open in
// both directions, with many streams in it. Most streams ask a question and
// want its answer again each time it changes.

const (
	liveStreams  = 200              // in one connection
	liveConns    = 24               // of one user: several apps on several headsets
	livePause    = 2 * time.Second  // between two looks for news
	liveRefresh  = 45 * time.Second // for what changes by itself, like who is online
	liveSendTime = 20 * time.Second
)

func (s *Server) gatewayRoutes(mux *http.ServeMux) {
	seen := map[string]bool{}
	for _, names := range patchLists(s.Cfg.PatchBundles) {
		for _, host := range names {
			host, _, _ := strings.Cut(host, ":") // a port may follow
			if !seen[host] {
				seen[host] = true
				mux.HandleFunc(host+"/", s.handleGateway)
			}
		}
	}
}

// One connection serves one purpose. Questions come to "streamcontroller", and
// what sets up calls goes to "rpsignaling", see headsetcalls.go.
var serviceRE = regexp.MustCompile(`^(/ws)?/[a-z_]{3,40}$`)

func (s *Server) handleGateway(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/readyz":
		s.handleReady(w, r)
	case r.Method == http.MethodHead && r.URL.Path == "/":
		// the service only sends its requests once this works
	case r.Method == http.MethodPost && serviceRE.MatchString(r.URL.Path):
		s.handleLive(w, r)
	default:
		http.NotFound(w, r)
	}
}

// liveHub wakes the streams when the database has changed.
type liveHub struct {
	mu    sync.Mutex
	news  chan struct{} // closed at the next change
	conns map[string]int
	stop  context.CancelFunc
	n     int
}

func (h *liveHub) wait() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.news
}

// join counts a connection of the user, and says no to too many.
func (h *liveHub) join(s *Server, user string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[user] >= liveConns {
		return false
	}
	if h.conns == nil {
		h.conns, h.news = map[string]int{}, make(chan struct{})
	}
	h.conns[user]++
	if h.n++; h.n == 1 {
		ctx, stop := context.WithCancel(context.Background())
		h.stop = stop
		go func() {
			for ctx.Err() == nil {
				err := s.Store.Pool.Watch(ctx, livePause, func() {
					h.mu.Lock()
					close(h.news)
					h.news = make(chan struct{})
					h.mu.Unlock()
				})
				if ctx.Err() == nil {
					s.Log.Warn("can't watch the database", "err", err)
					time.Sleep(livePause)
				}
			}
		}()
	}
	return true
}

func (h *liveHub) leave(user string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[user]--; h.conns[user] <= 0 {
		delete(h.conns, user)
	}
	if h.n--; h.n == 0 {
		h.stop()
	}
}

type liveConn struct {
	s      *Server
	calls  bool // not for questions; its data has another form
	token  string
	ctx    context.Context
	stop   context.CancelFunc
	noted  func([]byte)
	out    *http.ResponseController
	w      io.Writer
	sendMu sync.Mutex
	gone   bool // nobody may use w any more; under sendMu
	work   sync.WaitGroup

	mu      sync.Mutex
	streams map[uint16]*liveStream
	inCalls map[string]*headsetCall // by the call's name
}

type liveStream struct {
	id     uint16
	method string // such as FBLQ:OCFetchDetailedGroupLiveQuery
	doc    string
	ctx    context.Context
	stop   context.CancelFunc
	asked  bool
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	token := tokenRE.FindString(r.Header.Get("Authorization"))
	if token == "" {
		token = s.requestToken(r)
	}
	p, err := s.Auth.Resolve(r.Context(), token)
	if err != nil {
		// Without a place on the headset's list of trusted names, the service
		// leaves its sign-in out.
		s.Log.Info("live connection without a sign-in", "has_token", token != "")
		w.Header().Set("Connection", "close")
		w.Header().Set("Retry-After", "60")
		writeAPIError(w, http.StatusUnauthorized, "sign in first", "OAuthException", 190)
		return
	}
	who := p.DeviceID
	if p.User != nil {
		who = p.User.ID
	}
	if !s.live.join(s, who) {
		w.Header().Set("Retry-After", "60")
		writeAPIError(w, http.StatusTooManyRequests, "too many connections", "TooMany", 4)
		return
	}
	defer s.live.leave(who)
	ctx, stop := context.WithCancel(r.Context())
	service := path.Base(r.URL.Path)
	c := &liveConn{s: s, calls: service != "streamcontroller", token: token, ctx: ctx, stop: stop, w: w, out: http.NewResponseController(w), streams: map[uint16]*liveStream{}, noted: func([]byte) {}}
	defer func() {
		stop()
		c.mu.Lock()
		left := make([]*headsetCall, 0, len(c.inCalls))
		for _, h := range c.inCalls {
			left = append(left, h)
		}
		c.mu.Unlock()
		for _, h := range left {
			h.peer.Leave()
		}
		c.work.Wait()
		c.sendMu.Lock()
		c.gone = true
		c.sendMu.Unlock()
	}()
	if ip := s.chatNotes.friend(s, r, nil); ip != "" {
		c.noted = func(b []byte) { s.chatNotes.addFor(ip, r, token, b) }
	}
	_ = c.out.EnableFullDuplex() // not needed for HTTP/2
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if c.out.Flush() != nil {
		return
	}
	s.Log.Info("live connection", "user", who, "kind", p.Kind, "service", service)
	// A read doesn't end by itself when sending has failed.
	c.work.Go(func() {
		<-ctx.Done()
		_ = c.out.SetReadDeadline(time.Now())
	})
	in := bufio.NewReader(r.Body)
	for ctx.Err() == nil {
		f, err := dgw.Read(in)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				s.Log.Info("live connection ended", "err", err)
			}
			return
		}
		c.take(ctx, f)
	}
}

func (c *liveConn) send(fs ...dgw.Frame) {
	var b []byte
	for _, f := range fs {
		b = append(b, f.Bytes()...)
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.gone {
		return
	}
	_ = c.out.SetWriteDeadline(time.Now().Add(liveSendTime))
	_, err := c.w.Write(b)
	if err == nil {
		err = c.out.Flush()
	}
	if err != nil {
		c.stop()
	}
}

func (c *liveConn) answer(id uint16, parts ...[]byte) {
	c.send(dgw.Frame{Kind: dgw.Data, Stream: id, Body: dgw.Answer(parts...)})
}

func (c *liveConn) take(ctx context.Context, f dgw.Frame) {
	c.mu.Lock()
	st := c.streams[f.Stream]
	c.mu.Unlock()
	switch f.Kind {
	case dgw.Ping:
		c.send(dgw.Frame{Kind: dgw.Pong})
	case dgw.Open:
		c.open(ctx, f)
	case dgw.Data, dgw.DataPrio:
		if f.WantAck {
			c.send(dgw.Frame{Kind: dgw.Ack, Stream: f.Stream, ID: f.ID})
		}
		if st != nil {
			c.message(st, f.Body)
		}
	case dgw.End, dgw.Close:
		if st == nil {
			return
		}
		st.stop()
		c.mu.Lock()
		delete(c.streams, f.Stream)
		c.mu.Unlock()
		if f.Kind == dgw.End {
			c.send(dgw.Frame{Kind: dgw.End, Stream: f.Stream})
		}
	}
}

func (c *liveConn) open(ctx context.Context, f dgw.Frame) {
	var about map[string]string
	code := "200"
	if c.calls {
		c.noted(f.Body)
	}
	c.mu.Lock()
	old := c.streams[f.Stream]
	if err := json.Unmarshal(f.Body, &about); err != nil {
		code = "400"
	} else if old == nil && len(c.streams) >= liveStreams {
		code = "429"
	} else {
		if old != nil {
			old.stop()
		}
		st := &liveStream{id: f.Stream, method: about["x-dgw-app-XRSS-method"], doc: about["x-dgw-app-XRSS-client_doc_id"]}
		st.ctx, st.stop = context.WithCancel(ctx)
		c.streams[f.Stream] = st
	}
	c.mu.Unlock()
	c.send(dgw.Frame{Kind: dgw.Open, Stream: f.Stream, Body: []byte(code)})
}

func (c *liveConn) message(st *liveStream, body []byte) {
	if c.calls {
		c.callData(st.id, body)
		return
	}
	m, err := dgw.Parse(body)
	if err != nil {
		c.s.Log.Info("live message in an unknown form", "method", st.method, "size", len(body))
		return
	}
	c.noted([]byte(st.method + " " + st.doc + " " + string(body)))
	switch m.Kind {
	case dgw.KindAmend:
		c.answer(st.id, dgw.Amended(m.ID))
	case dgw.KindRequest:
		if !st.asked {
			st.asked = true
			c.work.Go(func() { c.serve(st, m.Body) })
		}
	}
}

// serve answers a stream's question, and again whenever the answer changes.
func (c *liveConn) serve(st *liveStream, body []byte) {
	form, name, _ := strings.Cut(st.method, ":")
	if form != "FBLQ" && form != "FBGQLS" {
		// Such as the older way to say what one is doing. Taken, but not used.
		c.s.Log.Info("live stream without an answer", "method", st.method)
		c.answer(st.id, dgw.Status(dgw.Accepted), dgw.Status(dgw.Started))
		return
	}
	var q struct {
		Variables json.RawMessage `json:"variables"`
	}
	_ = json.Unmarshal(body, &q)
	news := c.s.live.wait()
	last, fixed, err := c.s.Graph.Live(st.ctx, c.token, st.doc, name, q.Variables)
	if err != nil {
		if errors.Is(err, graphapi.ErrNotLive) {
			c.s.Log.Info("live stream for an unknown question", "method", st.method, "doc_id", st.doc)
			c.answer(st.id, dgw.Status(dgw.Accepted), dgw.Status(dgw.Started))
		}
		return
	}
	if form == "FBLQ" {
		c.answer(st.id, dgw.Status(dgw.Accepted), dgw.Status(dgw.Started), dgw.Payload(last))
	} else {
		// A subscription only hears of what happens from now on.
		c.answer(st.id, dgw.Status(dgw.Accepted), dgw.Status(dgw.Started))
	}
	if fixed {
		return
	}
	refresh := time.NewTicker(liveRefresh)
	defer refresh.Stop()
	for {
		select {
		case <-st.ctx.Done():
			return
		case <-news:
		case <-refresh.C:
		}
		news = c.s.live.wait()
		now, _, err := c.s.Graph.Live(st.ctx, c.token, st.doc, name, q.Variables)
		if err != nil {
			return
		}
		if bytes.Equal(now, last) {
			continue
		}
		if _, err := c.s.Auth.Resolve(st.ctx, c.token); err != nil {
			if st.ctx.Err() == nil {
				c.stop() // signed out
			}
			return
		}
		last = now
		c.answer(st.id, dgw.Payload(now))
	}
}

// hideTokens blanks everything that looks like a sign-in of this server.
func hideTokens(s string) string {
	return tokenRE.ReplaceAllString(s, "omu_")
}
