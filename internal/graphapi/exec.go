package graphapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// Obj is a node of the server's object graph. Values are scalars, Obj, []Obj
// or func() any; functions are only called when the operation selects them.
type Obj map[string]any

// rootFunc resolves one top-level field of an operation.
type rootFunc func(x *exec) any

// exec carries one GraphQL request through its resolvers. Resolvers report
// failures with fail; the first one aborts the operation.
type exec struct {
	ctx     context.Context
	s       *Service
	op      string
	req     *Request
	args    map[string]any
	viewer  *store.User
	device  string
	err     error
	state   map[string]map[string]any
	unknown []string
	emitted int // objects emitted by a text query

	relay    bool // answering a React Native app
	listed   []store.App
	reviewed map[string][]store.Record
}

// maxDepth bounds recursion through cyclic objects (user -> party -> user).
const maxDepth = 14

func (x *exec) fail(err error) {
	if x.err == nil && err != nil {
		x.err = err
	}
}

// ok records err and reports whether the caller may continue. A missing
// object is not a failure: GraphQL answers it with null.
func (x *exec) ok(err error) bool {
	var pg *pgconn.PgError
	if errors.Is(err, store.ErrNotFound) || (errors.As(err, &pg) && pg.Code == "22P02") { // 22P02: id is not a UUID
		return false
	}
	x.fail(err)
	return err == nil && x.err == nil
}

