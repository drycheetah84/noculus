package httpapi

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/pion/webrtc/v4"

	"github.com/quest-private/meta-backend/internal/calls"
	"github.com/quest-private/meta-backend/internal/dgw"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/rtcmsg"
	"github.com/quest-private/meta-backend/internal/store"
)

// Calls on a headset. Its Presence service sends its messages over a live
// connection of their own ("rpsignaling") and joins the same rooms as the
// website. The messages follow the definitions in its library; no headset has
// confirmed yet that it likes the answers.

// Body fields of the messages used here.
const (
	bJoin, bJoined           = 1, 2
	bMedia, bMediaAnswer     = 3, 4
	bHangup, bIce            = 5, 6
	bDismiss, bState         = 10, 11
	bOwnMedia, bOwnMediaDone = 15, 16
	bDataDone                = 19
	bUpdate, bUpdated        = 30, 31
	bNotified, bEventDone    = 33, 37
	bUnsubscribed            = 41
)

// callRoomRE is a call's name: the ID of its "door", which is the party's.
var callRoomRE = regexp.MustCompile(`^ROOM:([0-9]{1,20})$`)

type headsetCall struct {
	c      *liveConn
	stream uint16
	user   store.User
	party  string
	server string // the server's name for this session
	first  rtcmsg.Message
	peer   *calls.Peer

	mu            sync.Mutex
	sent          int
	people, media int64 // versions
}

func (h *headsetCall) ask(kind int32, field int16, body rtcmsg.Struct) {
	h.mu.Lock()
	h.sent++
	n := h.sent
	h.mu.Unlock()
	h.c.callMessage(h.stream, h.first.Request(kind, h.server+"-"+strconv.Itoa(n), h.server, field, body))
}

func (h *headsetCall) Offer(sdp string) {
	h.mu.Lock()
	from := h.media
	h.media++
	h.mu.Unlock()
	h.ask(rtcmsg.ServerMediaUpdate, bMedia, rtcmsg.Struct{1: rtcmsg.I64(from), 2: rtcmsg.I64(from + 1), 3: mediaOf(sdp), 4: rtcmsg.Struct{1: sdp}})
}

func (h *headsetCall) People(l []calls.Person) {
	h.mu.Lock()
	h.people++
	v := h.people
	h.mu.Unlock()
	const connected = 9
	states, names, seen := rtcmsg.Map{}, rtcmsg.Map{}, map[string]bool{}
	for _, p := range l {
		if !seen[p.User] {
			seen[p.User] = true
			states = append(states, rtcmsg.Entry{Key: p.User, Value: rtcmsg.Struct{1: rtcmsg.I32(connected)}})
			names = append(names, rtcmsg.Entry{Key: p.User, Value: rtcmsg.Struct{1: p.Name}})
		}
	}
	h.ask(rtcmsg.ConferenceState, bState, rtcmsg.Struct{1: rtcmsg.I64(v), 2: states, 3: names})
}

func (h *headsetCall) Left() {
	const ended = 0
	h.ask(rtcmsg.Dismiss, bDismiss, rtcmsg.Struct{1: rtcmsg.I32(ended)})
	h.c.forget(h)
	h.c.s.leftRoom(h.user.ID, h.party)
}

// mediaOf lists what the others send, as the headset wants to have it besides
// the description itself.
func mediaOf(sdp string) rtcmsg.List {
	out, at := rtcmsg.List{}, map[string]int{}
	sections := strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\nm=")
	for _, m := range sections[1:] {
		kind := int32(-1)
		if strings.HasPrefix(m, "audio ") {
			kind = 0
		} else if strings.HasPrefix(m, "video ") {
			kind = 1
		}
		if kind < 0 || !strings.Contains(m, "\na=sendrecv") && !strings.Contains(m, "\na=sendonly") {
			continue
		}
		var stream, track string
		ssrcs, seen := rtcmsg.List{}, map[int64]bool{}
		for _, l := range strings.Split(m, "\n") {
			if v, ok := strings.CutPrefix(l, "a=msid:"); ok {
				stream, track, _ = strings.Cut(v, " ")
			} else if v, ok := strings.CutPrefix(l, "a=ssrc:"); ok {
				id, _, _ := strings.Cut(v, " ")
				if n, err := strconv.ParseInt(id, 10, 64); err == nil && !seen[n] {
					seen[n] = true
					ssrcs = append(ssrcs, rtcmsg.I64(n))
				}
			}
		}
		if stream == "" || len(ssrcs) == 0 {
			continue
		}
		i, ok := at[stream]
		if !ok {
			i = len(out)
			at[stream] = i
			out = append(out, rtcmsg.Struct{1: stream, 2: rtcmsg.List{}})
		}
		owner, _, _ := strings.Cut(stream, ":")
		s := out[i].(rtcmsg.Struct)
		s[2] = append(s[2].(rtcmsg.List), rtcmsg.Struct{1: rtcmsg.I32(kind), 2: track, 3: ssrcs, 4: true, 7: owner, 8: rtcmsg.I32(kind)})
	}
	return out
}

