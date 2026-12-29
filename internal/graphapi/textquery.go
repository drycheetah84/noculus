package graphapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Besides persisted doc ids, some system apps still send the query itself:
//
//	q=      Meta's legacy syntax: viewer() { user { friends.first(5) { nodes } } },
//	        Mutation X : Y { root(<input>) { ... } } with query_params={"input":{..}}
//	doc=    standard GraphQL with variables={...}
//	fields= Graph API field lists: id,leaderboard{id,api_name},end_date.date_format(U)
//
// One parser covers the three. Unlike persisted operations the full selection
// is known, so the reply contains exactly the selected fields.

type selection struct {
	name, alias string
	args        map[string]any
	subs        []selection
}

type textDoc struct {
	name string
	sels []selection
}

const (
	maxQueryText  = 64 << 10
	maxSelections = 3000
	maxNodes      = 20000 // objects in one reply; stops nested-list explosions
)

var errQueryTooLarge = errors.New("query is too large")

type parser struct {
	src   string
	pos   int
	tok   string // "" at end of input
	kind  byte   // 'i'dent, 'n'umber, 's'tring, 'p'unctuation, 0 end
	vars  map[string]any
	frags map[string][]selection
	count int
}

func (p *parser) next() error {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '#' {
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
		} else if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			p.pos++
		} else {
			break
		}
	}
	if p.pos >= len(p.src) {
		p.tok, p.kind = "", 0
		return nil
	}
	start := p.pos
	r, n := utf8.DecodeRuneInString(p.src[p.pos:])
	switch {
	case r == '"':
		if strings.HasPrefix(p.src[p.pos:], `"""`) {
			end := strings.Index(p.src[p.pos+3:], `"""`)
			if end < 0 {
				return errors.New("unterminated string")
			}
			p.tok, p.kind = strings.TrimSpace(p.src[p.pos+3:p.pos+3+end]), 's'
			p.pos += end + 6
			return nil
		}
		i := p.pos + 1
		for i < len(p.src) && p.src[i] != '"' {
			if p.src[i] == '\\' {
				i++
			}
			i++
		}
		if i >= len(p.src) {
			return errors.New("unterminated string")
		}
		if err := json.Unmarshal([]byte(p.src[start:i+1]), &p.tok); err != nil {
			return errors.New("invalid string literal")
		}
		p.pos, p.kind = i+1, 's'
	case unicode.IsLetter(r) || r == '_':
		for p.pos < len(p.src) {
			r, n := utf8.DecodeRuneInString(p.src[p.pos:])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				break
			}
			p.pos += n
		}
		p.tok, p.kind = p.src[start:p.pos], 'i'
	case r >= '0' && r <= '9' || r == '-':
		p.pos++
		for p.pos < len(p.src) && strings.IndexByte("0123456789.eE+-", p.src[p.pos]) >= 0 {
			p.pos++
		}
		p.tok, p.kind = p.src[start:p.pos], 'n'
	default:
		if strings.HasPrefix(p.src[p.pos:], "...") {
			n = 3
		}
		p.pos += n
		p.tok, p.kind = p.src[start:p.pos], 'p'
	}
	return nil
}

func (p *parser) is(punct string) bool { return p.kind == 'p' && p.tok == punct }

func (p *parser) accept(punct string) (bool, error) {
	if !p.is(punct) {
		return false, nil
	}
	return true, p.next()
}

func (p *parser) expect(punct string) error {
	if ok, err := p.accept(punct); ok || err != nil {
		return err
	}
	return fmt.Errorf("expected %q near %q", punct, p.tok)
}

func (p *parser) ident() (string, error) {
	if p.kind != 'i' {
		return "", fmt.Errorf("expected a name near %q", p.tok)
	}
	s := p.tok
	return s, p.next()
}

// parseText parses a q= or doc= document.
func parseText(src string, vars map[string]any) (*textDoc, error) {
	if len(src) > maxQueryText {
		return nil, errQueryTooLarge
	}
	p := &parser{src: src, vars: map[string]any{}, frags: map[string][]selection{}}
	for k, v := range vars {
		p.vars[k] = v
	}
	// Fragments may be used before they are defined: collect them first.
	if strings.Contains(src, "fragment ") {
		f := &parser{src: src, vars: p.vars, frags: p.frags}
		if _, err := f.document(); err != nil {
			return nil, err
		}
	}
	return p.document()
}

