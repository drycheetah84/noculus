// Package dgw speaks the wire format of the headset's live connection: frames
// that carry numbered streams over one HTTP request, and in their data a small
// Thrift message (compact protocol) for each request and answer.
package dgw

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
)

// Kinds of frames. Lower ones are older forms with a stream number of one byte.
const (
	Drain     = 3 // the other side is about to go
	Ping      = 9
	Pong      = 10
	Ack       = 12
	Data      = 13
	End       = 14 // nothing more comes on this stream
	Open      = 15
	Close     = 16 // the stream failed, with a reason
	DataPrio  = 17 // like Data, with a priority
	maxFrame  = 2 << 20
	needAck   = 1 << 15
	maxNested = 16
)

var errFormat = errors.New("dgw: damaged message")

// Frame is one message of the connection.
type Frame struct {
	Kind    byte
	Stream  uint16
	ID      uint16 // of Data and Ack
	WantAck bool
	Body    []byte
}

// Read takes the next frame.
func Read(r *bufio.Reader) (Frame, error) {
	kind, err := r.ReadByte()
	if err != nil {
		return Frame{}, err
	}
	f := Frame{Kind: kind}
	if kind > DataPrio {
		return f, errFormat
	}
	var b [3]byte
	// 5 to 8 are the older forms of Open, Data, Ack and End.
	old := kind >= 5 && kind <= 8
	switch {
	case kind == 2 || kind == 4 || kind == Ping || kind == Pong:
		return f, nil
	case old:
		b[0], err = r.ReadByte()
		f.Stream = uint16(b[0])
	case kind >= Ack:
		_, err = io.ReadFull(r, b[:2])
		f.Stream = binary.LittleEndian.Uint16(b[:])
	}
	if err != nil {
		return f, short(err)
	}
	if kind == End || kind == 8 {
		return f, nil
	}
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return f, short(err)
	}
	n := int(b[0]) | int(b[1])<<8 | int(b[2])<<16
	if n > maxFrame {
		return f, errFormat
	}
	f.Body = make([]byte, n)
	if _, err := io.ReadFull(r, f.Body); err != nil {
		return f, short(err)
	}
	head := 0
	switch kind {
	case 6, 7:
		head = 1
	case Data, Ack:
		head = 2
	case DataPrio:
		head = 3
	}
	if n < head {
		return f, errFormat
	}
	switch {
	case head == 1:
		f.WantAck, f.ID = kind == 6 && f.Body[0]&0x80 != 0, uint16(f.Body[0]&0x7f)
	case head > 1:
		id := binary.LittleEndian.Uint16(f.Body)
		f.WantAck, f.ID = kind != Ack && id&needAck != 0, id&^needAck
	}
	f.Body = f.Body[head:]
	if old {
		f.Kind = [...]byte{Open, Data, Ack, End}[kind-5]
	}
	return f, nil
}

