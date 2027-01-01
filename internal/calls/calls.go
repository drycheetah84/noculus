// Package calls carries voice and video between people. Everybody sends to the
// server once, and it passes the packets on to the others in the same room
// without looking inside. Browsers and headsets can share a room.
package calls

import (
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

const (
	MaxRoom   = 16
	maxTracks = 4 // that one peer may send: voice, camera, screen and its sound
	connectIn = 30 * time.Second
	keyEvery  = time.Second // at most one whole picture asked for per track
)

var (
	ErrFull   = errors.New("the call is full")
	ErrOffer  = errors.New("the description of the connection can't be used")
	errClosed = errors.New("calls are closed")
)

// Person is someone in a call, as the others see it.
type Person struct {
	ID     string `json:"id"` // of this connection: user ID, a colon and something random
	User   string `json:"user"`
	Name   string `json:"name"`
	Muted  bool   `json:"muted"`
	Camera bool   `json:"camera"`
}

// Events is how the room talks to a peer. The calls come one after another,
// and must not wait for the room.
type Events interface {
	Offer(sdp string)       // the peer has to take it and call Answer
	People(people []Person) // who is there, after every change
	Left()                  // once, when the peer is gone for any reason
}

// Server holds the rooms.
type Server struct {
	api    *webrtc.API
	Empty  func(room string) // called when the last one has left
	mu     sync.Mutex
	rooms  map[string]*room
	closed bool
}

// Config is where media arrives.
type Config struct {
	UDP      net.PacketConn // one port for everybody
	TCP      net.Listener   // for networks that block UDP; may be nil
	PublicIP string         // what the others connect to, if the machine doesn't know it
}

// New starts a server. Without a UDP socket, it picks free ports itself.
func New(c Config) (*Server, error) {
	m := &webrtc.MediaEngine{}
	feedback := []webrtc.RTCPFeedback{{Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	// One codec each, so that everybody understands everybody.
	for kind, codec := range map[webrtc.RTPCodecType]webrtc.RTPCodecParameters{
		webrtc.RTPCodecTypeAudio: {PayloadType: 111, RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1;usedtx=1"}},
		webrtc.RTPCodecTypeVideo: {PayloadType: 96, RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: feedback}},
	} {
		if err := m.RegisterCodec(codec, kind); err != nil {
			return nil, err
		}
	}
	in := &interceptor.Registry{}
	if err := webrtc.ConfigureNack(m, in); err != nil {
		return nil, err
	}
	if err := webrtc.ConfigureRTCPReports(in); err != nil {
		return nil, err
	}
	set := webrtc.SettingEngine{}
	set.SetLite(true)
	set.SetICETimeouts(10*time.Second, 25*time.Second, 2*time.Second)
	types := []webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6}
	if c.UDP != nil {
		set.SetICEUDPMux(webrtc.NewICEUDPMux(nil, &stunServer{PacketConn: c.UDP}))
	}
	if c.TCP != nil {
		set.SetICETCPMux(webrtc.NewICETCPMux(nil, c.TCP, 8))
		types = append(types, webrtc.NetworkTypeTCP4, webrtc.NetworkTypeTCP6)
	}
	set.SetNetworkTypes(types)
	if c.PublicIP != "" {
		if err := set.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{External: []string{c.PublicIP}, AsCandidateType: webrtc.ICECandidateTypeHost, Mode: webrtc.ICEAddressRewriteReplace}); err != nil {
			return nil, err
		}
	}
	set.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return &Server{rooms: map[string]*room{}, api: webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(in), webrtc.WithSettingEngine(set))}, nil
}

type room struct {
	mu    sync.Mutex
	peers []*Peer
}

// Peer is one connection of somebody in a room.
type Peer struct {
	s      *Server
	room   *room
	name   string // of the room
	pc     *webrtc.PeerConnection
	to     Events
	events chan func()
	done   chan struct{}
	once   sync.Once

	// Under the room's lock.
	person  Person
	tracks  []*track
	sends   map[*track]*webrtc.RTPSender
	waiting bool // for an answer
	again   bool // something has changed since the offer
}

// track is what one peer sends, on its way to the others.
type track struct {
	from   *Peer
	remote *webrtc.TrackRemote
	local  *webrtc.TrackLocalStaticRTP
	mu     sync.Mutex
	asked  time.Time
}

