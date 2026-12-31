package patcher

import (
	"bytes"
	"errors"
	"math/bits"
	"sort"
)

// Meta packs its apps with a slow compressor that Go's can't match, so a
// changed file would no longer fit in its place. repack keeps the choices of
// the original stream and only makes new ones where the content differs.

// token is a byte (dist 0, n is its value) or a copy of n earlier bytes.
type token struct{ n, dist uint16 }

var (
	lenBase, lenExtra   [29]int
	distBase, distExtra [30]int
	clOrder             = [19]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}
	errDeflate          = errors.New("damaged compressed data")
)

func init() {
	at := 3
	for i := range lenBase {
		if i >= 8 {
			lenExtra[i] = i/4 - 1
		}
		lenBase[i] = at
		at += 1 << lenExtra[i]
	}
	lenBase[28], lenExtra[28] = 258, 0
	at = 1
	for i := range distBase {
		if i >= 4 {
			distExtra[i] = i/2 - 1
		}
		distBase[i] = at
		at += 1 << distExtra[i]
	}
}

type bitReader struct {
	b    []byte
	at   int
	hold uint64
	n    int
}

func (r *bitReader) bits(n int) int {
	for r.n < n {
		if r.at >= len(r.b) {
			panic(errDeflate)
		}
		r.hold |= uint64(r.b[r.at]) << r.n
		r.at++
		r.n += 8
	}
	v := int(r.hold & (1<<n - 1))
	r.hold >>= n
	r.n -= n
	return v
}

// huffman decodes by counting codes of each length.
type huffman struct {
	count [16]int
	syms  []int
}

func newHuffman(lens []byte) *huffman {
	h := &huffman{syms: make([]int, 0, len(lens))}
	for l := byte(1); l < 16; l++ {
		for s, x := range lens {
			if x == l {
				h.count[l]++
				h.syms = append(h.syms, s)
			}
		}
	}
	return h
}

func (r *bitReader) sym(h *huffman) int {
	code, first, index := 0, 0, 0
	for l := 1; l < 16; l++ {
		code |= r.bits(1)
		if code-h.count[l] < first {
			return h.syms[index+code-first]
		}
		index += h.count[l]
		first = (first + h.count[l]) << 1
		code <<= 1
	}
	panic(errDeflate)
}

func (r *bitReader) place() int { return r.at*8 - r.n }

// packed is a block of a deflate stream: its tokens, its codes, and where its
// kind and codes, its tokens and its end stand, in bits.
type packed struct {
	tokens           []token
	lit, dist        []byte // lengths of the codes, nil if it isn't compressed
	head, body, stop int
}

// unpack splits a deflate stream into its blocks.
func unpack(b []byte) (blocks []packed, err error) {
	defer func() {
		if recover() != nil {
			err = errDeflate
		}
	}()
	r := &bitReader{b: b}
	for last := false; !last; {
		last = r.bits(1) == 1
		var out packed
		out.head = r.place()
		switch r.bits(2) {
		case 0:
			r.bits(r.n % 8)
			n := r.bits(16)
			r.bits(16)
			for ; n > 0; n-- {
				out.tokens = append(out.tokens, token{n: uint16(r.bits(8))})
			}
			blocks = append(blocks, out)
			continue
		case 1:
			l := make([]byte, 288)
			for i := range l {
				switch {
				case i < 144 || i >= 280:
					l[i] = 8
				case i < 256:
					l[i] = 9
				default:
					l[i] = 7
				}
			}
			out.lit, out.dist = l, bytes.Repeat([]byte{5}, 30)
		case 2:
			nl, nd, nc := r.bits(5)+257, r.bits(5)+1, r.bits(4)+4
			cl := make([]byte, 19)
			for i := 0; i < nc; i++ {
				cl[clOrder[i]] = byte(r.bits(3))
			}
			h := newHuffman(cl)
			var lens []byte
			for len(lens) < nl+nd {
				switch s := r.sym(h); s {
				case 16:
					lens = append(lens, bytes.Repeat(lens[len(lens)-1:], 3+r.bits(2))...)
				case 17:
					lens = append(lens, make([]byte, 3+r.bits(3))...)
				case 18:
					lens = append(lens, make([]byte, 11+r.bits(7))...)
				default:
					lens = append(lens, byte(s))
				}
			}
			out.lit, out.dist = lens[:nl:nl], lens[nl:nl+nd]
		default:
			return nil, errDeflate
		}
		out.body = r.place()
		lit, dist := newHuffman(out.lit), newHuffman(out.dist)
		for {
			s := r.sym(lit)
			if s == 256 {
				break
			}
			if s < 256 {
				out.tokens = append(out.tokens, token{n: uint16(s)})
				continue
			}
			n := lenBase[s-257] + r.bits(lenExtra[s-257])
			d := r.sym(dist)
			out.tokens = append(out.tokens, token{uint16(n), uint16(distBase[d] + r.bits(distExtra[d]))})
		}
		out.stop = r.place()
		blocks = append(blocks, out)
	}
	return blocks, nil
}

