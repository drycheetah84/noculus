package patcher

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"sort"
)

var le = binary.LittleEndian

// errDex reports a dex file that isn't laid out as expected.
type errDex string

func (e errDex) Error() string { return "dex: " + string(e) }

// instruction lengths in 16-bit units, by opcode
var dexLen = func() (t [256]byte) {
	set := func(n byte, ranges ...int) {
		for i := 0; i < len(ranges); i += 2 {
			for op := ranges[i]; op <= ranges[i+1]; op++ {
				t[op] = n
			}
		}
	}
	set(1, 0x00, 0xff)
	set(2, 0x02, 0x02, 0x05, 0x05, 0x08, 0x08, 0x13, 0x13, 0x15, 0x16, 0x19, 0x1a, 0x1c, 0x1c, 0x1f, 0x20, 0x22, 0x23, 0x29, 0x29,
		0x2d, 0x3d, 0x44, 0x6d, 0x90, 0xaf, 0xd0, 0xe2, 0xfe, 0xff)
	set(3, 0x03, 0x03, 0x06, 0x06, 0x09, 0x09, 0x14, 0x14, 0x17, 0x17, 0x1b, 0x1b, 0x24, 0x26, 0x2a, 0x2c, 0x6e, 0x72, 0x74, 0x78, 0xfc, 0xfd)
	set(4, 0xfa, 0xfb)
	set(5, 0x18, 0x18)
	return t
}()

type dex struct {
	b     []byte
	remap []uint32 // new index of each string
	pos   int
}

// PatchDex gives every string to change, which returns a string of the same
// length or nil. String indexes are sorted by content, so all references are
// renumbered; nothing moves and the size stays. It returns how many strings changed.
func PatchDex(b []byte, change func([]byte) []byte) (n int, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(errDex); ok {
				err = e
				return
			}
			err = fmt.Errorf("dex: damaged file: %v", r)
		}
	}()
	if len(b) < 112 || !bytes.HasPrefix(b, []byte("dex\n")) || int(le.Uint32(b[32:])) != len(b) {
		return 0, errors.New("dex: not a plain dex file")
	}
	count, table := int(le.Uint32(b[56:])), int(le.Uint32(b[60:]))
	type str struct {
		old  uint32
		off  uint32
		text []byte
	}
	all := make([]str, count)
	for i := range all {
		off := le.Uint32(b[table+4*i:])
		p := int(off)
		for b[p]&0x80 != 0 {
			p++
		}
		p++
		text := b[p : p+bytes.IndexByte(b[p:], 0)]
		all[i] = str{uint32(i), off, text}
	}
	for i := range all {
		if to := change(all[i].text); to != nil {
			if len(to) != len(all[i].text) {
				return 0, errDex("a replacement has another length")
			}
			copy(all[i].text, to)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	sort.SliceStable(all, func(i, j int) bool { return lessMUTF8(all[i].text, all[j].text) })
	d := &dex{b: b, remap: make([]uint32, count)}
	moved := false
	for i, s := range all {
		if i > 0 && bytes.Equal(s.text, all[i-1].text) {
			return 0, errDex("a replacement exists already")
		}
		d.remap[s.old] = uint32(i)
		moved = moved || s.old != uint32(i)
		le.PutUint32(b[table+4*i:], s.off)
	}
	if moved {
		d.renumber()
	}
	sign(b)
	return n, nil
}

func sign(b []byte) {
	sum := sha1.Sum(b[32:])
	copy(b[12:], sum[:])
	le.PutUint32(b[8:], adler32.Checksum(b[12:]))
}

// StripDebug takes the line numbers and variable names of stack traces out of
// a dex file, so that it compresses better. Its size stays: zero bytes are
// empty entries, and no method refers to them.
func StripDebug(b []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("dex: damaged file: %v", r)
		}
	}()
	d := &dex{b: b, remap: make([]uint32, le.Uint32(b[56:]))}
	for i := range d.remap {
		d.remap[i] = uint32(i)
	}
	m := int(le.Uint32(b[52:]))
	for i := 0; i < int(le.Uint32(b[m:])); i++ {
		e := m + 4 + 12*i
		kind, size := le.Uint16(b[e:]), int(le.Uint32(b[e+4:]))
		if kind != 0x2001 && kind != 0x2003 {
			continue
		}
		d.pos = int(le.Uint32(b[e+8:]))
		start := d.pos
		for j := 0; j < size; j++ {
			if kind == 0x2001 {
				d.pos = (d.pos + 3) &^ 3
				clear(b[d.pos+8 : d.pos+12])
				d.code()
			} else {
				d.debug()
			}
		}
		if kind == 0x2003 {
			clear(b[start:d.pos])
		}
	}
	sign(b)
	return nil
}

// lessMUTF8 orders like UTF-16 code units, as the format asks for. Only the
// two-byte form of NUL sorts differently from its bytes.
func lessMUTF8(a, b []byte) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			x, y := a[i], b[i]
			if x == 0xc0 {
				x = 0
			}
			if y == 0xc0 {
				y = 0
			}
			return x < y
		}
	}
	return len(a) < len(b)
}

const noIndex = 0xffffffff

func (d *dex) u32(off int) {
	if v := le.Uint32(d.b[off:]); v != noIndex {
		le.PutUint32(d.b[off:], d.remap[v])
	}
}

func (d *dex) uleb() uint32 {
	var v uint32
	for s := 0; ; s += 7 {
		c := d.b[d.pos]
		d.pos++
		v |= uint32(c&0x7f) << s
		if c < 0x80 {
			return v
		}
	}
}

