// Package rtcmsg reads and writes the messages that set up calls on headsets.
// They are Thrift structures in the compact protocol: a header, and right
// behind it a body, which may be compressed.
package rtcmsg

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
)

// Struct holds a structure's fields by number. Values are bool, int64 (every
// whole number), float64, string (text and bytes), List, Map and Struct.
type Struct map[int16]any

// List also stands for sets.
type List []any

// Map keeps its entries' order.
type Map []Entry
type Entry struct{ Key, Value any }

// Small numbers have types of their own on the wire.
type (
	I8  int8
	I16 int16
	I32 int32
	I64 int64
)

var ErrDamaged = errors.New("rtcmsg: damaged message")

const (
	tTrue   = 1
	tFalse  = 2
	tI8     = 3
	tI16    = 4
	tI32    = 5
	tI64    = 6
	tDouble = 7
	tString = 8
	tList   = 9
	tSet    = 10
	tMap    = 11
	tStruct = 12
	tFloat  = 13
	deepest = 24
	most    = 1 << 16 // elements of one message
)

type reader struct {
	b    []byte
	left int
}

func (r *reader) byte() byte {
	if len(r.b) == 0 {
		panic(ErrDamaged)
	}
	c := r.b[0]
	r.b = r.b[1:]
	return c
}

func (r *reader) take(n uint64) []byte {
	if n > uint64(len(r.b)) {
		panic(ErrDamaged)
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) uvar() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		panic(ErrDamaged)
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) int() int64 {
	v := r.uvar()
	return int64(v>>1) ^ -int64(v&1)
}

func (r *reader) count(n uint64) int {
	if n > uint64(r.left) {
		panic(ErrDamaged)
	}
	r.left -= int(n)
	return int(n)
}

// Read takes one structure and returns what follows it.
func Read(b []byte) (s Struct, rest []byte, err error) {
	defer func() {
		if x := recover(); x != nil {
			if x != any(ErrDamaged) {
				panic(x)
			}
			s, rest, err = nil, nil, ErrDamaged
		}
	}()
	r := &reader{b: b, left: most}
	s = r.fields(0)
	return s, r.b, nil
}

func (r *reader) fields(depth int) Struct {
	if depth > deepest {
		panic(ErrDamaged)
	}
	out := Struct{}
	for id := int16(0); ; {
		c := r.byte()
		if c == 0 {
			return out
		}
		if d := c >> 4; d != 0 {
			id += int16(d)
		} else {
			id = int16(r.int())
		}
		r.count(1)
		switch t := c & 15; t {
		case tTrue, tFalse:
			out[id] = t == tTrue
		default:
			out[id] = r.value(t, depth)
		}
	}
}

func (r *reader) value(t byte, depth int) any {
	switch t {
	case tTrue, tFalse: // inside a list, where it takes a byte
		return r.byte() == tTrue
	case tI8:
		return int64(int8(r.byte()))
	case tI16, tI32, tI64:
		return r.int()
	case tDouble:
		return math.Float64frombits(binary.BigEndian.Uint64(r.take(8)))
	case tFloat:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(r.take(4))))
	case tString:
		return string(r.take(r.uvar()))
	case tList, tSet:
		c := r.byte()
		n := uint64(c >> 4)
		if n == 15 {
			n = r.uvar()
		}
		out := make(List, r.count(n))
		for i := range out {
			out[i] = r.value(c&15, depth+1)
		}
		return out
	case tMap:
		n := r.count(r.uvar())
		if n == 0 {
			return Map{}
		}
		c, out := r.byte(), make(Map, n)
		for i := range out {
			out[i].Key = r.value(c>>4, depth+1)
			out[i].Value = r.value(c&15, depth+1)
		}
		return out
	case tStruct:
		return r.fields(depth + 1)
	}
	panic(ErrDamaged)
}

func kind(v any) byte {
	switch v := v.(type) {
	case bool:
		if v {
			return tTrue
		}
		return tFalse
	case I8:
		return tI8
	case I16:
		return tI16
	case I32:
		return tI32
	case I64, int64:
		return tI64
	case string:
		return tString
	case List:
		return tList
	case Map:
		return tMap
	case Struct:
		return tStruct
	}
	panic("rtcmsg: a value without a type")
}

// Append writes the structure behind b.
func Append(b []byte, s Struct) []byte {
	ids := make([]int, 0, len(s))
	for id := range s {
		ids = append(ids, int(id))
	}
	sort.Ints(ids)
	last := 0
	for _, id := range ids {
		v := s[int16(id)]
		t := kind(v)
		if d := id - last; d > 0 && d < 16 {
			b = append(b, byte(d)<<4|t)
		} else {
			b = binary.AppendVarint(append(b, t), int64(id))
		}
		last = id
		if t != tTrue && t != tFalse {
			b = value(b, v)
		}
	}
	return append(b, 0)
}

func value(b []byte, v any) []byte {
	switch v := v.(type) {
	case bool:
		return append(b, kind(v))
	case I8:
		return append(b, byte(v))
	case I16:
		return binary.AppendVarint(b, int64(v))
	case I32:
		return binary.AppendVarint(b, int64(v))
	case I64:
		return binary.AppendVarint(b, int64(v))
	case int64:
		return binary.AppendVarint(b, v)
	case string:
		return append(binary.AppendUvarint(b, uint64(len(v))), v...)
	case List:
		t := byte(tString)
		if len(v) > 0 {
			t = kind(v[0])
		}
		if len(v) < 15 {
			b = append(b, byte(len(v))<<4|t)
		} else {
			b = binary.AppendUvarint(append(b, 0xf0|t), uint64(len(v)))
		}
		for _, x := range v {
			b = value(b, x)
		}
		return b
	case Map:
		b = binary.AppendUvarint(b, uint64(len(v)))
		if len(v) > 0 {
			b = append(b, kind(v[0].Key)<<4|kind(v[0].Value))
		}
		for _, e := range v {
			b = value(value(b, e.Key), e.Value)
		}
		return b
	case Struct:
		return Append(b, v)
	}
	panic("rtcmsg: a value without a type")
}

// The getters return nothing for what is missing or of another type.

func (s Struct) Text(id int16) string   { v, _ := s[id].(string); return v }
func (s Struct) Int(id int16) int64     { v, _ := s[id].(int64); return v }
func (s Struct) Bool(id int16) bool     { v, _ := s[id].(bool); return v }
func (s Struct) Struct(id int16) Struct { v, _ := s[id].(Struct); return v }
func (s Struct) List(id int16) List     { v, _ := s[id].(List); return v }
func (s Struct) Map(id int16) Map       { v, _ := s[id].(Map); return v }