// parseFields parses a Graph API fields= list.
func parseFields(src string) ([]selection, error) {
	if len(src) > maxQueryText {
		return nil, errQueryTooLarge
	}
	p := &parser{src: src, vars: map[string]any{}, frags: map[string][]selection{}}
	if err := p.next(); err != nil {
		return nil, err
	}
	sels, err := p.selections(0)
	if err == nil && p.kind != 0 {
		err = fmt.Errorf("unexpected %q", p.tok)
	}
	return sels, err
}

func (p *parser) document() (*textDoc, error) {
	d := &textDoc{}
	if err := p.next(); err != nil {
		return nil, err
	}
	for p.kind != 0 {
		word := strings.ToLower(p.tok)
		switch {
		case p.is("{"):
			if err := p.body(d); err != nil {
				return nil, err
			}
		case p.kind == 'i' && word == "fragment":
			if err := p.next(); err != nil {
				return nil, err
			}
			name, err := p.ident()
			if err != nil {
				return nil, err
			}
			for !p.is("{") { // on Type @directives
				if p.kind == 0 {
					return nil, errors.New("unterminated fragment")
				}
				if err := p.next(); err != nil {
					return nil, err
				}
			}
			var fd textDoc
			if err := p.body(&fd); err != nil {
				return nil, err
			}
			p.frags[name] = fd.sels
		case p.kind == 'i' && (word == "query" || word == "mutation" || word == "subscription"):
			if err := p.next(); err != nil {
				return nil, err
			}
			if p.kind == 'i' {
				d.name = p.tok
				if err := p.next(); err != nil {
					return nil, err
				}
			}
			if ok, err := p.accept(":"); err != nil {
				return nil, err
			} else if ok { // legacy "Mutation X : Y"
				if _, err := p.ident(); err != nil {
					return nil, err
				}
			}
			if err := p.definitions(); err != nil {
				return nil, err
			}
			if err := p.body(d); err != nil {
				return nil, err
			}
		default: // legacy: root(args) { ... }
			sels, err := p.selections(0)
			if err != nil {
				return nil, err
			}
			if len(sels) == 0 {
				return nil, fmt.Errorf("unexpected %q", p.tok)
			}
			d.sels = append(d.sels, sels...)
			if p.kind != 0 {
				return nil, fmt.Errorf("unexpected %q", p.tok)
			}
		}
	}
	return d, nil
}

// definitions reads ($name: Type = default, ...); only defaults matter.
func (p *parser) definitions() error {
	ok, err := p.accept("(")
	if err != nil || !ok {
		return err
	}
	for !p.is(")") {
		if p.kind == 0 {
			return errors.New("unterminated variable list")
		}
		if err := p.expect("$"); err != nil {
			return err
		}
		name, err := p.ident()
		if err != nil {
			return err
		}
		if err := p.expect(":"); err != nil {
			return err
		}
		for p.is("[") || p.is("]") || p.is("!") || p.kind == 'i' {
			if err := p.next(); err != nil {
				return err
			}
		}
		if ok, err := p.accept("="); err != nil {
			return err
		} else if ok {
			v, err := p.value(0)
			if err != nil {
				return err
			}
			if _, set := p.vars[name]; !set {
				p.vars[name] = v
			}
		}
	}
	return p.next()
}

func (p *parser) body(d *textDoc) error {
	if err := p.expect("{"); err != nil {
		return err
	}
	sels, err := p.selections(1)
	if err != nil {
		return err
	}
	d.sels = append(d.sels, sels...)
	return p.expect("}")
}