func short(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Bytes is the frame as it goes out.
func (f Frame) Bytes() []byte {
	out := []byte{f.Kind}
	if f.Kind < Ack {
		return out // a ping or its answer
	}
	out = binary.LittleEndian.AppendUint16(out, f.Stream)
	if f.Kind == End {
		return out
	}
	var head []byte
	if f.Kind == Data || f.Kind == Ack {
		id := f.ID &^ needAck
		if f.WantAck {
			id |= needAck
		}
		head = binary.LittleEndian.AppendUint16(nil, id)
	}
	n := len(head) + len(f.Body)
	out = append(out, byte(n), byte(n>>8), byte(n>>16))
	return append(append(out, head...), f.Body...)
}

// What the headset sends in Data.
const (
	KindRequest = 2
	KindAmend   = 3
	KindAck     = 4
)

// Message is what the headset sends in Data: a request, or a change to one.
type Message struct {
	Kind int
	ID   int64  // of a change
	Body []byte // of a request
}

// Parse reads a message.
func Parse(b []byte) (Message, error) {
	r := reader{b: b}
	id, typ := r.field(0)
	m := Message{Kind: int(id)}
	if typ != tStruct {
		return m, errFormat
	}
	for last := int16(0); ; {
		id, typ := r.field(last)
		if typ == 0 || r.bad {
			break
		}
		last = id
		switch {
		case id == 1 && typ == tI64:
			m.ID = unzig(r.uvar())
		case id == 1 && typ == tBinary:
			m.Body = r.bytes()
		default:
			r.skip(typ, 0)
		}
	}
	if r.bad {
		return m, errFormat
	}
	return m, nil
}

// What a stream's status says.
const (
	Accepted = 1
	Started  = 2
	Stopped  = 3
)

// Answer is the message with the parts.
func Answer(parts ...[]byte) []byte {
	out := []byte{5<<4 | tStruct, 2<<4 | tList}
	if len(parts) < 15 {
		out = append(out, byte(len(parts))<<4|tStruct)
	} else {
		out = binary.AppendUvarint(append(out, 0xf0|tStruct), uint64(len(parts)))
	}
	for _, p := range parts {
		out = append(append(out, p...), 0)
	}
	return append(out, 0, 0)
}

// Status is the part of an answer that tells how the stream is doing.
func Status(s int) []byte {
	return binary.AppendUvarint([]byte{1<<4 | tI32}, zig(int64(s)))
}

// Payload is the part with data for the one who asked.
func Payload(b []byte) []byte {
	out := binary.AppendUvarint([]byte{4<<4 | tStruct, 1<<4 | tBinary}, uint64(len(b)))
	return append(append(out, b...), 0)
}

// Amended is the part that says that a change was taken.
func Amended(id int64) []byte {
	out := binary.AppendUvarint([]byte{6<<4 | tStruct, 1<<4 | tI64}, zig(id))
	return append(out, 1<<4|tTrue, 0)
}

// Types of Thrift's compact protocol.
const (
	tTrue   = 1
	tI32    = 5
	tI64    = 6
	tBinary = 8
	tList   = 9
	tStruct = 12
)

func zig(v int64) uint64   { return uint64(v<<1) ^ uint64(v>>63) }
func unzig(v uint64) int64 { return int64(v>>1) ^ -int64(v&1) }

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) byte() byte {
	if len(r.b) == 0 {
		r.bad = true
		return 0
	}
	c := r.b[0]
	r.b = r.b[1:]
	return c
}

func (r *reader) uvar() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.bad, r.b = true, nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) bytes() []byte {
	n := r.uvar()
	if n > uint64(len(r.b)) {
		r.bad, r.b = true, nil
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

// field returns the next field's number and type, or type 0 at the end.
func (r *reader) field(last int16) (int16, byte) {
	c := r.byte()
	if c == 0 {
		return 0, 0
	}
	if d := c >> 4; d != 0 {
		return last + int16(d), c & 15
	}
	return int16(unzig(r.uvar())), c & 15
}

func (r *reader) skip(typ byte, depth int) {
	if depth > maxNested {
		r.bad, r.b = true, nil
	}
	if r.bad {
		return
	}
	switch typ {
	case 1, 2: // the type is the value
	case 3:
		r.byte()
	case 4, tI32, tI64:
		r.uvar()
	case 7:
		for range 8 {
			r.byte()
		}
	case tBinary:
		r.bytes()
	case tList, 10:
		c := r.byte()
		n := uint64(c >> 4)
		if n == 15 {
			n = r.uvar()
		}
		r.skipAll(n, depth, c&15)
	case 11:
		if n := r.uvar(); n > 0 {
			c := r.byte()
			r.skipAll(n, depth, c>>4, c&15)
		}
	case tStruct:
		for last := int16(0); !r.bad; {
			id, t := r.field(last)
			if t == 0 {
				return
			}
			last = id
			r.skip(t, depth+1)
		}
	default:
		r.bad, r.b = true, nil
	}
}

// skipAll passes over n elements, each made of the types.
func (r *reader) skipAll(n uint64, depth int, types ...byte) {
	for ; n > 0 && !r.bad; n-- {
		for _, t := range types {
			if t <= 2 {
				r.byte() // in a list a yes or no takes a byte
			} else {
				r.skip(t, depth+1)
			}
		}
	}
}
