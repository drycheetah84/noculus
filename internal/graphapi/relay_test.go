package graphapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
)

// relayVars guesses a value for each variable of a document.
func (w *world) relayVars(op relayOp, kind string) map[string]any {
	v := map[string]any{}
	for k, def := range op.Vars {
		l := strings.ToLower(k)
		switch {
		case def != nil || strings.HasPrefix(k, "__relay"):
		case l == "input" || l == "args" || l == "data" || l == "inputs" || l == "query_data" || l == "searchargs" || l == "filters" || l == "event":
			v[k] = map[string]any{}
		case strings.Contains(l, "cursor") || l == "after" || l == "before":
		case strings.Contains(l, "userid") || l == "profileid" || l == "recipientid" || l == "gifterid":
			v[k] = w.b.OculusID
		case strings.HasSuffix(l, "s") && strings.Contains(l, "id"):
			v[k] = []any{w.app.ID}
		case l == "id" || strings.HasSuffix(l, "id") || l == "targetid":
			v[k] = map[string]string{"": w.app.ID, "user": w.a.OculusID}[kind]
		case strings.HasPrefix(l, "is") || strings.HasPrefix(l, "has") || strings.HasPrefix(l, "should") || strings.HasPrefix(l, "include") || strings.HasPrefix(l, "use") || strings.HasPrefix(l, "enable"):
			v[k] = true
		case strings.Contains(l, "count") || strings.Contains(l, "first") || strings.Contains(l, "limit") || strings.Contains(l, "width") || strings.Contains(l, "height") || strings.Contains(l, "scale"):
			v[k] = 2
		}
	}
	return v
}

// TestRelayDocuments runs every compiled document of the React Native apps.
// RELAY_SURVEY=<file> writes which fields had no data, by type.
func TestRelayDocuments(t *testing.T) {
	w := newWorld(t)
	ids := []string{}
	for id := range relay.Ops {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	missing := map[string][]string{}
	for _, id := range ids {
		op := relay.Ops[id]
		// Queries first: mutations change the world.
		if op.Kind == "query" {
			w.surveyRelay(id, op, missing)
		}
	}
	for _, id := range ids {
		if op := relay.Ops[id]; op.Kind != "query" {
			w.surveyRelay(id, op, missing)
		}
	}
	for k := range missing {
		t.Errorf("no answer for %s (%v)", k, missing[k])
	}
	if f := os.Getenv("RELAY_SURVEY"); f != "" {
		b, _ := json.MarshalIndent(missing, "", " ")
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (w *world) surveyRelay(id string, op relayOp, missing map[string][]string) {
	for _, kind := range []string{"", "user"} {
		ctx := w.s.withToken(context.Background(), w.ta)
		_, r, err := w.s.runRelay(ctx, op, &Request{DocID: id, Variables: w.relayVars(op, kind)})
		if err != nil && !errors.Is(err, errNoPayments) {
			w.t.Errorf("%s: %v", op.Name, err)
		}
		for _, m := range r.missed() {
			if l := missing[m]; len(l) == 0 || l[len(l)-1] != op.Name {
				missing[m] = append(l, op.Name)
			}
		}
	}
}
