package graphapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// catalog.json lists every persisted GraphQL operation shipped in the system
// apps of Quest 3 build 53145330037100520, with its doc ids and the response
// fields the calling code reads. The shapes were recovered from the bytecode
// (see docs/PROTOCOL.md), so they contain what clients consume, not Meta's
// full selection sets.
//
//go:embed catalog.json
var catalogJSON []byte

// shape is the selection of one object: field name -> scalar code (string),
// nested object (shape) or list of objects ([]shape with one element).
type shape map[string]any

type catalogOp struct {
	IDs          [][2]string `json:"ids"` // doc id, schema
	Apps         []string    `json:"apps"`
	Shape        shape       `json:"shape"`
	Unreferenced bool        `json:"unreferenced"` // shipped but not called by name in any app
}

func subShape(v any) (s shape, list bool) {
	if l, ok := v.([]any); ok {
		list = true
		if len(l) > 0 {
			v = l[0]
		}
	}
	m, _ := v.(map[string]any)
	return shape(m), list
}

func mergeShape(dst, src shape) {
	for k, v := range src {
		sub, list := subShape(v)
		if sub == nil {
			if _, ok := dst[k]; !ok {
				dst[k] = v
			}
			continue
		}
		cur, _ := subShape(dst[k])
		m := shape{}
		mergeShape(m, cur)
		mergeShape(m, sub)
		if list {
			dst[k] = []any{map[string]any(m)}
		} else {
			dst[k] = map[string]any(m)
		}
	}
}

// pin adds a dotted path to a shape; a "[]" suffix marks a list.
func pin(s shape, path []string) {
	key, list := strings.CutSuffix(path[0], "[]")
	cur, wasList := subShape(s[key])
	if cur == nil {
		cur = shape{}
	}
	if len(path) > 1 {
		pin(cur, path[1:])
	}
	if list || wasList {
		s[key] = []any{map[string]any(cur)}
	} else {
		s[key] = map[string]any(cur)
	}
}

// changes are fields that extraction ascribed to some queries by mistake,
// because the same class of an app also sends the mutation.
var changes = []string{"privacy_concept_set_privacy", "set_rl_xdevice_consent", "user_unblock", "xoc_follow_request_cancel_list", "xoc_group_create", "xoc_send_travel_notification"}

func loadCatalog() map[string]catalogOp {
	out := map[string]catalogOp{}
	if err := json.Unmarshal(catalogJSON, &out); err != nil {
		panic(fmt.Sprintf("graphapi: embedded catalog is invalid: %v", err))
	}
	full := map[string]shape{} // root field -> union of what any caller reads
	for _, op := range out {
		for f, v := range op.Shape {
			if sub, _ := subShape(v); len(sub) > 0 {
				if full[f] == nil {
					full[f] = shape{}
				}
				mergeShape(full[f], sub)
			}
		}
	}
	for name, op := range out {
		if op.Shape == nil {
			op.Shape = shape{}
		}
		if strings.HasSuffix(name, "Query") { // reading never changes anything
			for _, f := range changes {
				delete(op.Shape, f)
			}
		}
		for _, path := range rootOverrides[name] {
			pin(op.Shape, strings.Split(path, "."))
		}
		for f, v := range op.Shape {
			// Same field, known from another caller. The user graph is too
			// broad for that and is pinned per operation instead.
			if sub, list := subShape(v); len(sub) == 0 && f != "viewer" && full[f] != nil {
				if list {
					op.Shape[f] = []any{map[string]any(full[f])}
				} else {
					op.Shape[f] = map[string]any(full[f])
				}
			}
		}
		out[name] = op
	}
	return out
}

// CatalogStatus reports, for tests and the admin API, how each operation is served.
type CatalogStatus struct {
	Name    string   `json:"name"`
	Apps    []string `json:"apps"`
	Served  string   `json:"served"` // handler, resolver, partial, unused (no app calls it or reads its reply) or none
	Missing []string `json:"missing_roots,omitempty"`
}

func (s *Service) CatalogStatus() []CatalogStatus {
	out := make([]CatalogStatus, 0, len(s.catalog))
	for name, op := range s.catalog {
		st := CatalogStatus{Name: name, Apps: op.Apps, Served: "resolver"}
		if _, ok := s.handlers[name]; ok {
			st.Served = "handler"
		} else {
			n := 0
			for f := range op.Shape {
				if _, ok := roots[f]; ok {
					n++
				} else {
					st.Missing = append(st.Missing, f)
				}
			}
			sort.Strings(st.Missing)
			if n == 0 {
				st.Served = "none"
				if len(op.Shape) == 0 {
					st.Served = "unused"
				}
			} else if len(st.Missing) > 0 {
				st.Served = "partial"
			}
		}
		out = append(out, st)
	}
	for _, op := range relay.Ops {
		st := CatalogStatus{Name: op.Name, Apps: op.Apps, Served: "resolver"}
		for _, sel := range relay.Sets[op.Set] {
			if _, ok := roots[sel.Name]; !ok && sel.Name != "" && sel.Name != "__typename" {
				st.Served, st.Missing = "partial", append(st.Missing, sel.Name)
			}
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