// repack compresses data, a changed version of what old unpacks to.
func repack(old, data []byte) ([]byte, error) {
	blocks, err := unpack(old)
	if err != nil {
		return nil, err
	}
	w := &bitWriter{}
	seen := make(map[uint32][]int32) // where groups of four bytes stand
	added := 0
	find := func(at, end int) token {
		for ; added < at; added++ {
			if added+4 <= len(data) {
				k := le.Uint32(data[added:])
				seen[k] = append(seen[k], int32(added))
			}
		}
		if at+4 > end {
			return token{n: uint16(data[at])}
		}
		best := token{n: uint16(data[at])}
		c := seen[le.Uint32(data[at:])]
		for i, tries := len(c)-1, 0; i >= 0 && tries < 256; i, tries = i-1, tries+1 {
			from := int(c[i])
			if at-from > 32768 {
				break
			}
			n := 0
			for n < 258 && at+n < end && data[from+n] == data[at+n] {
				n++
			}
			if n >= 4 && (best.dist == 0 || n > int(best.n)) {
				best = token{uint16(n), uint16(at - from)}
			}
		}
		return best
	}
	at := 0
	for i, was := range blocks {
		in, kept := was.tokens, true
		var out []token
		for k := 0; k < len(in); {
			t := in[k]
			n := 1
			if t.dist > 0 {
				n = int(t.n)
			}
			if at+n > len(data) {
				return nil, errDeflate
			}
			if t.dist == 0 && byte(t.n) == data[at] || t.dist > 0 && int(t.dist) <= at && same(data, at, int(t.dist), n) {
				out = append(out, t)
				at += n
				k++
				continue
			}
			kept = false
			// Gather the run of tokens that no longer fit and choose anew.
			end := at + n
			for k++; k < len(in); k++ {
				t := in[k]
				n := 1
				if t.dist > 0 {
					n = int(t.n)
				}
				if end+n > len(data) {
					return nil, errDeflate
				}
				if t.dist > 0 && int(t.dist) <= end && same(data, end, int(t.dist), n) {
					break
				}
				if t.dist == 0 && byte(t.n) == data[end] {
					break
				}
				end += n
			}
			for at < end {
				t := find(at, end)
				out = append(out, t)
				if t.dist > 0 {
					at += int(t.n)
				} else {
					at++
				}
			}
		}
		w.put(0, 1)
		if i == len(blocks)-1 {
			w.final()
		}
		if was.lit == nil {
			w.block(out)
		} else if kept {
			w.copy(old, was.head, was.stop)
		} else {
			w.shorter(out, was, old)
		}
	}
	if at != len(data) {
		return nil, errDeflate
	}
	return w.done(), nil
}

func same(b []byte, at, dist, n int) bool {
	for i := at; i < at+n; i++ {
		if b[i] != b[i-dist] {
			return false
		}
	}
	return true
}

type bitWriter struct {
	b    []byte
	hold uint64
	n    int
}

func (w *bitWriter) put(v, n int) {
	w.hold |= uint64(v) << w.n
	for w.n += n; w.n >= 8; w.n -= 8 {
		w.b = append(w.b, byte(w.hold))
		w.hold >>= 8
	}
}

func (w *bitWriter) done() []byte {
	if w.n > 0 {
		w.b = append(w.b, byte(w.hold))
	}
	return w.b
}

// final marks the block that starts here, whose first bit was just written.
func (w *bitWriter) final() {
	if w.n == 0 {
		w.b[len(w.b)-1] |= 0x80
	} else {
		w.hold |= 1 << (w.n - 1)
	}
}

func (w *bitWriter) size() int { return len(w.b)*8 + w.n }

func (w *bitWriter) copy(b []byte, from, to int) {
	for ; from < to; from++ {
		w.put(int(b[from/8]>>(from%8)&1), 1)
	}
}

// shorter writes changed tokens with new codes or with those of the block.
func (w *bitWriter) shorter(ts []token, was packed, old []byte) {
	fresh := &bitWriter{}
	fresh.block(ts)
	if lits, dists := tally(ts); covers(was.lit, lits) && covers(was.dist, dists) {
		same := &bitWriter{}
		same.copy(old, was.head, was.body)
		same.tokens(ts, was.lit, was.dist)
		if same.size() <= fresh.size() {
			fresh = same
		}
	}
	n := fresh.size()
	w.copy(fresh.done(), 0, n)
}

func covers(lens []byte, uses []int) bool {
	for s, n := range uses {
		if n > 0 && (s >= len(lens) || lens[s] == 0) {
			return false
		}
	}
	return true
}