// Join puts a peer in a room. The answer is for the peer's side; what changes
// later comes through to.
func (s *Server) Join(name string, who Person, offer string, to Events) (p *Peer, answer string, err error) {
	pc, err := s.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, "", err
	}
	p = &Peer{s: s, name: name, pc: pc, to: to, person: who, sends: map[*track]*webrtc.RTPSender{}, events: make(chan func(), 64), done: make(chan struct{})}
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { p.take(t) })
	if answer, err = describe(pc, offer); err != nil {
		_ = pc.Close()
		return nil, "", err
	}
	s.mu.Lock()
	r := s.rooms[name]
	if r == nil {
		r = &room{}
		s.rooms[name] = r
	}
	r.mu.Lock()
	if s.closed {
		err = errClosed
	} else if len(r.peers) >= MaxRoom {
		err = ErrFull
	}
	if err != nil {
		r.mu.Unlock()
		s.mu.Unlock()
		_ = pc.Close()
		return nil, "", err
	}
	p.room = r
	s.mu.Unlock()
	for _, o := range r.peers {
		for _, t := range o.tracks {
			p.add(t)
		}
	}
	r.peers = append(r.peers, p)
	r.tell()
	p.offer()
	r.mu.Unlock()
	go p.run()
	// Only now, because a refused peer has no room to leave.
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateFailed || st == webrtc.PeerConnectionStateClosed {
			go p.Leave()
		}
	})
	time.AfterFunc(connectIn, func() {
		if pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
			p.Leave()
		}
	})
	return p, answer, nil
}

// describe takes the peer's offer and returns the answer with all addresses.
func describe(pc *webrtc.PeerConnection, offer string) (string, error) {
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", errors.Join(ErrOffer, err)
	}
	a, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", errors.Join(ErrOffer, err)
	}
	ready := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(a); err != nil {
		return "", errors.Join(ErrOffer, err)
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
	}
	return pc.LocalDescription().SDP, nil
}

// run passes events on, in order, without holding anything up.
func (p *Peer) run() {
	for {
		select {
		case f := <-p.events:
			f()
		case <-p.done:
			p.to.Left()
			return
		}
	}
}

func (p *Peer) event(f func()) {
	select {
	case p.events <- f:
	case <-p.done:
	default:
		go p.Leave() // it doesn't listen any more
	}
}

// Everything below with the room's lock held.

func (r *room) tell() {
	people := make([]Person, len(r.peers))
	for i, p := range r.peers {
		people[i] = p.person
	}
	for _, p := range r.peers {
		p.event(func() { p.to.People(people) })
	}
}

func (p *Peer) add(t *track) {
	if p.sends[t] != nil {
		return
	}
	s, err := p.pc.AddTrack(t.local)
	if err != nil {
		return
	}
	p.sends[t], p.again = s, true
	go func() {
		for {
			packets, _, err := s.ReadRTCP()
			if err != nil {
				return
			}
			for _, x := range packets {
				switch x.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					t.wantPicture()
				}
			}
		}
	}()
}

// offer tells the peer about its new tracks, one change at a time.
func (p *Peer) offer() {
	if !p.again || p.waiting || p.pc.SignalingState() != webrtc.SignalingStateStable {
		return
	}
	o, err := p.pc.CreateOffer(nil)
	if err == nil {
		err = p.pc.SetLocalDescription(o)
	}
	if err != nil {
		go p.Leave()
		return
	}
	p.again, p.waiting = false, true
	sdp := p.pc.LocalDescription().SDP
	p.event(func() { p.to.Offer(sdp) })
}

// Everything below without it.

// Answer takes the peer's reply to an offer.
func (p *Peer) Answer(sdp string) error {
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	if !p.waiting {
		return ErrOffer
	}
	if err := p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
		return errors.Join(ErrOffer, err)
	}
	p.waiting = false
	for t := range p.sends {
		t.wantPicture() // whoever is new needs a whole one
	}
	p.offer()
	return nil
}

