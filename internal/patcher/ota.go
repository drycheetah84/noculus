package patcher

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/therootcompany/xz"
)

// webFile reads parts of a file from a web server.
type webFile struct {
	url  string
	size int64
	http *http.Client
}

func openWeb(url string) (*webFile, error) {
	w := &webFile{url: url, http: &http.Client{Timeout: 5 * time.Minute}}
	r, err := w.http.Head(url)
	if err != nil {
		return nil, err
	}
	r.Body.Close()
	if r.StatusCode == http.StatusNotFound {
		return nil, ErrNoBuild
	}
	if r.StatusCode != http.StatusOK || r.ContentLength <= 0 {
		return nil, fmt.Errorf("the firmware archive answered %s", r.Status)
	}
	w.size = r.ContentLength
	return w, nil
}

var ErrNoBuild = errors.New("the firmware archive doesn't have this build")

func (w *webFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= w.size {
		return 0, io.EOF
	}
	want, short := p, false
	if off+int64(len(p)) > w.size {
		want, short = p[:w.size-off], true
	}
	var err error
	for try := range 6 {
		if try > 0 {
			time.Sleep(time.Second << (try - 1))
		}
		if err = w.part(want, off); err == nil {
			if short {
				err = io.EOF
			}
			return len(want), err
		}
	}
	return 0, err
}

func (w *webFile) part(p []byte, off int64) error {
	req, err := http.NewRequest("GET", w.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", off, off+int64(len(p))-1))
	r, err := w.http.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("the firmware archive answered %s", r.Status)
	}
	_, err = io.ReadFull(r.Body, p)
	return err
}

// fields is a decoded protocol buffer message.
type fields map[int][]any // uint64 or []byte

func (f fields) num(n int) uint64 {
	if len(f[n]) == 0 {
		return 0
	}
	v, _ := f[n][0].(uint64)
	return v
}

func (f fields) bytes(n int) []byte {
	if len(f[n]) == 0 {
		return nil
	}
	v, _ := f[n][0].([]byte)
	return v
}

func (f fields) list(n int) (out []fields, err error) {
	for _, v := range f[n] {
		b, _ := v.([]byte)
		m, err := decode(b)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func decode(b []byte) (out fields, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("damaged update description")
		}
	}()
	out = fields{}
	i := 0
	varint := func() (v uint64) {
		for s := 0; ; s += 7 {
			c := b[i]
			i++
			v |= uint64(c&0x7f) << s
			if c < 0x80 {
				return v
			}
		}
	}
	for i < len(b) {
		k := varint()
		var v any
		switch n := 0; k & 7 {
		case 0:
			v = varint()
		case 1, 5, 2:
			n = map[uint64]int{1: 8, 5: 4}[k&7]
			if k&7 == 2 {
				n = int(varint())
			}
			v = b[i : i+n]
			i += n
		default:
			return nil, errors.New("damaged update description")
		}
		out[int(k>>3)] = append(out[int(k>>3)], v)
	}
	return out, nil
}

// OTA is a full update package.
type OTA struct {
	Build, Device string
	src           io.ReaderAt
	data          int64 // start of the partitions' data
	parts         map[string]fields
}