func (d *dex) sleb() int32 {
	var v int32
	for s := 0; ; s += 7 {
		c := d.b[d.pos]
		d.pos++
		v |= int32(c&0x7f) << s
		if c < 0x80 {
			if s < 25 && c&0x40 != 0 {
				v |= -1 << (s + 7)
			}
			return v
		}
	}
}

// ref renumbers a string index in ULEB128, off by plus.
func (d *dex) ref(plus uint32) {
	at := d.pos
	v := d.uleb()
	if v < plus {
		return // no index
	}
	to, width := d.remap[v-plus]+plus, d.pos-at
	if to == v {
		return
	}
	for i := 0; i < width; i++ {
		c := byte(to & 0x7f)
		to >>= 7
		if i < width-1 {
			c |= 0x80
		}
		d.b[at+i] = c
	}
	if to != 0 {
		panic(errDex("an index doesn't fit in its place"))
	}
}

func (d *dex) renumber() {
	b := d.b
	table := func(at int) (int, int) { return int(le.Uint32(b[at:])), int(le.Uint32(b[at+4:])) }
	n, off := table(64) // types
	for i := 0; i < n; i++ {
		d.u32(off + 4*i)
	}
	n, off = table(72) // protos
	for i := 0; i < n; i++ {
		d.u32(off + 12*i)
	}
	n, off = table(80) // fields
	for i := 0; i < n; i++ {
		d.u32(off + 8*i + 4)
	}
	n, off = table(88) // methods
	for i := 0; i < n; i++ {
		d.u32(off + 8*i + 4)
	}
	n, off = table(96) // classes
	for i := 0; i < n; i++ {
		d.u32(off + 32*i + 16)
	}
	m := int(le.Uint32(b[52:]))
	for i := 0; i < int(le.Uint32(b[m:])); i++ {
		e := m + 4 + 12*i
		kind, size := le.Uint16(b[e:]), int(le.Uint32(b[e+4:]))
		var item func()
		switch kind {
		case 0x2001:
			item = d.code
		case 0x2003:
			item = d.debug
		case 0x2004:
			item = func() { d.pos++; d.annotation() }
		case 0x2005:
			item = d.array
		default:
			continue
		}
		d.pos = int(le.Uint32(b[e+8:]))
		for j := 0; j < size; j++ {
			item()
		}
	}
}

func (d *dex) code() {
	b := d.b
	p := (d.pos + 3) &^ 3
	tries, n := int(le.Uint16(b[p+6:])), int(le.Uint32(b[p+12:]))
	start := p + 16
	for i := 0; i < n; {
		at := start + 2*i
		op, step := b[at], int(dexLen[b[at]])
		switch {
		case op == 0 && b[at+1] == 1:
			step = int(le.Uint16(b[at+2:]))*2 + 4
		case op == 0 && b[at+1] == 2:
			step = int(le.Uint16(b[at+2:]))*4 + 2
		case op == 0 && b[at+1] == 3:
			step = (int(le.Uint16(b[at+2:]))*int(le.Uint32(b[at+4:]))+1)/2 + 4
		case op == 0x1a:
			to := d.remap[le.Uint16(b[at+2:])]
			if to > 0xffff {
				panic(errDex("an index doesn't fit in its instruction"))
			}
			le.PutUint16(b[at+2:], uint16(to))
		case op == 0x1b:
			d.u32(at + 2)
		}
		i += step
		if i > n {
			panic(errDex("an instruction reaches past its method"))
		}
	}
	d.pos = start + 2*n
	if tries > 0 {
		d.pos = (d.pos+3)&^3 + 8*tries
		for lists := d.uleb(); lists > 0; lists-- {
			size := d.sleb()
			for i := max(size, -size); i > 0; i-- {
				d.uleb()
				d.uleb()
			}
			if size <= 0 {
				d.uleb()
			}
		}
	}
}

func (d *dex) debug() {
	d.uleb()
	for n := d.uleb(); n > 0; n-- {
		d.ref(1)
	}
	for {
		op := d.b[d.pos]
		d.pos++
		switch op {
		case 0:
			return
		case 1, 5, 6:
			d.uleb()
		case 2:
			d.sleb()
		case 3, 4:
			d.uleb()
			d.ref(1)
			d.uleb()
			if op == 4 {
				d.ref(1)
			}
		case 9:
			d.ref(1)
		}
	}
}

func (d *dex) annotation() {
	d.uleb()
	for n := d.uleb(); n > 0; n-- {
		d.ref(0)
		d.value()
	}
}

func (d *dex) array() {
	for n := d.uleb(); n > 0; n-- {
		d.value()
	}
}

func (d *dex) value() {
	head := d.b[d.pos]
	d.pos++
	size := int(head>>5) + 1
	switch head & 31 {
	case 0x1c:
		d.array()
	case 0x1d:
		d.annotation()
	case 0x1e, 0x1f: // null, boolean
	case 0x17:
		var v uint32
		for i := 0; i < size; i++ {
			v |= uint32(d.b[d.pos+i]) << (8 * i)
		}
		v = d.remap[v]
		for i := 0; i < size; i++ {
			d.b[d.pos+i] = byte(v)
			v >>= 8
		}
		if v != 0 {
			panic(errDex("an index doesn't fit in its value"))
		}
		d.pos += size
	default:
		d.pos += size
	}
}