// scalar renders any JSON scalar as text; objects and lists give "".
func scalar(v any) string {
	switch t := v.(type) {
	case nil, map[string]any, []any:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// raw values bypass projection: they are sent whole even when the recovered
// selection for that field is incomplete.
type raw = map[string]any

// flattenArgs merges input/data/params/request wrappers into one namespace;
// top-level variables win.
func flattenArgs(vars map[string]any) map[string]any {
	out := map[string]any{}
	for _, w := range []string{"input", "data", "params", "request", "input_data", "privacy"} {
		if m, ok := vars[w].(map[string]any); ok {
			for k, v := range m {
				out[k] = v
			}
			for _, w2 := range []string{"data", "params", "input", "privacy"} {
				if m2, ok := m[w2].(map[string]any); ok {
					for k, v := range m2 {
						if _, dup := out[k]; !dup {
							out[k] = v
						}
					}
				}
			}
		}
	}
	for k, v := range vars {
		out[k] = v
	}
	return out
}

func (x *exec) str(keys ...string) string {
	for _, k := range keys {
		switch v := x.args[k].(type) {
		case nil, map[string]any, []any:
		default:
			if s := scalar(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func (x *exec) strs(keys ...string) []string { return objStrings2(x.args, keys...) }

func objStrings2(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case nil, map[string]any:
		case []any:
			out := make([]string, 0, len(v))
			for _, e := range v {
				if s := scalar(e); s != "" {
					out = append(out, s)
				}
			}
			return out
		default:
			if s := scalar(v); s != "" {
				return []string{s}
			}
		}
	}
	return nil
}

func (x *exec) boolean(def bool, keys ...string) bool {
	for _, k := range keys {
		if v, ok := x.args[k]; ok && v != nil {
			if b, err := strconv.ParseBool(strings.ToLower(scalar(v))); err == nil {
				return b
			}
		}
	}
	return def
}

func (x *exec) integer(def int, keys ...string) int {
	if s := x.str(keys...); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(f)
		}
	}
	return def
}

// user returns the authenticated viewer or fails the operation.
func (x *exec) user() *store.User {
	if x.viewer == nil {
		x.fail(auth.ErrUnauthorized)
		return nil
	}
	return x.viewer
}

func (s *Service) newExec(ctx context.Context, name string, req *Request) *exec {
	x := &exec{ctx: ctx, s: s, op: name, req: req, args: flattenArgs(req.Variables), viewer: UserFrom(ctx), state: map[string]map[string]any{}}
	if p := PrincipalFrom(ctx); p != nil {
		x.device = p.DeviceID
	}
	return x
}

func (s *Service) runCatalog(ctx context.Context, name string, op catalogOp, req *Request) (any, error) {
	x := s.newExec(ctx, name, req)
	out := map[string]any{}
	for field, sel := range op.Shape {
		fn, ok := roots[field]
		if !ok {
			x.unknown = append(x.unknown, field)
			continue
		}
		v := x.resolve(fn(x), sel, 0)
		if x.err != nil {
			return nil, x.err
		}
		out[field] = v
	}
	if len(x.unknown) > 0 && s.Log != nil {
		s.Log.Debug("graphql fields without a resolver", "operation", name, "fields", x.unknown)
	}
	return out, nil
}

func (x *exec) resolve(v any, sel any, depth int) any {
	if f, ok := v.(func() any); ok {
		if x.err != nil {
			return nil
		}
		v = f()
	}
	sub, wantList := subShape(sel)
	switch t := v.(type) {
	case nil:
		if wantList {
			return []any{}
		}
		return nil
	case Obj:
		if t == nil {
			return nil
		}
		if depth == 0 && len(sub) == 0 {
			sub = shallow(t)
		}
		p := x.project(t, sub, depth+1)
		if wantList {
			return []any{p}
		}
		return p
	case []Obj:
		_, wantObj := sel.(map[string]any)
		if wantObj && len(sub) > 0 {
			// The caller reads a single object where the graph has a list.
			if len(t) == 0 {
				return nil
			}
			return x.project(t[0], sub, depth+1)
		}
		out := make([]any, 0, len(t))
		for _, o := range t {
			out = append(out, x.project(o, sub, depth+1))
		}
		return out
	}
	return v
}

// shallow selects the direct children of a result whose fields could not be
// recovered, so the caller at least gets the changed object and its scalars.
func shallow(o Obj) shape {
	s := shape{}
	for k, v := range o {
		switch v.(type) {
		case Obj, []Obj, func() any:
			if k != "viewer" && k != "user" {
				s[k] = map[string]any{}
			}
		}
	}
	return s
}

// project emits every scalar of the object plus the selected nested fields.
// Selected fields the object does not define are omitted, which the clients'
// JSON models read as null.
func (x *exec) project(o Obj, sel shape, depth int) map[string]any {
	out := map[string]any{}
	for k, v := range o {
		switch v.(type) {
		case Obj, []Obj, func() any:
		default:
			out[k] = v
		}
	}
	if depth > maxDepth {
		return out
	}
	for k, s := range sel {
		v, ok := o[k]
		if !ok {
			if _, list := s.([]any); list {
				out[k] = []any{}
			}
			continue
		}
		out[k] = x.resolve(v, s, depth)
	}
	return out
}

// ---------- connections ----------

func pageInfo(end string, next bool) Obj {
	return Obj{"end_cursor": end, "has_next_page": next, "has_previous_page": false, "start_cursor": ""}
}

// conn wraps nodes in the edges/nodes/page_info form used by every list.
func conn(nodes []Obj) Obj {
	edges := make([]Obj, 0, len(nodes))
	for _, n := range nodes {
		edges = append(edges, Obj{"node": n, "edges_node": n, "cursor": ""})
	}
	return Obj{"count": len(nodes), "is_empty": len(nodes) == 0, "edges": edges, "nodes": nodes, "page_info": pageInfo("", false)}
}

const maxPage = 200

// page is conn with first/after applied; cursors are opaque offsets.
func (x *exec) page(nodes []Obj) Obj {
	total := len(nodes)
	off := 0
	if c := x.str("after", "cursor", "cursorID"); c != "" {
		if b, err := base64.RawURLEncoding.DecodeString(c); err == nil {
			if n, err := strconv.Atoi(strings.TrimPrefix(string(b), "o:")); err == nil && n > 0 {
				off = min(n, total)
			}
		}
	}
	size := x.integer(50, "first", "count", "countPerPage", "pageSize", "limit")
	if size <= 0 || size > maxPage {
		size = maxPage
	}
	end := min(off+size, total)
	c := conn(nodes[off:end])
	c["count"] = total
	cur := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("o:%d", end)))
	c["page_info"] = pageInfo(cur, end < total)
	for i, e := range c["edges"].([]Obj) {
		e["cursor"] = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("o:%d", off+i+1)))
		e["end_cursor"], e["has_next_page"] = cur, end < total
	}
	return c
}

func image(uri string) any {
	if uri == "" {
		return nil
	}
	return Obj{"uri": uri, "url": uri, "image_uri": uri, "width": 512, "height": 512}
}

func text(s string) Obj { return Obj{"text": s} }

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (s *Service) link(path string, q url.Values) string {
	u := s.PublicBaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}
