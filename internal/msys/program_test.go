package msys

import (
	"encoding/hex"
	"strings"
	"testing"
)

// These bytes ran in the interpreter of Meta's engine and changed a row.
const checked = "18026e63191c196c130b192c530000382f55504441544520746872656164732053455420736e69707065743d3f205748455245207468726561645f6b65793d3f00001323193c530000150200381348656c6c6f2066726f6d204e6f63756c75732100001323193c53000015040026e0c48b96d892c9b0020000" +
	"1374191c530000001327001312191c530000000000"

func TestProgram(t *testing.T) {
	var p Program
	p.Exec("UPDATE threads SET snippet=? WHERE thread_key=?", []any{"Hello from Noculus!", int64(85729242689663280)})
	b, err := p.Bytes()
	if err != nil || hex.EncodeToString(b) != checked {
		t.Fatalf("%x %v", b, err)
	}
	if b[4] != 0x19 {
		t.Fatal("the engine wouldn't take this for a program")
	}
}

func TestProgramLimits(t *testing.T) {
	var p Program
	p.Exec("SELECT 1")
	if _, err := p.Bytes(); err == nil {
		t.Fatal("no rows, no statement")
	}
	p.Exec("SELECT ?", []any{1.5})
	if _, err := p.Bytes(); err == nil {
		t.Fatal("a type that isn't supported")
	}
	p = Program{}
	p.Exec("SELECT ?,?,?,?", []any{nil, true, -1, "a\x00b"}, []any{nil, false, 0, strings.Repeat("ü", 100)})
	if b, err := p.Bytes(); err != nil || !strings.Contains(string(b), "8\x01a\x00") {
		t.Fatal(b, err)
	}
	p = Program{}
	p.Exec("SELECT ?", []any{strings.Repeat("a", maxBytes)})
	if _, err := p.Bytes(); err == nil {
		t.Fatal("too large")
	}
}
