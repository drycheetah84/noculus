package rtcmsg

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func packer(t *testing.T) *Packer {
	p, err := NewPacker(filepath.Join(t.TempDir(), "none"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMessage(t *testing.T) {
	p := packer(t)
	m := Message{Struct{hType: I32(Join), hConference: "ROOM:5", hTransaction: "t1", hRetry: I16(0), hSession: "c", hKind: I32(1), 7: Map{{"a", "b"}}, 23: I64(-1 << 62)},
		Struct{1: Struct{1: Struct{1: "v=0"}, 2: List{I32(4), I32(6)}, 4: Map{{"x", true}, {"y", false}}, 100: true, 130: I8(-3)}}}
	got, err := p.Parse(m.Bytes())
	if err != nil || got.Conference() != "ROOM:5" || got.Type() != Join || got.IsAnswer() || got.Header.Int(23) != -1<<62 {
		t.Fatal(got, err)
	}
	j := got.Body.Struct(1)
	if sdp, err := p.Description(j.Struct(1)); err != nil || sdp != "v=0" {
		t.Fatal(sdp, err)
	}
	if !reflect.DeepEqual(j.List(2), List{int64(4), int64(6)}) || !reflect.DeepEqual(j.Map(4), Map{{"x", true}, {"y", false}}) || !j.Bool(100) || j.Int(130) != -3 {
		t.Fatal(j)
	}
	a := got.Answer(200, "", 2, Struct{1: Struct{1: "v=1"}}).SetServer("srv")
	b, err := p.Parse(a.Bytes())
	if err != nil || !b.IsAnswer() || b.Status() != 200 || b.Transaction() != "t1" || b.Header.Int(hKind) != 1 || b.Body.Struct(2).Struct(1).Text(1) != "v=1" {
		t.Fatal(b, err)
	}
	// Compressed twice over: the body, and the message around it.
	e, _ := zstd.NewWriter(nil)
	h := Struct{hType: I32(Hangup), hPacked: I64(0)}
	in := append(Append(nil, h), e.EncodeAll(Append(nil, Struct{5: Struct{1: I32(1)}}), nil)...)
	service, payload, err := p.Unwrap(Append(nil, Struct{2: I32(Calls), 4: Struct{1: string(e.EncodeAll(in, nil)), 2: I64(0)}}))
	if err != nil || service != Calls {
		t.Fatal(service, err)
	}
	if m, err := p.Parse(payload); err != nil || m.Body.Struct(5).Int(1) != 1 {
		t.Fatal(m, err)
	}
	if _, err := p.Open(withDictionary, nil); err == nil {
		t.Fatal("opened without the dictionary")
	}
	if service, payload, err := p.Unwrap(Wrap(Calls, []byte("x"))); err != nil || service != Calls || string(payload) != "x" {
		t.Fatal(err)
	}
}

func FuzzRead(f *testing.F) {
	f.Add(Message{Struct{1: I32(1), 7: Map{{"a", List{I64(1)}}}}, Struct{1: Struct{}}}.Bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		if s, _, err := Read(b); err == nil {
			_ = s.Text(1)
		}
	})
}
