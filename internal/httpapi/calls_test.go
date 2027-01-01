package httpapi

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/quest-private/meta-backend/internal/calls"
	"github.com/quest-private/meta-backend/internal/dgw"
	"github.com/quest-private/meta-backend/internal/rtcmsg"
	"github.com/quest-private/meta-backend/internal/store"
)

// phone is the WebRTC side of somebody in a call.
type phone struct {
	pc    *webrtc.PeerConnection
	heard chan string
}

func newPhone(t *testing.T) (p *phone, offer string) {
	t.Helper()
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	must(t, err)
	p = &phone{pc, make(chan string, 20)}
	mic, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "mic", "me")
	must(t, err)
	_, err = pc.AddTrack(mic)
	must(t, err)
	pc.OnTrack(func(r *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, err := r.ReadRTP(); err == nil {
			p.heard <- r.StreamID()
		}
	})
	stop := make(chan bool)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				_ = mic.WriteSample(media.Sample{Data: []byte{0xf8, 0xff, 0xfe}, Duration: 20 * time.Millisecond})
			}
		}
	}()
	t.Cleanup(func() { close(stop); _ = pc.Close() })
	o, err := pc.CreateOffer(nil)
	must(t, err)
	must(t, pc.SetLocalDescription(o))
	return p, o.SDP
}

func (p *phone) answer(t *testing.T, offer string) string {
	t.Helper()
	must(t, p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}))
	a, err := p.pc.CreateAnswer(nil)
	must(t, err)
	must(t, p.pc.SetLocalDescription(a))
	return a.SDP
}