func (c *liveConn) callMessage(stream uint16, m rtcmsg.Message) {
	c.send(dgw.Frame{Kind: dgw.Data, Stream: stream, Body: rtcmsg.Wrap(rtcmsg.Calls, m.Bytes())})
}

func (c *liveConn) forget(h *headsetCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inCalls[h.first.Conference()] == h {
		delete(c.inCalls, h.first.Conference())
	}
}

// callData takes what the headset sends about calls.
func (c *liveConn) callData(stream uint16, b []byte) {
	p := c.s.callPacker()
	service, payload, err := p.Unwrap(b)
	if err != nil || service != rtcmsg.Calls {
		c.s.Log.Info("live data that isn't about calls", "service", service, "size", len(b), "err", err)
		return
	}
	m, err := p.Parse(payload)
	// The values can be private, the numbers of the fields are not.
	c.s.Log.Info("call message", "type", m.Type(), "answer", m.IsAnswer(), "status", m.Status(), "named", callRoomRE.MatchString(m.Conference()), "fields", fieldsOf(m.Body), "err", err)
	if note, e := json.Marshal(map[string]any{"header": printable(m.Header), "body": printable(m.Body)}); e == nil {
		c.noted(note)
	}
	if err != nil {
		if m.Header != nil && !m.IsAnswer() {
			c.callMessage(stream, m.Answer(400, "can't be read", 0, nil))
		}
		return
	}
	c.mu.Lock()
	h := c.inCalls[m.Conference()]
	c.mu.Unlock()
	if m.IsAnswer() {
		if a := m.Body.Struct(bMediaAnswer).Struct(2); m.Type() == rtcmsg.ServerMediaUpdate && h != nil && a != nil {
			sdp, err := p.Description(a)
			if err == nil {
				err = h.peer.Answer(sdp)
			}
			if err != nil {
				c.s.Log.Info("a headset's answer didn't fit", "err", err)
			}
		}
		return
	}
	done := func(field int16, body rtcmsg.Struct) { c.callMessage(stream, m.Answer(200, "", field, body)) }
	switch t := m.Type(); {
	case t == rtcmsg.Join:
		c.joinCall(stream, m, h)
	case t == rtcmsg.Ping:
		done(0, nil)
	case h == nil:
		c.callMessage(stream, m.Answer(404, "not in this call", 0, nil))
	case t == rtcmsg.Hangup:
		done(0, nil)
		h.peer.Leave()
	case t == rtcmsg.IceCandidate:
		for _, x := range m.Body.Struct(bIce).List(1) {
			if x, ok := x.(rtcmsg.Struct); ok {
				mid, at := x.Text(3), uint16(x.Int(2))
				_ = h.peer.Candidate(webrtc.ICECandidateInit{Candidate: x.Text(1), SDPMid: &mid, SDPMLineIndex: &at})
			}
		}
		done(0, nil)
	case t == rtcmsg.ClientMediaUpdate:
		c.ownMedia(stream, m, h)
	case t == rtcmsg.Update:
		u := m.Body.Struct(bUpdate)
		a := rtcmsg.Struct{2: u.Text(2)}
		if v, ok := u[3].(int64); ok {
			a[3] = rtcmsg.I32(v)
		}
		done(bUpdated, a)
	case t == rtcmsg.Notify:
		done(bNotified, rtcmsg.Struct{})
	case t == rtcmsg.ClientEvent:
		done(bEventDone, rtcmsg.Struct{})
	case t == rtcmsg.DataMessage:
		done(bDataDone, rtcmsg.Struct{})
	case t == rtcmsg.Unsubscribe:
		done(bUnsubscribed, rtcmsg.Struct{})
	case t == rtcmsg.Subscription:
		done(0, nil)
	default:
		c.callMessage(stream, m.Answer(400, "not supported", 0, nil))
	}
}

