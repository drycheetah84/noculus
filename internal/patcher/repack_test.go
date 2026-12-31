package patcher

import (
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"math/rand"
	"testing"
)

func TestRepack(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var text bytes.Buffer
	for i := range 20000 {
		fmt.Fprintf(&text, "Lcom/oculus/presence/%d/%c;", r.Intn(900), 'a'+i%26)
	}
	noise := make([]byte, 70000)
	r.Read(noise)
	for _, data := range [][]byte{text.Bytes(), noise, append(bytes.Clone(noise), text.Bytes()...), make([]byte, 100000), []byte("a"), {}} {
		for _, level := range []int{0, 1, 9, flate.HuffmanOnly} {
			var z bytes.Buffer
			w, _ := flate.NewWriter(&z, level)
			_, _ = w.Write(data)
			_ = w.Close()
			now := bytes.Clone(data)
			for range min(20, len(now)) {
				at := r.Intn(len(now))
				copy(now[at:], "fluxless")
			}
			p, err := repack(z.Bytes(), now)
			if err != nil {
				t.Fatal(err)
			}
			back, err := io.ReadAll(flate.NewReader(bytes.NewReader(p)))
			if err != nil || !bytes.Equal(back, now) {
				k := 0
				for k < len(back) && back[k] == now[k] {
					k++
				}
				t.Fatalf("level %d, %d bytes: %v, the same until %d of %d", level, len(data), err, k, len(back))
			}
			if level == 9 && len(p) > z.Len()+600 {
				t.Errorf("grew from %d to %d", z.Len(), len(p))
			}
		}
	}
	if _, err := repack([]byte{0xff, 1, 2}, nil); err == nil {
		t.Error("damaged data")
	}
}

func TestLibraryStrings(t *testing.T) {
	p := &Patches{Strings: map[string]map[string]string{"App": {"Content-Length": "X-Content-Size"}}}
	b := []byte("\x00Content-Length\x00X-Content-Length\x00Content-Length: \x00Content-Length\x00")
	if n := p.library("App", b); n != 2 || string(b) != "\x00X-Content-Size\x00X-Content-Length\x00Content-Length: \x00X-Content-Size\x00" {
		t.Fatalf("%d %q", n, b)
	}
	if p.library("Other", b) != 0 {
		t.Fatal("another app")
	}
}
