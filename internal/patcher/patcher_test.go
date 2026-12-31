package patcher

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"hash"
	"hash/adler32"
	"io"
	"testing"
)

// smallDex has the strings given (already sorted), one class-free method body
// that loads string number load, and a map.
func smallDex(texts []string, load int) []byte {
	b := make([]byte, 112)
	copy(b, "dex\n035\x00")
	table := len(b)
	b = append(b, make([]byte, 4*len(texts))...)
	code := len(b)
	b = append(b, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 0, 0, 0, 0x1a, 0, byte(load), 0, 0x0e, 0, 0, 0)
	strings := len(b)
	for i, s := range texts {
		le.PutUint32(b[table+4*i:], uint32(len(b)))
		b = append(append(append(b, byte(len(s))), s...), 0)
	}
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	le.PutUint32(b[52:], uint32(len(b)))
	for _, v := range []uint32{2, 0x2001, 1, uint32(code), 0x2002, uint32(len(texts)), uint32(strings)} {
		b = le.AppendUint32(b, v)
	}
	le.PutUint32(b[56:], uint32(len(texts)))
	le.PutUint32(b[60:], uint32(table))
	le.PutUint32(b[32:], uint32(len(b)))
	return b
}

func TestDexKeepsReferences(t *testing.T) {
	p := &Patches{Format: PatchFormat, Hosts: map[string]string{"graph.oculus.com": "noc.example.test"}, Keys: map[string]string{"KEY-OLD": "KEY-NEW"}}
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	texts := []string{"KEY-OLD", "graph.oculus.com", "hello", "https://graph.oculus.com/", "nobody", "xgraph.oculus.com"}
	for load, want := range map[int]string{1: "noc.example.test", 2: "hello", 3: "https://noc.example.test/", 4: "nobody"} {
		b := smallDex(texts, load)
		n, err := PatchDex(b, func(s []byte) []byte { return p.dexString("App", s) })
		if err != nil || n != 3 {
			t.Fatal(n, err)
		}
		get := func(i int) string {
			at := int(le.Uint32(b[112+4*i:]))
			return string(b[at+1 : at+1+int(b[at])])
		}
		for i := 1; i < len(texts); i++ {
			if get(i-1) >= get(i) {
				t.Fatalf("not sorted: %q %q", get(i-1), get(i))
			}
		}
		if got := get(int(b[112+4*len(texts)+18])); got != want {
			t.Fatalf("the code loads %q, not %q", got, want)
		}
		if le.Uint32(b[8:]) != adler32.Checksum(b[12:]) {
			t.Fatal("wrong checksum")
		}
	}
	if _, err := PatchDex(smallDex(texts, 1)[:150], func(s []byte) []byte { return p.dexString("App", s) }); err == nil {
		t.Fatal("a cut file was accepted")
	}
	p.Strings = map[string]map[string]string{"App": {"hello": "jelly"}}
	if p.Check() != nil || string(p.dexString("App", []byte("hello"))) != "jelly" || p.dexString("Other", []byte("hello")) != nil || p.dexString("App", []byte("hello!")) != nil {
		t.Fatal("a string of one app")
	}
	p.Hosts["graph.facebook.com"] = "short"
	if p.Check() == nil {
		t.Fatal("a shorter name was accepted")
	}
}

func TestAPK(t *testing.T) {
	p := &Patches{Format: PatchFormat, Hosts: map[string]string{"graph.oculus.com": "gro.example.test"}, Keys: map[string]string{"a": "b"}}
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	w.RegisterCompressor(zip.Deflate, func(o io.Writer) (io.WriteCloser, error) { return flate.NewWriter(o, flate.HuffmanOnly) })
	plain, _ := w.CreateHeader(&zip.FileHeader{Name: "lib/a.so", Method: zip.Store})
	_, _ = plain.Write([]byte("x\x00graph.oculus.com\x00realitylabs-graph.oculus.com\x00"))
	packed, _ := w.Create("assets/a.hbc")
	_, _ = packed.Write(bytes.Repeat([]byte("Righttps://graph.oculus.com/graphqlight"), 20))
	_ = w.Close()
	b := z.Bytes()
	if n, skipped, err := p.PatchAPK("a.apk", b); err != nil || n != 21 || len(skipped) != 0 {
		t.Fatal(n, skipped, err)
	}
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"x\x00gro.example.test\x00realitylabs-graph.oculus.com\x00", "https://gro.example.test/graphql"} {
		f, _ := r.File[i].Open()
		got, err := io.ReadAll(f) // checks the CRC
		if err != nil || !bytes.Contains(got, []byte(want)) {
			t.Fatalf("%q %v", got, err)
		}
	}
}

func TestVBMeta(t *testing.T) {
	t.Run("Quest 3", func(t *testing.T) { testVBMeta(t, "sha256", sha256.New()) })
	t.Run("Quest 2", func(t *testing.T) { testVBMeta(t, "sha1", sha1.New()) })
}

func testVBMeta(t *testing.T, kind string, sum hash.Hash) {
	image := make([]byte, 300*block)
	_, _ = rand.Read(image)
	salt := []byte("salt")
	root, tree, err := hashTree(bytes.NewReader(image), int64(len(image)), kind, salt)
	if err != nil || len(tree) != 4*block {
		t.Fatal(len(tree), err)
	}
	sum.Write(salt)
	sum.Write(tree[:block])
	if !bytes.Equal(root, sum.Sum(nil)) {
		t.Fatal("wrong root")
	}
	d := make([]byte, 164)
	be.PutUint64(d[4:], uint64(len(image)))
	be.PutUint64(d[12:], uint64(len(image)))
	be.PutUint64(d[20:], uint64(len(tree)))
	be.PutUint32(d[28:], block)
	be.PutUint32(d[32:], block)
	copy(d[56:], kind)
	be.PutUint32(d[88:], 7)
	be.PutUint32(d[92:], 4)
	be.PutUint32(d[96:], uint32(len(root)))
	d = append(append(append(d, "product"...), salt...), make([]byte, len(root)+1)...)
	v := &vbmeta{head: append([]byte("AVB0"), make([]byte, 252)...), desc: []descriptor{{1, d}}}
	if err := v.set("product", root); err != nil {
		t.Fatal(err)
	}
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	b, err := v.pack(key)
	if err != nil {
		t.Fatal(err)
	}
	again, err := parseVBMeta(b)
	if err != nil {
		t.Fatal(err)
	}
	full := append(image, tree...)
	if err := verify(bytes.NewReader(full), "product", again); err != nil {
		t.Fatal(err)
	}
	full[5] ^= 1
	if verify(bytes.NewReader(full), "product", again) == nil {
		t.Fatal("a changed image verified")
	}
}
