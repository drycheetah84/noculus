package graphapi

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// The Store, Avatar Editor, Gallery, first-time setup and Integrity apps are
// React Native bundles whose queries were compiled by Relay. relay.json.gz
// holds those documents completely: arguments, aliases, types and selections
// (see tools/firmware/relay_*.py). Unlike the native apps' catalogue nothing
// has to be guessed, so they are executed like ordinary GraphQL.
//
//go:embed relay.json.gz
var relayGz []byte

type relaySel struct {
	Name  string              `json:"n"`
	Alias string              `json:"a"`
	Args  map[string]relayArg `json:"g"`
	Type  string              `json:"t"` // concrete type, "" if abstract
	List  int                 `json:"p"`
	Set   *int                `json:"s"` // nil for scalars
	On    string              `json:"on"`
	Key   string              `json:"x"`  // __isType, set if On is an interface
	Var   string              `json:"if"` // condition on this variable
	Is    bool                `json:"is"`
	Disc  string              `json:"k"`
}

func (s *relaySel) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &s.Name)
	}
	type plain relaySel
	return json.Unmarshal(b, (*plain)(s))
}

func (s *relaySel) key() string {
	if s.Alias != "" {
		return s.Alias
	}
	return s.Name
}

type relayArg struct {
	Value  any                 `json:"v"`
	Var    string              `json:"$"`
	Fields map[string]relayArg `json:"o"`
	Items  []relayArg          `json:"l"`
}

func (a relayArg) eval(vars map[string]any) any {
	switch {
	case a.Var != "":
		return vars[a.Var]
	case a.Fields != nil:
		o := map[string]any{}
		for k, f := range a.Fields {
			o[k] = f.eval(vars)
		}
		return o
	case a.Items != nil:
		l := make([]any, len(a.Items))
		for i, e := range a.Items {
			l[i] = e.eval(vars)
		}
		return l
	}
	return a.Value
}

type relayOp struct {
	Name string         `json:"name"`
	Kind string         `json:"kind"`
	Apps []string       `json:"apps"`
	Vars map[string]any `json:"vars"` // with defaults
	Set  int            `json:"s"`
}

type relayCatalog struct {
	Ops  map[string]relayOp `json:"ops"` // by doc id
	Sets [][]relaySel       `json:"sets"`
}

var relay = func() relayCatalog {
	var c relayCatalog
	z, err := gzip.NewReader(bytes.NewReader(relayGz))
	if err == nil {
		err = json.NewDecoder(z).Decode(&c)
	}
	if err != nil {
		panic("graphapi: embedded relay.json.gz is invalid: " + err.Error())
	}
	return c
}()

// interfaces lists which concrete types implement the interfaces that the
// documents test for. Types not listed are matched by the fields they have.
var interfaces = map[string][]string{
	"AppStoreItem":           {"Application", "IAPItem", "AppItemBundle"},
	"AppStoreSection":        {"AppStoreCuratedSection"},
	"InAppPurchasableItem":   {"IAPItem"},
	"ItemWithContentRating":  {"Application", "IAPItem", "AppItemBundle"},
	"WishlistableItem":       {"Application", "IAPItem"},
	"XFBMVMDisplayUnit":      {"Application", "IAPItem", "AppItemBundle"},
	"SdkUser":                {"User"},
	"VRProfile":              {"User"},
	"VRProfileWithFollowers": {"User"},
}

type relayRun struct {
	*exec
	vars    map[string]any
	missing map[string]bool // "Type.field" the graph does not define
}

func (s *Service) runRelay(ctx context.Context, op relayOp, req *Request) (any, *relayRun, error) {
	vars := map[string]any{}
	for k, v := range op.Vars {
		vars[k] = v
	}
	for k, v := range req.Variables {
		vars[k] = v
	}
	r := &relayRun{exec: s.newExec(ctx, op.Name, req), vars: vars, missing: map[string]bool{}}
	r.args, r.relay = flattenArgs(vars), true
	rootType := strings.ToUpper(op.Kind[:1]) + op.Kind[1:]
	fs := newFields()
	r.collect(fs, op.Set, rootType, nil)
	out := map[string]any{}
	for _, k := range fs.order {
		f := fs.m[k]
		fn, ok := roots[f.sel.Name]
		if !ok {
			r.missing[rootType+"."+f.sel.Name] = true
			out[k] = r.absent(f)
			continue
		}
		out[k] = r.withArgs(f.sel, func() any { return r.value(fn(r.exec), f, rootType) })
		if r.err != nil {
			return nil, r, r.err
		}
	}
	return out, r, nil
}

// withArgs makes a field's own arguments visible to its resolver.
func (r *relayRun) withArgs(s *relaySel, f func() any) any {
	if len(s.Args) == 0 {
		return f()
	}
	old := r.args
	own := map[string]any{}
	for k, a := range s.Args {
		own[k] = a.eval(r.vars)
	}
	r.args = map[string]any{}
	for k, v := range old {
		r.args[k] = v
	}
	for k, v := range flattenArgs(own) {
		r.args[k] = v
	}
	defer func() { r.args = old }()
	return f()
}

// relayField is one response key with the merged selections of its object.
type relayField struct {
	sel  *relaySel
	sets []int
}