// OpenOTA reads the package's description from a file or an address.
func OpenOTA(where string) (*OTA, error) {
	var src io.ReaderAt
	var size int64
	if strings.HasPrefix(where, "https://") || strings.HasPrefix(where, "http://") {
		w, err := openWeb(where)
		if err != nil {
			return nil, err
		}
		src, size = w, w.size
	} else {
		f, err := os.Open(where)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			return nil, err
		}
		src, size = f, st.Size()
	}
	z, err := zip.NewReader(src, size)
	if err != nil {
		return nil, err
	}
	o := &OTA{src: src, parts: map[string]fields{}}
	for _, f := range z.File {
		switch f.Name {
		case "META-INF/com/android/metadata":
			r, err := f.Open()
			if err != nil {
				return nil, err
			}
			b, err := io.ReadAll(io.LimitReader(r, 1<<20))
			if err != nil {
				return nil, err
			}
			for _, l := range strings.Split(string(b), "\n") {
				k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
				switch k {
				case "post-build-incremental":
					o.Build = v
				case "pre-device":
					o.Device = v
				}
			}
		case "payload.bin":
			if f.Method != zip.Store {
				return nil, errors.New("the update is packed in an unknown way")
			}
			if o.data, err = f.DataOffset(); err != nil {
				return nil, err
			}
		}
	}
	head := make([]byte, 24)
	if o.data == 0 {
		return nil, errors.New("this is not an Android update")
	}
	if _, err = src.ReadAt(head, o.data); err != nil {
		return nil, err
	}
	n := be.Uint64(head[12:])
	if !bytes.HasPrefix(head, []byte("CrAU")) || n > 64<<20 {
		return nil, errors.New("this is not an Android update")
	}
	b := make([]byte, n)
	if _, err = src.ReadAt(b, o.data+24); err != nil {
		return nil, err
	}
	o.data += 24 + int64(n) + int64(be.Uint32(head[20:]))
	m, err := decode(b)
	if err != nil {
		return nil, err
	}
	parts, err := m.list(13)
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		o.parts[string(p.bytes(1))] = p
	}
	return o, nil
}

// Size is how much has to be downloaded for some partitions.
func (o *OTA) Size(names ...string) (n int64) {
	for _, name := range names {
		ops, _ := o.parts[name].list(8)
		for _, op := range ops {
			n += int64(op.num(3))
		}
	}
	return n
}

// wanted are the only partitions this tool ever writes to disk. Bootloader,
// recovery, radio and anything with keys or pairings stay out of reach.
var wanted = map[string]bool{"product": true, "system_ext": true, "vbmeta_system": true}

// Extract writes a partition and checks it. progress is called with the
// downloaded bytes.
func (o *OTA) Extract(name, path string, progress func(int64)) error {
	p, ok := o.parts[name]
	if !wanted[name] || !ok {
		return fmt.Errorf("the update has no %s", name)
	}
	info, err := decode(p.bytes(7))
	if err != nil {
		return err
	}
	if sameFile(path, info.bytes(2)) {
		progress(o.Size(name))
		return nil
	}
	ops, err := p.list(8)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Truncate(int64(info.num(1))); err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(context.Background())
	defer stop(nil)
	var next atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(ops) {
					return
				}
				if err := o.apply(f, ops[i]); err != nil {
					stop(fmt.Errorf("%s: %w", name, err))
					return
				}
				progress(int64(ops[i].num(3)))
			}
		})
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if !sameFile(path, info.bytes(2)) {
		return fmt.Errorf("%s is damaged, try again", name)
	}
	return nil
}

func (o *OTA) apply(f *os.File, op fields) error {
	kind := op.num(1)
	if kind == 6 || kind == 7 {
		return nil // zeros; the file starts out empty
	}
	if kind != 0 && kind != 1 && kind != 8 {
		return errors.New("this is not a full update")
	}
	b := make([]byte, op.num(3))
	if _, err := o.src.ReadAt(b, o.data+int64(op.num(2))); err != nil && err != io.EOF {
		return err
	}
	if h := op.bytes(8); h != nil {
		if s := sha256.Sum256(b); !bytes.Equal(s[:], h) {
			return errors.New("damaged download")
		}
	}
	var r io.Reader = bytes.NewReader(b)
	var err error
	switch kind {
	case 1:
		r = bzip2.NewReader(r)
	case 8:
		if r, err = xz.NewReader(r, 0); err != nil {
			return err
		}
	}
	to, err := op.list(6)
	if err != nil {
		return err
	}
	for _, e := range to {
		if _, err := io.CopyN(io.NewOffsetWriter(f, int64(e.num(1))*block), r, int64(e.num(2))*block); err != nil {
			return err
		}
	}
	return nil
}

func sameFile(path string, sum []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && bytes.Equal(h.Sum(nil), sum)
}