func lenCode(n int) int  { return sort.Search(29, func(i int) bool { return lenBase[i] > n }) - 1 }
func distCode(n int) int { return sort.Search(30, func(i int) bool { return distBase[i] > n }) - 1 }

// tally counts how often tokens use each code.
func tally(ts []token) (lits, dists []int) {
	lits, dists = make([]int, 286), make([]int, 30)
	lits[256] = 1
	for _, t := range ts {
		if t.dist == 0 {
			lits[t.n]++
		} else {
			lits[257+lenCode(int(t.n))]++
			dists[distCode(int(t.dist))]++
		}
	}
	return lits, dists
}

// block writes tokens with the best codes for them, after the first bit.
func (w *bitWriter) block(ts []token) {
	lits, dists := tally(ts)
	ll, dl := codeLengths(lits, 15), codeLengths(dists, 15)
	nl, nd := 286, 30
	for nl > 257 && ll[nl-1] == 0 {
		nl--
	}
	for nd > 1 && dl[nd-1] == 0 {
		nd--
	}
	// The lengths are packed themselves, with codes for repetitions.
	all := append(bytes.Clone(ll[:nl]), dl[:nd]...)
	type piece struct{ sym, extra, bits int }
	var ps []piece
	for i := 0; i < len(all); {
		n := 1
		for i+n < len(all) && all[i+n] == all[i] {
			n++
		}
		i += n
		v := int(all[i-1])
		if v == 0 {
			for ; n >= 11; n -= min(n, 138) {
				ps = append(ps, piece{18, min(n, 138) - 11, 7})
			}
			if n >= 3 {
				ps = append(ps, piece{17, n - 3, 3})
				n = 0
			}
		} else {
			ps = append(ps, piece{sym: v})
			for n--; n >= 3; n -= min(n, 6) {
				ps = append(ps, piece{16, min(n, 6) - 3, 2})
			}
		}
		for ; n > 0; n-- {
			ps = append(ps, piece{sym: v})
		}
	}
	cls := make([]int, 19)
	for _, p := range ps {
		cls[p.sym]++
	}
	cl := codeLengths(cls, 7)
	nc := 19
	for nc > 4 && cl[clOrder[nc-1]] == 0 {
		nc--
	}
	w.put(2, 2)
	w.put(nl-257, 5)
	w.put(nd-1, 5)
	w.put(nc-4, 4)
	for i := 0; i < nc; i++ {
		w.put(int(cl[clOrder[i]]), 3)
	}
	cc := codes(cl)
	for _, p := range ps {
		w.put(cc[p.sym], int(cl[p.sym]))
		w.put(p.extra, p.bits)
	}
	w.tokens(ts, ll, dl)
}

func (w *bitWriter) tokens(ts []token, ll, dl []byte) {
	lc, dc := codes(ll), codes(dl)
	for _, t := range ts {
		if t.dist == 0 {
			w.put(lc[t.n], int(ll[t.n]))
			continue
		}
		l, d := lenCode(int(t.n)), distCode(int(t.dist))
		w.put(lc[257+l], int(ll[257+l]))
		w.put(int(t.n)-lenBase[l], lenExtra[l])
		w.put(dc[d], int(dl[d]))
		w.put(int(t.dist)-distBase[d], distExtra[d])
	}
	w.put(lc[256], int(ll[256]))
}

// codeLengths gives each used symbol the length of its Huffman code, with the
// package-merge method: the best lengths up to a limit.
func codeLengths(freq []int, limit int) []byte {
	type item struct {
		weight int
		syms   []int
	}
	var leaves []item
	for s, f := range freq {
		if f > 0 {
			leaves = append(leaves, item{f, []int{s}})
		}
	}
	out := make([]byte, len(freq))
	for s := 0; len(leaves) < 2; s++ { // decoders want two codes
		if freq[s] == 0 {
			leaves = append(leaves, item{1, []int{s}})
		}
	}
	byWeight := func(l []item) { sort.SliceStable(l, func(i, j int) bool { return l[i].weight < l[j].weight }) }
	byWeight(leaves)
	row := leaves
	for i := 1; i < limit; i++ {
		var next []item
		for k := 0; k+1 < len(row); k += 2 {
			next = append(next, item{row[k].weight + row[k+1].weight, append(append([]int{}, row[k].syms...), row[k+1].syms...)})
		}
		next = append(next, leaves...)
		byWeight(next)
		row = next
	}
	for _, it := range row[:2*len(leaves)-2] {
		for _, s := range it.syms {
			out[s]++
		}
	}
	return out
}

// codes numbers the codes in the standard order, first bit lowest.
func codes(lens []byte) []int {
	out := make([]int, len(lens))
	next := 0
	for l := 1; l < 16; l++ {
		for s, x := range lens {
			if int(x) == l {
				out[s] = int(bits.Reverse16(uint16(next)) >> (16 - l))
				next++
			}
		}
		next <<= 1
	}
	return out
}
