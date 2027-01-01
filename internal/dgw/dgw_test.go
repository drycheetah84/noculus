package dgw

import (
	"bufio"
	"bytes"
	"testing"
)

// As the headset sent it, without what tells who asked.
const request = "\x0f\x03\x00\x02\x00\x00{}" + "\x11\x03\x00\x65\x00\x00\x00\x80\x00" +
	"\x2c\x18\x5d" + `{"variables":{"timezone_id":"America\/Los_Angeles"},"%options":{"useOSSResponseFormat":true}}` + "\x00\x00"

func TestRequest(t *testing.T) {
	r := bufio.NewReader(bytes.NewReader([]byte(request + "\x09" + "\x0e\x03\x00")))
	f, err := Read(r)
	if err != nil || f.Kind != Open || f.Stream != 3 || string(f.Body) != "{}" {
		t.Fatal(f, err)
	}
	f, err = Read(r)
	if err != nil || f.Kind != DataPrio || f.Stream != 3 || !f.WantAck || f.ID != 0 {
		t.Fatal(f, err)
	}
	m, err := Parse(f.Body)
	if err != nil || m.Kind != KindRequest || !bytes.HasPrefix(m.Body, []byte(`{"variables"`)) || !bytes.HasSuffix(m.Body, []byte("}}")) {
		t.Fatal(m, err)
	}
	if f, err := Read(r); err != nil || f.Kind != Ping {
		t.Fatal(f, err)
	}
	if f, err := Read(r); err != nil || f.Kind != End || f.Stream != 3 {
		t.Fatal(f, err)
	}
	for n := range len(request) {
		r := bufio.NewReader(bytes.NewReader([]byte(request[:n])))
		for {
			if _, err := Read(r); err != nil {
				break
			}
		}
	}
}

// The headset's own code has read these bytes.
func TestAnswer(t *testing.T) {
	a := Answer(Status(Accepted), Status(Started), Payload([]byte(`{"data":1}`)))
	if want := "\x5c\x29\x3c\x15\x02\x00\x15\x04\x00\x4c\x18\x0a" + `{"data":1}` + "\x00\x00\x00\x00"; string(a) != want {
		t.Fatalf("%x\n%x", a, want)
	}
	if b := Answer(Amended(7)); string(b) != "\x5c\x29\x1c\x6c\x16\x0e\x11\x00\x00\x00\x00" {
		t.Fatalf("%x", b)
	}
	for _, f := range []Frame{{Kind: Open, Stream: 300, Body: []byte("200")}, {Kind: Data, Stream: 3, ID: 9, WantAck: true, Body: a}, {Kind: Ack, Stream: 3, ID: 0x7fff, Body: []byte{}}, {Kind: End, Stream: 1}, {Kind: Pong}} {
		g, err := Read(bufio.NewReader(bytes.NewReader(f.Bytes())))
		if err != nil || g.Kind != f.Kind || g.Stream != f.Stream || g.ID != f.ID || g.WantAck != f.WantAck || !bytes.Equal(g.Body, f.Body) {
			t.Fatal(f, g, err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(request[17:]))
	f.Add(Answer(Payload([]byte("x"))))
	f.Fuzz(func(_ *testing.T, b []byte) {
		_, _ = Parse(b)
		_, _ = Read(bufio.NewReader(bytes.NewReader(b)))
	})
}