func (p *phone) hears(t *testing.T, who string) {
	t.Helper()
	select {
	case id := <-p.heard:
		if !strings.HasPrefix(id, who+":") {
			t.Fatal("heard", id, "instead of", who)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("never heard", who)
	}
}

func (h *headset) write(f dgw.Frame) {
	h.t.Helper()
	_, err := h.out.Write(f.Bytes())
	must(h.t, err)
}

// callMessage waits for a message of the type, and may look at others.
func (h *headset) callMessage(p *rtcmsg.Packer, kind int64, answer bool) rtcmsg.Message {
	h.t.Helper()
	for range 30 {
		f := h.next(10 * time.Second)
		if f == nil {
			break
		}
		if f.Kind != dgw.Data {
			continue
		}
		s, _, err := rtcmsg.Read(f.Body)
		must(h.t, err)
		if s.Int(2) != rtcmsg.Calls {
			h.t.Fatal(s)
		}
		m, err := p.Parse([]byte(s.Text(1)))
		must(h.t, err)
		if m.Type() == kind && m.IsAnswer() == answer {
			return m
		}
	}
	h.t.Fatal("never came:", kind, answer)
	return rtcmsg.Message{}
}

func TestHeadsetCall(t *testing.T) {
	w := newWorld(t)
	c, err := calls.New(calls.Config{})
	must(t, err)
	w.s.calls.Store(c)
	t.Cleanup(c.Close)
	w.s.Cfg.GatewayHost = "gw.example.test"
	direct := httptest.NewUnstartedServer(w.s.gatewayServer(nil).Handler)
	direct.EnableHTTP2 = true
	direct.StartTLS()
	t.Cleanup(direct.Close)
	ctx := t.Context()
	g, err := w.s.Store.CreateGroup(ctx, store.Group{Creator: w.a.ID, IsDirect: true}, []string{w.b.ID})
	must(t, err)

	// Alice calls from the website; Bobby's headset is invited and joins.
	alice, offer := newPhone(t)
	web := []string{"X-Noculus", "1", "Cookie", "noculus=" + w.ta}
	if r := w.call("POST", "/web/chats/"+g.ID+"/call", "", map[string]any{"sdp": offer}, "X-Noculus", "1"); r.code != 401 {
		t.Fatal(r.code)
	}
	r := w.want(200, w.call("POST", "/web/chats/"+g.ID+"/call", w.ta, map[string]any{"sdp": offer}, web...))
	id := r.str("id")
	must(t, alice.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: r.str("sdp")}))
	party, err := w.s.Store.PartyByGroup(ctx, g.ID)
	must(t, err)
	if in, _ := w.s.Store.InvitedParties(ctx, w.b.ID); len(in) != 1 || in[0].ID != party.ID {
		t.Fatal("nobody rang", in)
	}
	if r := w.call("GET", "/web/calls/"+id, w.tb, nil, "X-Noculus", "1"); r.code != 404 {
		t.Fatal("somebody else's call", r.code)
	}

	p, err := rtcmsg.NewPacker(filepath.Join(t.TempDir(), "none"))
	must(t, err)
	h, code := connectTo(t, direct, "/rpsignaling", "gw.example.test", w.tb)
	if code != 200 {
		t.Fatal(code)
	}
	h.write(dgw.Frame{Kind: dgw.Open, Stream: 1, Body: []byte("{}")})
	h.expect(dgw.Open, 1, "200")
	say := func(room string, kind int32, field int16, body rtcmsg.Struct) {
		m := rtcmsg.Message{Header: rtcmsg.Struct{1: rtcmsg.I32(kind), 2: room, 3: "t", 9: "session"}, Body: rtcmsg.Struct{field: body}}
		h.write(dgw.Frame{Kind: dgw.Data, Stream: 1, WantAck: true, Body: rtcmsg.Wrap(rtcmsg.Calls, m.Bytes())})
	}
	for _, room := range []string{"ROOM:1", "nonsense"} {
		say(room, rtcmsg.Join, bJoin, rtcmsg.Struct{1: rtcmsg.Struct{1: offer}})
		if m := h.callMessage(p, rtcmsg.Join, true); m.Status() != 404 || m.Conference() != room {
			t.Fatal(m)
		}
	}
	bobby, offer := newPhone(t)
	room := "ROOM:" + party.ID
	say(room, rtcmsg.Join, bJoin, rtcmsg.Struct{1: rtcmsg.Struct{1: offer}, 2: rtcmsg.List{rtcmsg.I32(4)}})
	m := h.callMessage(p, rtcmsg.Join, true)
	if m.Status() != 200 || m.Transaction() != "t" || m.Header.Text(14) == "" || m.Header.Text(9) != "session" {
		t.Fatal(m)
	}
	must(t, bobby.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: m.Body.Struct(bJoined).Struct(1).Text(1)}))
	m = h.callMessage(p, rtcmsg.ConferenceState, false)
	if l := m.Body.Struct(bState).Map(2); len(l) != 2 || l[0].Key != w.a.OculusID || l[0].Value.(rtcmsg.Struct).Int(1) != 9 || m.Body.Struct(bState).Map(3)[1].Value.(rtcmsg.Struct).Text(1) != "Bobby" {
		t.Fatal(l)
	}
	m = h.callMessage(p, rtcmsg.ServerMediaUpdate, false)
	up := m.Body.Struct(bMedia)
	src, _ := up.List(3)[0].(rtcmsg.Struct)
	if one := src.List(2)[0].(rtcmsg.Struct); len(up.List(3)) != 1 || one.Text(7) != w.a.OculusID || one.Int(1) != 0 || len(one.List(3)) == 0 || !one.Bool(4) {
		t.Fatal(up)
	}
	a := m.Answer(200, "", bMediaAnswer, rtcmsg.Struct{1: rtcmsg.I64(up.Int(2)), 2: rtcmsg.Struct{1: bobby.answer(t, up.Struct(4).Text(1))}})
	h.write(dgw.Frame{Kind: dgw.Data, Stream: 1, Body: rtcmsg.Wrap(rtcmsg.Calls, a.Bytes())})
	bobby.hears(t, w.a.OculusID)

	// Alice's page gets its offer as news.
	next := "0"
	muted := false
	for done := false; !done; {
		r := w.want(200, w.call("GET", "/web/calls/"+id+"?after="+next, w.ta, nil, "X-Noculus", "1"))
		for _, n := range r.j["news"].([]any) {
			n := n.(map[string]any)
			if n["kind"] == "offer" {
				w.want(200, w.call("POST", "/web/calls/"+id, w.ta, map[string]any{"answer": alice.answer(t, n["data"].(string))}, "X-Noculus", "1"))
				alice.hears(t, w.b.OculusID)
				// Bobby mutes.
				say(room, rtcmsg.ClientMediaUpdate, bOwnMedia, rtcmsg.Struct{1: rtcmsg.I64(0), 2: rtcmsg.I64(1), 3: rtcmsg.List{rtcmsg.Struct{2: rtcmsg.Struct{1: rtcmsg.Map{{Key: "a", Value: rtcmsg.Struct{1: false, 5: rtcmsg.I32(0)}}}}}}})
				if m := h.callMessage(p, rtcmsg.ClientMediaUpdate, true); m.Status() != 200 || m.Body.Struct(bOwnMediaDone).Int(1) != 1 {
					t.Fatal(m)
				}
			}
			if l, ok := n["data"].([]any); ok && len(l) == 2 && l[1].(map[string]any)["muted"] == true {
				muted = true
			}
		}
		done = muted
		next = jsonNumber(r.j["next"])
	}
	if l, _ := w.call("GET", "/web/chats/"+g.ID, w.ta, nil, "X-Noculus", "1").j["in_call"].([]any); len(l) != 2 {
		t.Fatal(l)
	}
	// The headset loses its connection; then Alice hangs up and the party ends.
	_ = h.out.Close()
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 100 {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal(what)
	}
	wait("Bobby is still there", func() bool { return len(c.People(party.ID)) == 1 })
	w.want(200, w.call("DELETE", "/web/calls/"+id, w.ta, nil, "X-Noculus", "1"))
	wait("the party goes on", func() bool { _, err := w.s.Store.PartyByID(ctx, party.ID); return err != nil })
}

func jsonNumber(v any) string {
	f, _ := v.(float64)
	b := []byte{}
	for n := int(f); ; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
		if n < 10 {
			return string(b)
		}
	}
}
