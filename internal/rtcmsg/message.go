package rtcmsg

import (
	"errors"
	"fmt"
	"os"

	"github.com/klauspost/compress/zstd"
)

// Types of messages. The names and numbers are those in the headset's library.
const (
	Join              = 0
	ServerMediaUpdate = 1
	Hangup            = 2
	IceCandidate      = 3
	Ring              = 4
	Dismiss           = 5
	ConferenceState   = 6
	AddParticipants   = 7
	Subscription      = 8
	ClientMediaUpdate = 9
	DataMessage       = 10
	Ping              = 18
	Update            = 20
	Notify            = 21
	Connect           = 22
	ClientEvent       = 23
	Unsubscribe       = 25
)

// Fields of the header.
const (
	hType        = 1
	hConference  = 2
	hTransaction = 3
	hRetry       = 4
	hServerInfo  = 5
	hStatus      = 6
	hSession     = 9 // the client's
	hStatusText  = 10
	hKind        = 13 // of conference
	hServer      = 14 // the server's session
	hReceiver    = 17
	hPacked      = 25 // how the body is compressed
)

// Message is a request or its answer.
type Message struct {
	Header, Body Struct
}

func (m Message) Type() int64         { return m.Header.Int(hType) }
func (m Message) Conference() string  { return m.Header.Text(hConference) }
func (m Message) Transaction() string { return m.Header.Text(hTransaction) }
func (m Message) Status() int64       { return m.Header.Int(hStatus) }

// IsAnswer is whether it answers a request.
func (m Message) IsAnswer() bool { _, ok := m.Header[hStatus]; return ok }

// The dictionary that newer versions compress with comes from the headset's
// own library and isn't part of this server.
const withDictionary = 102

// Packer opens what is compressed.
type Packer struct{ plain, dict *zstd.Decoder }

const biggest = 1 << 20

// NewPacker reads the dictionary from a file, if it is there.
func NewPacker(dictionary string) (*Packer, error) {
	opts := []zstd.DOption{zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(biggest)}
	p := &Packer{}
	var err error
	if p.plain, err = zstd.NewReader(nil, opts...); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(dictionary)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err == nil {
		p.dict, err = zstd.NewReader(nil, append(opts, zstd.WithDecoderDicts(b))...)
	}
	return p, err
}

// Open decompresses b, which is version's kind of packed.
func (p *Packer) Open(version int64, b []byte) ([]byte, error) {
	d := p.plain
	if version == withDictionary {
		if d = p.dict; d == nil {
			return nil, errors.New("rtcmsg: no dictionary to open this message with")
		}
	}
	return d.DecodeAll(b, nil)
}

// Parse reads a message.
func (p *Packer) Parse(b []byte) (m Message, err error) {
	var rest []byte
	if m.Header, rest, err = Read(b); err != nil {
		return m, err
	}
	if v, ok := m.Header[hPacked].(int64); ok {
		if rest, err = p.Open(v, rest); err != nil {
			return m, fmt.Errorf("version %d: %w", v, err)
		}
	}
	if len(rest) > 0 {
		m.Body, _, err = Read(rest)
	}
	return m, err
}

// Bytes is the message as it goes out.
func (m Message) Bytes() []byte { return Append(Append(nil, m.Header), m.Body) }

// Answer is a reply to the message. Field is where the body goes, 0 for none.
func (m Message) Answer(status int32, text string, field int16, body Struct) Message {
	h := Struct{hType: I32(m.Type()), hConference: m.Conference(), hTransaction: m.Transaction(), hRetry: I16(0), hStatus: I32(status)}
	for _, id := range []int16{hServerInfo, hSession, hServer} {
		if t := m.Header.Text(id); t != "" {
			h[id] = t
		}
	}
	if k, ok := m.Header[hKind].(int64); ok {
		h[hKind] = I32(k)
	}
	if text != "" {
		h[hStatusText] = text
	}
	out := Message{h, Struct{}}
	if field != 0 {
		out.Body[field] = body
	}
	return out
}

// Request is a message that the server starts, in the conference of m.
func (m Message) Request(kind int32, transaction, server string, field int16, body Struct) Message {
	h := Struct{hType: I32(kind), hConference: m.Conference(), hTransaction: transaction, hRetry: I16(0)}
	if t := m.Header.Text(hServerInfo); t != "" {
		h[hServerInfo] = t
	}
	if t := m.Header.Text(hSession); t != "" {
		h[hSession] = t
	}
	if server != "" {
		h[hServer] = server
	}
	return Message{h, Struct{field: body}}
}

// SetServer names the server's session in an answer.
func (m Message) SetServer(id string) Message { m.Header[hServer] = id; return m }

// Description reads an SDP, which may be compressed on its own.
func (p *Packer) Description(s Struct) (string, error) {
	if t := s.Text(1); t != "" {
		return t, nil
	}
	if b := s.Text(4); b != "" {
		out, err := p.Open(s.Int(3), []byte(b))
		return string(out), err
	}
	return "", errors.New("rtcmsg: no description")
}

// Calls is the number of the service for calls among those that share a
// connection.
const Calls = 1

// Unwrap opens what one frame of the connection carries.
func (p *Packer) Unwrap(b []byte) (service int64, payload []byte, err error) {
	s, _, err := Read(b)
	if err != nil {
		return 0, nil, err
	}
	payload = []byte(s.Text(1))
	if c := s.Struct(4); c != nil {
		payload, err = p.Open(c.Int(2), []byte(c.Text(1)))
	}
	return s.Int(2), payload, err
}

// Wrap is a frame's content for the headset.
func Wrap(service int32, payload []byte) []byte {
	return Append(nil, Struct{1: string(payload), 2: I32(service)})
}
