package patcher

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"path"
	"sort"
	"strings"
)

// Patches says what to change. A server hands it out at /patches.json.
type Patches struct {
	Format int               `json:"format"`
	Hosts  map[string]string `json:"hosts"` // server names, old to new
	Keys   map[string]string `json:"keys"`  // public keys in PEM, old to new
	// Whole strings in the code or libraries of one app (file name without
	// .apk), for names that it puts together from parts.
	Strings map[string]map[string]string `json:"strings,omitempty"`
	// APEX files (name without .apex) that are only changed on request, with
	// more server names for the apps in them.
	Bundles map[string]map[string]string `json:"bundles,omitempty"`

	squeeze bool // give up line numbers in stack traces if code doesn't fit
}

// PatchFormat changes when older tools would leave something out.
const PatchFormat = 3

// Check refuses lists that can't be put in place.
func (p *Patches) Check() error {
	if p.Format != PatchFormat {
		return errors.New("the server's patches need a newer version of this tool")
	}
	if len(p.Hosts) == 0 || len(p.Keys) == 0 {
		return errors.New("the server has no patches set up")
	}
	lists := []map[string]string{p.Hosts, p.Keys}
	for _, m := range p.Strings {
		lists = append(lists, m)
	}
	for _, m := range p.Bundles {
		lists = append(lists, m)
	}
	for _, m := range lists {
		seen := map[string]bool{}
		for from, to := range m {
			if from == "" || len(from) != len(to) || seen[to] {
				return fmt.Errorf("the replacement for %.40q must be unique and as long as it", from)
			}
			seen[to] = true
		}
	}
	return nil
}

func hostByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_'
}

// hosts replaces whole server names in place and counts them. In packed text
// a name may touch the next string, so there only the left side is checked.
func (p *Patches) hosts(b []byte, packed bool) (n int) {
	var names []string
	for from := range p.Hosts {
		names = append(names, from)
	}
	sort.Strings(names)
	for _, from := range names {
		for i := 0; ; {
			j := bytes.Index(b[i:], []byte(from))
			if j < 0 {
				break
			}
			i += j
			end := i + len(from)
			left := i == 0 || !hostByte(b[i-1]) || packed && b[i-1] != '-' && b[i-1] != '.' && !strings.HasPrefix(from, "graph.")
			if left && (end == len(b) || !hostByte(b[end]) || packed) {
				copy(b[i:], p.Hosts[from])
				n++
			}
			i = end
		}
	}
	return n
}

func (p *Patches) dexString(app string, s []byte) []byte {
	if to, ok := p.Strings[app][string(s)]; ok {
		return []byte(to)
	}
	if to, ok := p.Keys[string(s)]; ok {
		return []byte(to)
	}
	if len(s) < 14 || bytes.IndexByte(s, '.') < 0 {
		return nil
	}
	c := bytes.Clone(s)
	if p.hosts(c, false) == 0 {
		return nil
	}
	return c
}

// Skipped are parts of an app that name a server but couldn't be changed.
type Skipped struct{ App, File, Why string }

