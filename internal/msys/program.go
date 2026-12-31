// Package msys writes programs for the message engine of Meta's apps ("msys").
//
// A chat screen shows what is in the engine's SQLite database. A server
// answers the engine's requests with a program in its bytecode ("dasm"), which
// changes that database in one transaction. Meta's servers call hundreds of
// stored procedures; this package only uses the instructions that run SQL.
//
// The encoding was read from libscrollmerged.so of SocialPlatform 294 and
// checked by running programs in its interpreter. It is Thrift's compact
// protocol: a program is {1: name, 2: [block]}, a block {1: [step]}, a step
// {1: operation, 2: [value]}, and a value a union by type.
package msys

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The operations used here. Their values are taken from the stack, the first
// one on top.
const (
	opPrepare  = 0x0b // register, SQL
	opFinalize = 0x12 // register
	opBind     = 0x23 // register, column from 1, value
	opReset    = 0x24 // register
	opDrop     = 0x27
	opStep     = 0x74 // register; leaves a number on the stack
)

const (
	maxSteps = 300000
	maxBytes = 8 << 20
)

// Program is a list of SQL statements that change the engine's database.
type Program struct {
	steps []byte
	n     int
	err   error
}

// Exec runs a statement once for each row of values, which are nil, bool, int,
// int64 or string. A statement without values needs one empty row.
func (p *Program) Exec(sql string, rows ...[]any) {
	if len(rows) == 0 {
		return
	}
	p.step(opPrepare, reg{}, sql)
	for i, row := range rows {
		if i > 0 {
			p.step(opReset, reg{})
		}
		for k, v := range row {
			p.step(opBind, reg{}, col(k+1), v)
		}
		p.step(opStep, reg{})
		p.step(opDrop)
	}
	p.step(opFinalize, reg{})
}

// Bytes is the finished program.
func (p *Program) Bytes() ([]byte, error) {
	switch {
	case p.err != nil:
		return nil, p.err
	case p.n == 0:
		return nil, errors.New("msys: a program needs a statement")
	case p.n > maxSteps || len(p.steps) > maxBytes:
		return nil, errors.New("msys: the program is too large")
	}
	// The engine recognises a program by the fifth byte, the field after a
	// name of two letters.
	out := []byte{0x18, 2, 'n', 'c', 0x19}
	out = append(list(out, 1), 0x19) // one block, whose first field is the steps
	out = append(list(out, p.n), p.steps...)
	return append(out, 0, 0), nil
}

type (
	reg struct{} // the only register used, 0
	col int32
)

func list(out []byte, n int) []byte {
	if n < 15 {
		return append(out, byte(n)<<4|12)
	}
	return binary.AppendUvarint(append(out, 0xfc), uint64(n))
}

func (p *Program) step(op byte, values ...any) {
	p.n++
	p.steps = append(p.steps, 0x13, op)
	if len(values) > 0 {
		p.steps = list(append(p.steps, 0x19), len(values))
		for _, v := range values {
			p.value(v)
		}
	}
	p.steps = append(p.steps, 0)
}

func (p *Program) value(v any) {
	switch v := v.(type) {
	case nil:
	case reg:
		p.steps = append(p.steps, 0x53, 0)
	case col:
		p.steps = binary.AppendVarint(append(p.steps, 0x15), int64(v))
	case bool:
		p.steps = append(p.steps, 0x26, 0)
		if v {
			p.steps[len(p.steps)-1] = 2
		}
	case int:
		p.steps = binary.AppendVarint(append(p.steps, 0x26), int64(v))
	case int64:
		p.steps = binary.AppendVarint(append(p.steps, 0x26), v)
	case string:
		for i := range len(v) {
			if v[i] == 0 { // texts end at a zero byte
				v = v[:i]
				break
			}
		}
		p.steps = append(binary.AppendUvarint(append(p.steps, 0x38), uint64(len(v))), v...)
	default:
		p.err = fmt.Errorf("msys: can't write a %T", v)
	}
	p.steps = append(p.steps, 0)
}