type relayFields struct {
	order []string
	m     map[string]*relayField
	marks map[string]bool // __isType keys
}

func newFields() *relayFields {
	return &relayFields{m: map[string]*relayField{}, marks: map[string]bool{}}
}

func (r *relayRun) collect(fs *relayFields, set int, typ string, o Obj) {
	sels := relay.Sets[set]
	for i := range sels {
		s := &sels[i]
		switch {
		case s.Disc != "":
			if r.implements(typ, strings.TrimPrefix(s.Disc, "__is"), o, -1) {
				fs.marks[s.Disc] = true
			}
		case s.Var != "":
			if b, _ := r.vars[s.Var].(bool); b == s.Is {
				r.collect(fs, *s.Set, typ, o)
			}
		case s.On != "":
			if s.On == typ || (s.Key != "" && r.implements(typ, s.On, o, *s.Set)) {
				if s.Key != "" {
					fs.marks[s.Key] = true
				}
				r.collect(fs, *s.Set, typ, o)
			}
		default:
			f := fs.m[s.key()]
			if f == nil {
				f = &relayField{sel: s}
				fs.m[s.key()] = f
				fs.order = append(fs.order, s.key())
			}
			if s.Set != nil {
				f.sets = append(f.sets, *s.Set)
			}
		}
	}
}

func (r *relayRun) implements(typ, iface string, o Obj, set int) bool {
	if typ == iface {
		return true
	}
	if l, ok := interfaces[iface]; ok {
		return contains(l, typ)
	}
	if _, ok := o["id"]; ok && (iface == "Node" || iface == "Entity") {
		return true
	}
	if set < 0 {
		return false
	}
	for _, s := range relay.Sets[set] {
		if s.Name != "" && s.Name != "id" && s.Name != "__typename" {
			if _, ok := o[s.Name]; ok {
				return true
			}
		}
	}
	return false
}

func (r *relayRun) object(o Obj, sets []int, typ string) map[string]any {
	if t, _ := o["__typename"].(string); t != "" {
		typ = t
	}
	fs := newFields()
	for _, set := range sets {
		r.collect(fs, set, typ, o)
	}
	out := map[string]any{}
	for k := range fs.marks {
		out[k] = typ
	}
	for _, k := range fs.order {
		f := fs.m[k]
		if f.sel.Name == "__typename" {
			out[k] = typ
			continue
		}
		v, ok := o[f.sel.Name]
		if !ok {
			if name := typ + "." + f.sel.Name; !absentFields[name] {
				r.missing[name] = true
			}
			out[k] = r.absent(f)
			continue
		}
		if fn, lazy := v.(func() any); lazy {
			if r.err != nil {
				return out
			}
			out[k] = r.withArgs(f.sel, func() any { return r.value(fn(), f, typ) })
			continue
		}
		out[k] = r.value(v, f, typ)
	}
	return out
}

// absent is the answer for a field without data: lists and connections are
// empty rather than null because callers iterate over them.
func (r *relayRun) absent(f *relayField) any {
	if f.sel.Set == nil {
		return nil
	}
	if f.sel.List == 1 {
		return []any{}
	}
	if strings.HasSuffix(f.sel.Type, "Connection") {
		miss := r.missing
		r.missing = map[string]bool{}
		defer func() { r.missing = miss }()
		return r.object(conn(nil), f.sets, f.sel.Type)
	}
	return nil
}

func (r *relayRun) value(v any, f *relayField, parent string) any {
	if fn, ok := v.(func() any); ok {
		v = fn()
	}
	leaf := f.sel.Set == nil
	switch t := v.(type) {
	case nil:
		return r.absent(f)
	case Obj:
		switch {
		case t == nil:
			return r.absent(f)
		case leaf:
			r.missing[parent+"."+f.sel.Name+" (object, scalar wanted)"] = true
			return nil
		}
		if f.sel.Type == "" && t["__typename"] == nil {
			r.missing[parent+"."+f.sel.Name+" (no __typename)"] = true
		}
		o := r.object(t, f.sets, f.sel.Type)
		if f.sel.List == 1 {
			return []any{o}
		}
		return o
	case []Obj:
		if leaf {
			r.missing[parent+"."+f.sel.Name+" (objects, scalars wanted)"] = true
			return nil
		}
		if f.sel.List == 0 {
			if strings.HasSuffix(f.sel.Type, "Connection") {
				return r.object(conn(t), f.sets, f.sel.Type)
			}
			if len(t) == 0 {
				return nil
			}
			return r.value(t[0], f, parent)
		}
		out := make([]any, 0, len(t))
		for _, o := range t {
			if f.sel.Type == "" && o["__typename"] == nil {
				r.missing[parent+"."+f.sel.Name+" (no __typename)"] = true
			}
			out = append(out, r.object(o, f.sets, f.sel.Type))
		}
		return out
	}
	if !leaf {
		if _, ok := v.(raw); ok {
			return v
		}
		r.missing[parent+"."+f.sel.Name+" (scalar, object wanted)"] = true
		return r.absent(f)
	}
	return v
}

func (r *relayRun) missed() []string {
	out := make([]string, 0, len(r.missing))
	for k := range r.missing {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var errUnknownDocument = errors.New("unknown document")