// PatchAPK changes the files of an app in place. The signature no longer fits
// the content; Android doesn't check it for apps on the system partitions.
func (p *Patches) PatchAPK(name string, b []byte) (changed int, skipped []Skipped, err error) {
	app := strings.TrimSuffix(path.Base(name), ".apk")
	files, err := zipFiles(b)
	if err != nil {
		return 0, nil, err
	}
	for _, f := range files {
		dexFile, bundle := strings.HasSuffix(f.name, ".dex"), strings.HasSuffix(f.name, ".hbc")
		if !dexFile && !bundle && !strings.HasSuffix(f.name, ".so") {
			continue
		}
		data := b[f.start : f.start+f.packed]
		if f.method == 8 {
			if data, err = io.ReadAll(flate.NewReader(bytes.NewReader(data))); err != nil {
				return changed, skipped, fmt.Errorf("%s: %w", f.name, err)
			}
		} else if f.method != 0 {
			continue
		}
		var n int
		switch {
		case dexFile:
			n, err = PatchDex(data, func(s []byte) []byte { return p.dexString(app, s) })
			if err != nil {
				return changed, skipped, fmt.Errorf("%s: %w", f.name, err)
			}
		case bundle:
			n = p.hosts(data, true)
		default:
			n = p.hosts(data, false) + p.library(app, data)
		}
		if n == 0 {
			continue
		}
		size := len(data)
		if f.method == 8 {
			z := deflate(data)
			if z.Len() > f.packed && dexFile && p.squeeze {
				if z, err = squeeze(b[f.start:f.start+f.packed], data); err != nil {
					return changed, skipped, fmt.Errorf("%s: %w", f.name, err)
				}
			}
			if z.Len() > f.packed {
				skipped = append(skipped, Skipped{name, f.name, "it doesn't fit after compressing"})
				continue
			}
			size = z.Len()
			clear(b[f.start+copy(b[f.start:], z.Bytes()) : f.start+f.packed])
			// Sizes and checksum may follow the data.
			if at := f.start + f.packed; at+16 <= len(b) && le.Uint16(b[f.local+6:])&8 != 0 && bytes.HasPrefix(b[at:], []byte("PK\x07\x08")) {
				tail := bytes.Clone(b[at : at+16])
				clear(b[at : at+16])
				le.PutUint32(tail[4:], crc32.ChecksumIEEE(data))
				le.PutUint32(tail[8:], uint32(size))
				copy(b[f.start+size:], tail)
			}
		}
		crc := crc32.ChecksumIEEE(data)
		le.PutUint32(b[f.central+16:], crc)
		le.PutUint32(b[f.central+20:], uint32(size))
		if le.Uint16(b[f.local+6:])&8 == 0 {
			le.PutUint32(b[f.local+14:], crc)
			le.PutUint32(b[f.local+18:], uint32(size))
		} else if at := f.start + f.packed; f.method == 0 && bytes.HasPrefix(b[at:], []byte("PK\x07\x08")) {
			le.PutUint32(b[at+4:], crc)
		}
		changed += n
	}
	return changed, skipped, nil
}

func deflate(b []byte) *bytes.Buffer {
	z := &bytes.Buffer{}
	w, _ := flate.NewWriter(z, 9)
	_, _ = w.Write(b)
	_ = w.Close()
	return z
}

// squeeze compresses changed code to about the size it had, first without
// giving anything up.
func squeeze(old, data []byte) (*bytes.Buffer, error) {
	z, err := repack(old, data)
	if err == nil && len(z) > len(old) {
		if err = StripDebug(data); err == nil {
			z, err = repack(old, data)
		}
	}
	if err != nil {
		return nil, err
	}
	back, err := io.ReadAll(flate.NewReader(bytes.NewReader(z)))
	if err != nil || !bytes.Equal(back, data) {
		return nil, errors.New("compressing went wrong")
	}
	return bytes.NewBuffer(z), nil
}

// library replaces an app's strings in native code, where each stands between
// zero bytes.
func (p *Patches) library(app string, b []byte) (n int) {
	for from, to := range p.Strings[app] {
		old := []byte("\x00" + from + "\x00")
		for i := 0; ; i += len(old) - 1 {
			j := bytes.Index(b[i:], old)
			if j < 0 {
				break
			}
			i += j
			copy(b[i+1:], to)
			n++
		}
	}
	return n
}

type zipFile struct {
	name                          string
	method                        uint16
	central, local, start, packed int
}

func zipFiles(b []byte) (out []zipFile, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("damaged zip file")
		}
	}()
	end := bytes.LastIndex(b, []byte("PK\x05\x06"))
	if end < 0 {
		return nil, errors.New("not a zip file")
	}
	at := int(le.Uint32(b[end+16:]))
	for i := 0; i < int(le.Uint16(b[end+10:])); i++ {
		if !bytes.HasPrefix(b[at:], []byte("PK\x01\x02")) {
			return nil, errors.New("damaged zip directory")
		}
		n, x, c := int(le.Uint16(b[at+28:])), int(le.Uint16(b[at+30:])), int(le.Uint16(b[at+32:]))
		local := int(le.Uint32(b[at+42:]))
		out = append(out, zipFile{string(b[at+46 : at+46+n]), le.Uint16(b[at+10:]), at, local,
			local + 30 + int(le.Uint16(b[local+26:])) + int(le.Uint16(b[local+28:])), int(le.Uint32(b[at+20:]))})
		at += 46 + n + x + c
	}
	return out, nil
}
