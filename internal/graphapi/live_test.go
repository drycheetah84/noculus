package graphapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Every live question has an answer that stays the same while nothing changes.
func TestLive(t *testing.T) {
	w := newWorld(t)
	n := 0
	for name, op := range w.s.catalog {
		if !strings.HasSuffix(name, "LiveQuery") && !strings.HasSuffix(name, "Subscription") {
			continue
		}
		n++
		a, fixed, err := w.s.Live(t.Context(), w.ta, op.IDs[0][0], name, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		b, _, _ := w.s.Live(t.Context(), w.ta, op.IDs[0][0], name, nil)
		var out struct{ Data, Errors json.RawMessage }
		if json.Unmarshal(a, &out) != nil || out.Errors != nil || out.Data == nil || !bytes.Equal(a, b) {
			t.Errorf("%s\n%s\n%s", name, a, b)
		}
		if fixed {
			t.Log("without an answer of its own:", name)
		}
	}
	if n < 20 {
		t.Fatal(n)
	}
	for _, name := range []string{"OCGroupLeaveMutation", "HorizonPlusItemsQuery", "MadeUpLiveQuery"} {
		if _, _, err := w.s.Live(t.Context(), w.ta, "", name, nil); !errors.Is(err, ErrNotLive) {
			t.Error(name, err)
		}
	}
}