func (c *liveConn) joinCall(stream uint16, m rtcmsg.Message, old *headsetCall) {
	no := func(status int32, why string) { c.callMessage(stream, m.Answer(status, why, 0, nil)) }
	u, err := c.s.Graph.UserOf(c.ctx, c.token)
	room := callRoomRE.FindStringSubmatch(m.Conference())
	if err != nil || room == nil {
		c.s.Log.Info("a headset's call to nowhere", "signed_in", err == nil, "size", len(m.Conference()))
		no(404, "no such call")
		return
	}
	sdp, err := c.s.callPacker().Description(m.Body.Struct(bJoin).Struct(1))
	if err != nil {
		c.s.Log.Info("a headset's call without a description", "err", err)
		no(400, "no description")
		return
	}
	if old != nil {
		old.peer.Leave()
	}
	if err := c.s.Graph.JoinCall(c.ctx, u, room[1]); err != nil {
		status := int32(500)
		var said graphapi.UserError
		switch {
		case errors.Is(err, store.ErrNotFound):
			status = 404
		case errors.Is(err, graphapi.ErrRefused), errors.As(err, &said):
			status = 401
		default:
			c.s.Log.Error("a headset can't join a call", "err", err)
		}
		no(status, "can't join")
		return
	}
	h := &headsetCall{c: c, stream: stream, user: u, party: room[1], server: randomHex(8), first: m}
	// What the room says first has to wait for the answer.
	gate := &afterAnswer{Events: h, open: make(chan struct{})}
	peer, answer, _, err := c.s.joinRoom(u, h.party, sdp, gate)
	if err != nil {
		c.s.Log.Info("a headset's call didn't fit", "err", err)
		no(400, "can't connect")
		return
	}
	h.peer = peer
	c.mu.Lock()
	if c.inCalls == nil {
		c.inCalls = map[string]*headsetCall{}
	}
	c.inCalls[m.Conference()] = h
	c.mu.Unlock()
	const throughServer = 1
	c.callMessage(stream, m.Answer(200, "", bJoined, rtcmsg.Struct{1: rtcmsg.Struct{1: answer}, 2: rtcmsg.Map{}, 10: false, 12: true, 13: rtcmsg.I32(throughServer), 15: true}).SetServer(h.server))
	close(gate.open)
	c.s.Log.Info("a headset joined a call")
}

// ownMedia is the headset switching its microphone or camera.
func (c *liveConn) ownMedia(stream uint16, m rtcmsg.Message, h *headsetCall) {
	in := m.Body.Struct(bOwnMedia)
	out := rtcmsg.Struct{1: rtcmsg.I64(in.Int(2))}
	if o := in.Struct(4); o != nil {
		sdp, err := c.s.callPacker().Description(o)
		if err == nil {
			sdp, err = h.peer.Offer(sdp)
		}
		if err != nil {
			c.s.Log.Info("a headset's change didn't fit", "err", err)
			c.callMessage(stream, m.Answer(400, "can't be used", 0, nil))
			return
		}
		out[2] = rtcmsg.Struct{1: sdp}
	}
	muted, camera, known := true, false, false
	for _, u := range in.List(3) {
		u, _ := u.(rtcmsg.Struct)
		for _, e := range u.Struct(2).Map(1) {
			t, _ := e.Value.(rtcmsg.Struct)
			label, has := t[5].(int64)
			switch known = known || has; {
			case has && label == 0:
				muted = !t.Bool(1)
			case has && label == 1:
				camera = t.Bool(1)
			}
		}
	}
	if known {
		h.peer.State(muted, camera)
	}
	c.callMessage(stream, m.Answer(200, "", bOwnMediaDone, out))
}

// afterAnswer holds a room's events back until the headset has its answer.
type afterAnswer struct {
	calls.Events
	open chan struct{}
}

func (a *afterAnswer) Offer(s string)          { <-a.open; a.Events.Offer(s) }
func (a *afterAnswer) People(l []calls.Person) { <-a.open; a.Events.People(l) }
func (a *afterAnswer) Left()                   { <-a.open; a.Events.Left() }

func (s *Server) callPacker() *rtcmsg.Packer {
	s.packOnce.Do(func() {
		p, err := rtcmsg.NewPacker(s.Cfg.CallsDictionary)
		if err != nil {
			s.Log.Error("the dictionary for calls can't be used", "err", err)
			p, _ = rtcmsg.NewPacker("")
		}
		s.packer = p
	})
	return s.packer
}

func fieldsOf(s rtcmsg.Struct) []int {
	out := []int{}
	for id, v := range s {
		out = append(out, int(id))
		if v, ok := v.(rtcmsg.Struct); ok {
			for in := range v {
				out = append(out, int(id)*1000+int(in))
			}
		}
	}
	return out
}

// printable makes a message fit for JSON.
func printable(v any) any {
	switch v := v.(type) {
	case rtcmsg.Struct:
		out := map[string]any{}
		for id, x := range v {
			out[strconv.Itoa(int(id))] = printable(x)
		}
		return out
	case rtcmsg.List:
		out := []any{}
		for _, x := range v {
			out = append(out, printable(x))
		}
		return out
	case rtcmsg.Map:
		out := [][2]any{}
		for _, e := range v {
			out = append(out, [2]any{printable(e.Key), printable(e.Value)})
		}
		return out
	}
	return v
}