// Offer takes a change that the peer wants to make itself.
func (p *Peer) Offer(sdp string) (answer string, err error) {
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	if p.waiting { // both at once: the peer's goes first
		if err := p.pc.SetLocalDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeRollback}); err != nil {
			return "", errors.Join(ErrOffer, err)
		}
		p.waiting, p.again = false, true
	}
	answer, err = describe(p.pc, sdp)
	if err == nil {
		defer p.offer()
	}
	return answer, err
}

// Candidate takes another address of the peer.
func (p *Peer) Candidate(c webrtc.ICECandidateInit) error { return p.pc.AddICECandidate(c) }

// State says whether the peer's microphone and camera are on.
func (p *Peer) State(muted, camera bool) {
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	if p.person.Muted != muted || p.person.Camera != camera {
		p.person.Muted, p.person.Camera = muted, camera
		p.room.tell()
	}
}

// Leave takes the peer out of the room.
func (p *Peer) Leave() {
	p.once.Do(func() {
		close(p.done)
		_ = p.pc.Close()
		p.s.mu.Lock()
		p.room.mu.Lock()
		p.room.peers = slices.DeleteFunc(p.room.peers, func(o *Peer) bool { return o == p })
		for _, o := range p.room.peers {
			for _, t := range p.tracks {
				o.drop(t)
			}
			o.offer()
		}
		p.room.tell()
		empty := len(p.room.peers) == 0 && p.s.rooms[p.name] == p.room
		if empty {
			delete(p.s.rooms, p.name)
		}
		p.room.mu.Unlock()
		p.s.mu.Unlock()
		if empty && p.s.Empty != nil {
			p.s.Empty(p.name)
		}
	})
}

func (p *Peer) drop(t *track) {
	if s := p.sends[t]; s != nil {
		_ = p.pc.RemoveTrack(s)
		delete(p.sends, t)
		p.again = true
	}
}

// take passes one track of the peer on to the others until it ends.
func (p *Peer) take(remote *webrtc.TrackRemote) {
	local, err := webrtc.NewTrackLocalStaticRTP(remote.Codec().RTPCodecCapability, remote.Kind().String()+"-"+short(remote.ID()), p.person.ID)
	if err != nil {
		return
	}
	t := &track{from: p, remote: remote, local: local}
	p.room.mu.Lock()
	if len(p.tracks) >= maxTracks || !slices.Contains(p.room.peers, p) {
		p.room.mu.Unlock()
		return
	}
	p.tracks = append(p.tracks, t)
	for _, o := range p.room.peers {
		if o != p {
			o.add(t)
			o.offer()
		}
	}
	p.room.mu.Unlock()
	buf := make([]byte, 1500)
	for {
		n, _, err := remote.Read(buf)
		if err != nil {
			break
		}
		var packet rtp.Packet
		if packet.Unmarshal(buf[:n]) != nil {
			continue
		}
		// The numbers of extensions differ between the peers.
		packet.Extension, packet.Extensions = false, nil
		if err := local.WriteRTP(&packet); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			break
		}
	}
	p.room.mu.Lock()
	defer p.room.mu.Unlock()
	p.tracks = slices.DeleteFunc(p.tracks, func(o *track) bool { return o == t })
	for _, o := range p.room.peers {
		o.drop(t)
		o.offer()
	}
}

func short(id string) string {
	id = strings.Map(func(r rune) rune {
		if r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return -1
	}, id)
	return id[:min(len(id), 40)]
}

// wantPicture asks for a picture that doesn't build on earlier ones.
func (t *track) wantPicture() {
	if t.remote.Kind() != webrtc.RTPCodecTypeVideo {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Since(t.asked) < keyEvery {
		return
	}
	t.asked = time.Now()
	go func() {
		_ = t.from.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(t.remote.SSRC())}})
	}()
}

// People lists who is in a room.
func (s *Server) People(name string) []Person {
	s.mu.Lock()
	r := s.rooms[name]
	s.mu.Unlock()
	out := []Person{}
	if r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, p := range r.peers {
			out = append(out, p.person)
		}
	}
	return out
}

// Close ends all calls.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	var all []*Peer
	for _, r := range s.rooms {
		r.mu.Lock()
		all = append(all, r.peers...)
		r.mu.Unlock()
	}
	s.mu.Unlock()
	for _, p := range all {
		p.Leave()
	}
}