func (p *parser) selections(depth int) ([]selection, error) {
	if depth > maxDepth*2 {
		return nil, errors.New("query is nested too deeply")
	}
	var out []selection
	for p.kind != 0 && !p.is("}") {
		if ok, err := p.accept("..."); err != nil {
			return nil, err
		} else if ok {
			if p.kind == 'i' && p.tok != "on" {
				out = append(out, p.frags[p.tok]...)
				if p.count += len(p.frags[p.tok]); p.count > maxSelections {
					return nil, errQueryTooLarge
				}
				if err := p.next(); err != nil {
					return nil, err
				}
				continue
			}
			// Inline fragment: unknown type names simply yield null fields.
			for !p.is("{") {
				if p.kind == 0 {
					return nil, errors.New("unterminated fragment")
				}
				if err := p.next(); err != nil {
					return nil, err
				}
			}
			if err := p.next(); err != nil {
				return nil, err
			}
			subs, err := p.selections(depth + 1)
			if err != nil {
				return nil, err
			}
			if err := p.expect("}"); err != nil {
				return nil, err
			}
			out = append(out, subs...)
			continue
		}
		s, err := p.field(depth)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func (p *parser) field(depth int) (s selection, err error) {
	if p.count++; p.count > maxSelections {
		return s, errQueryTooLarge
	}
	if s.name, err = p.ident(); err != nil {
		return s, err
	}
	if ok, err := p.accept(":"); err != nil {
		return s, err
	} else if ok { // alias: name
		s.alias = s.name
		if s.name, err = p.ident(); err != nil {
			return s, err
		}
	}
	s.args = map[string]any{}
	if err := p.arguments(s.args, ""); err != nil {
		return s, err
	}
	for {
		if ok, err := p.accept("."); err != nil {
			return s, err
		} else if ok { // legacy .call(args)
			call, err := p.ident()
			if err != nil {
				return s, err
			}
			s.args[call] = true
			if err := p.arguments(s.args, call); err != nil {
				return s, err
			}
			continue
		}
		if ok, err := p.accept("@"); err != nil {
			return s, err
		} else if ok { // directives do not change what this server returns
			if _, err := p.ident(); err != nil {
				return s, err
			}
			if err := p.arguments(map[string]any{}, "_"); err != nil {
				return s, err
			}
			continue
		}
		break
	}
	if p.kind == 'i' && p.tok == "as" {
		if err := p.next(); err != nil {
			return s, err
		}
		if s.alias, err = p.ident(); err != nil {
			return s, err
		}
	}
	if s.alias == "" {
		s.alias = s.name
	}
	if ok, err := p.accept("{"); err != nil || !ok {
		return s, err
	}
	if s.subs, err = p.selections(depth + 1); err != nil {
		return s, err
	}
	return s, p.expect("}")
}

// arguments reads (name: value, ...) or legacy positional values, which are
// stored under the name of the call they belong to.
func (p *parser) arguments(into map[string]any, call string) error {
	ok, err := p.accept("(")
	if err != nil || !ok {
		return err
	}
	var positional []any
	for !p.is(")") {
		if p.kind == 0 {
			return errors.New("unterminated argument list")
		}
		if p.kind == 'i' {
			name := p.tok
			if err := p.next(); err != nil {
				return err
			}
			if ok, err := p.accept(":"); err != nil {
				return err
			} else if ok {
				if into[name], err = p.value(0); err != nil {
					return err
				}
				continue
			}
			positional = append(positional, literal(name))
			continue
		}
		if p.is("<") { // legacy variable: merged when it is an object
			if err := p.next(); err != nil {
				return err
			}
			name, err := p.ident()
			if err != nil {
				return err
			}
			if err := p.expect(">"); err != nil {
				return err
			}
			into[name] = p.vars[name]
			if m, ok := p.vars[name].(map[string]any); ok {
				for k, v := range m {
					into[k] = v
				}
			}
			positional = append(positional, p.vars[name])
			continue
		}
		v, err := p.value(0)
		if err != nil {
			return err
		}
		positional = append(positional, v)
	}
	if call != "" && len(positional) == 1 {
		into[call] = positional[0]
	} else if call != "" && len(positional) > 1 {
		into[call] = positional
	} else if call == "" && len(positional) > 0 {
		into["_"] = positional
	}
	return p.next()
}

func literal(word string) any {
	switch word {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	return word
}

func (p *parser) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("value is nested too deeply")
	}
	switch {
	case p.kind == 's':
		s := p.tok
		return s, p.next()
	case p.kind == 'i':
		v := literal(p.tok)
		return v, p.next()
	case p.kind == 'n':
		if _, err := strconv.ParseFloat(p.tok, 64); err != nil {
			return nil, fmt.Errorf("invalid number %q", p.tok)
		}
		n := json.Number(p.tok)
		return n, p.next()
	case p.is("$"), p.is("<"):
		closing := p.is("<")
		if err := p.next(); err != nil {
			return nil, err
		}
		name, err := p.ident()
		if err != nil {
			return nil, err
		}
		if closing {
			if err := p.expect(">"); err != nil {
				return nil, err
			}
		}
		return p.vars[name], nil
	case p.is("["):
		if err := p.next(); err != nil {
			return nil, err
		}
		out := []any{}
		for !p.is("]") {
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, p.next()
	case p.is("{"):
		if err := p.next(); err != nil {
			return nil, err
		}
		out := map[string]any{}
		for !p.is("}") {
			k, err := p.ident()
			if err != nil {
				return nil, err
			}
			if err := p.expect(":"); err != nil {
				return nil, err
			}
			if out[k], err = p.value(depth + 1); err != nil {
				return nil, err
			}
		}
		return out, p.next()
	}
	return nil, fmt.Errorf("unexpected %q", p.tok)
}

// ---------- execution ----------

// withArgs runs f with the field's arguments in scope.
func (x *exec) withArgs(s selection, f func() any) any {
	if len(s.args) == 0 {
		return f()
	}
	old := x.args
	m := make(map[string]any, len(old)+len(s.args))
	for k, v := range old {
		m[k] = v
	}
	for k, v := range flattenArgs(s.args) {
		m[k] = v
	}
	x.args = m
	defer func() { x.args = old }()
	return f()
}

// pick returns exactly the selected fields. sparse leaves unknown fields out
// (Graph API) instead of answering null (GraphQL).
func (x *exec) pick(v any, subs []selection, sparse bool, depth int) any {
	if f, ok := v.(func() any); ok {
		if x.err != nil {
			return nil
		}
		v = f()
	}
	if depth > maxDepth {
		return nil
	}
	var o map[string]any
	switch t := v.(type) {
	case Obj:
		if t == nil {
			return nil
		}
		o = t
	case raw:
		if len(subs) == 0 || t == nil {
			return t
		}
		o = t
	case userData:
		return map[string]any{"data": x.pick([]Obj(t), subs, sparse, depth)}
	case []Obj:
		out := make([]any, 0, len(t))
		for _, e := range t {
			out = append(out, x.pick(e, subs, sparse, depth))
		}
		return out
	case []any:
		if len(subs) == 0 {
			return t
		}
		out := make([]any, 0, len(t))
		for _, e := range t {
			out = append(out, x.pick(e, subs, sparse, depth))
		}
		return out
	default:
		return v
	}
	if x.emitted++; x.emitted > maxNodes {
		x.fail(errQueryTooLarge)
		return nil
	}
	out := make(map[string]any, len(subs))
	if len(subs) == 0 { // no selection: the object's own scalars
		for k, v := range o {
			switch v.(type) {
			case Obj, []Obj, func() any:
			default:
				out[k] = v
			}
		}
		return out
	}
	for _, s := range subs {
		c, ok := o[s.name]
		if s.name == "client_mutation_id" && c == nil {
			c, ok = x.str(s.name), true
		}
		if !ok || c == nil {
			if !sparse {
				out[s.alias] = nil
			}
			continue
		}
		out[s.alias] = x.withArgs(s, func() any { return x.pick(c, s.subs, sparse, depth+1) })
	}
	return out
}

func (x *exec) runText(d *textDoc) map[string]any {
	out := map[string]any{}
	for _, s := range d.sels {
		fn, ok := roots[s.name]
		if !ok {
			x.unknown = append(x.unknown, s.name)
			out[s.alias] = nil
			continue
		}
		out[s.alias] = x.withArgs(s, func() any { return x.pick(fn(x), s.subs, false, 0) })
		if x.err != nil {
			return nil
		}
	}
	return out
}
