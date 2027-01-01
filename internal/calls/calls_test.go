package calls

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// caller is a browser as far as the server can tell.
type caller struct {
	t      *testing.T
	pc     *webrtc.PeerConnection
	peer   *Peer
	voice  *webrtc.TrackLocalStaticSample
	people chan []Person
	heard  chan string // "stream kind" of a track once something arrives on it
	left   chan bool
}

func (c *caller) Offer(sdp string) {
	if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sdp}); err != nil {
		c.fail(err)
		return
	}
	a, err := c.pc.CreateAnswer(nil)
	if err == nil {
		err = c.pc.SetLocalDescription(a)
	}
	if err == nil {
		err = c.peer.Answer(a.SDP)
	}
	if err != nil {
		c.fail(err)
	}
}

// fail ignores what comes too late for somebody who hung up.
func (c *caller) fail(err error) {
	if !strings.Contains(err.Error(), "connection closed") {
		c.t.Error(err)
	}
}
func (c *caller) People(l []Person) { c.people <- l }
func (c *caller) Left()             { close(c.left) }

func call(t *testing.T, s *Server, room, user string, types ...webrtc.NetworkType) *caller {
	t.Helper()
	set := webrtc.SettingEngine{}
	set.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	if len(types) > 0 {
		set.SetNetworkTypes(types)
	}
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithSettingEngine(set)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	c := &caller{t: t, pc: pc, people: make(chan []Person, 50), heard: make(chan string, 50), left: make(chan bool)}
	c.voice, _ = webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus}, "mic", "me")
	video, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8}, "cam", "me")
	for _, tr := range []webrtc.TrackLocal{c.voice, video} {
		if _, err := pc.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
	}
	pc.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, err := tr.ReadRTP(); err == nil {
			c.heard <- tr.StreamID() + " " + tr.Kind().String()
		}
	})
	o, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := pc.SetLocalDescription(o); err != nil {
		t.Fatal(err)
	}
	// As a browser would: the peer field is set before its events use it.
	hold := &later{c: c, ready: make(chan bool)}
	p, answer, err := s.Join(room, Person{ID: user + ":1", User: user, Name: user}, o.SDP, hold)
	if err != nil {
		t.Fatal(err)
	}
	c.peer = p
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}
	close(hold.ready)
	stop := make(chan bool)
	t.Cleanup(func() { close(stop); _ = pc.Close() })
	go func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = c.voice.WriteSample(media.Sample{Data: []byte{0xf8, 0xff, 0xfe}, Duration: 20 * time.Millisecond})
				_ = video.WriteSample(media.Sample{Data: []byte{0x10, 0, 0, 0x9d, 1, 0x2a, 2, 0, 2, 0}, Duration: 20 * time.Millisecond})
			}
		}
	}()
	return c
}

type later struct {
	c     *caller
	ready chan bool
}

func (l *later) Offer(s string)    { <-l.ready; l.c.Offer(s) }
func (l *later) People(p []Person) { l.c.People(p) }
func (l *later) Left()             { l.c.Left() }

func (c *caller) hears(want ...string) {
	c.t.Helper()
	left := map[string]bool{}
	for _, w := range want {
		left[w] = true
	}
	end := time.After(15 * time.Second)
	for len(left) > 0 {
		select {
		case h := <-c.heard:
			if !left[h] {
				c.t.Fatalf("heard %q as well", h)
			}
			delete(left, h)
		case <-end:
			c.t.Fatal("never heard", left)
		}
	}
}

func (c *caller) sees(names string) {
	c.t.Helper()
	end := time.After(15 * time.Second)
	for {
		select {
		case l := <-c.people:
			var n []string
			for _, p := range l {
				x := p.User
				if p.Muted {
					x += "!"
				}
				n = append(n, x)
			}
			if strings.Join(n, " ") == names {
				return
			}
		case <-end:
			c.t.Fatal("never saw", names)
		}
	}
}

func TestCall(t *testing.T) {
	// Connections don't use 127.0.0.1, so find the machine's own address.
	route, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		t.Skip("no network")
	}
	ip := route.LocalAddr().(*net.UDPAddr).IP.String()
	udp, err := net.ListenPacket("udp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{UDP: udp, TCP: tcp, PublicIP: ip})
	if err != nil {
		t.Fatal(err)
	}
	empty := make(chan string, 1)
	s.Empty = func(r string) { empty <- r }

	a := call(t, s, "r", "ann")
	b := call(t, s, "r", "bob")
	a.hears("bob:1 audio", "bob:1 video")
	b.hears("ann:1 audio", "ann:1 video")
	// Somebody later, whose network blocks UDP, and somebody in another room.
	c := call(t, s, "r", "cat", webrtc.NetworkTypeTCP4)
	other := call(t, s, "x", "dan")
	a.hears("cat:1 audio", "cat:1 video")
	b.hears("cat:1 audio", "cat:1 video")
	c.hears("ann:1 audio", "ann:1 video", "bob:1 audio", "bob:1 video")
	b.peer.State(true, false)
	a.sees("ann bob! cat")
	b.peer.Leave()
	<-b.left
	a.sees("ann cat")
	_ = a.pc.Close() // without a word: it takes the server a while to notice
	c.sees("cat")
	if l := s.People("r"); len(l) != 1 {
		t.Fatal(l)
	}
	c.peer.Leave()
	if r := <-empty; r != "r" {
		t.Fatal(r)
	}
	select {
	case h := <-other.heard:
		t.Fatal("heard from another room", h)
	default:
	}
	if _, _, err := s.Join("r", Person{}, "nonsense", other); err == nil {
		t.Fatal("took nonsense")
	}
	s.Close()
	<-other.left

	// Anybody can ask for their own address.
	u, err := net.Dial("udp4", net.JoinHostPort(ip, strconv.Itoa(udp.LocalAddr().(*net.UDPAddr).Port)))
	if err != nil {
		t.Fatal(err)
	}
	m := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
	_, _ = u.Write(m.Raw)
	_ = u.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1500)
	n, err := u.Read(buf)
	var at stun.XORMappedAddress
	r := &stun.Message{Raw: buf[:n]}
	if err != nil || r.Decode() != nil || at.GetFrom(r) != nil || at.Port != u.LocalAddr().(*net.UDPAddr).Port {
		t.Fatal(err, at)
	}
}
