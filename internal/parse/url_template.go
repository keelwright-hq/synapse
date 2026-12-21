package parse

import (
	"strconv"
	"strings"
)

// A URL template is a string this file can evaluate only in part, written
// for the index to finish. It is literal text with markers:
//
//	§Routes.ItemsBase§     a constant (ConstMarker)
//	⟦Items¦{}¦5⟧           a call to a helper method, with its arguments,
//	                       each a template (⟦Routes.Items¦{}⟧ when the call
//	                       names a static class)
//	⟦0⟧                    the helper's own parameter 0
//	{} or {A;B}            a runtime value, with the tokens that name it
//
// For example `$"{Base(t)}/items"` is ⟦Base¦⟦0⟧⟧/items inside a helper
// whose first parameter is t.
const (
	helperOpen  = "⟦"
	helperClose = "⟧"
	helperSep   = "¦"

	templateMarks = ConstMarker + helperOpen + helperClose + helperSep
)

// maxURLHelperDepth bounds a chain of helpers calling helpers, and
// maxURLHelperCalls the helpers evaluated for one URL.
const (
	maxURLHelperDepth = 5
	maxURLHelperCalls = 64
	maxURLTemplate    = 512
)

// URLHelper is a method that returns a string built from its parameters:
// its PropURLHelper template and the scope its own names resolve in.
type URLHelper struct {
	Template string
	Scope    URLScope
}

// URLScope resolves the names in a URL template, as seen from the method
// that contains it. Either func may be nil.
type URLScope struct {
	// Const is a constant's value, and false when it is not known.
	Const func(ref string) (string, bool)
	// Helpers are the methods a call to name with args arguments may reach.
	// It is empty when any of them is not a URL helper.
	Helpers func(name string, args int) []URLHelper
}

// urlValue is an evaluated template: a leading runtime part (base, named by
// tokens), then text, where later runtime parts are {}.
type urlValue struct {
	base   bool
	tokens []string
	text   string
}

func (v urlValue) equal(o urlValue) bool {
	return v.base == o.base && v.text == o.text && strings.Join(cleanTokens(v.tokens), ";") == strings.Join(cleanTokens(o.tokens), ";")
}

// HasHelperCall reports a URL template with a call to a helper method.
func HasHelperCall(tmpl string) bool { return strings.Contains(tmpl, helperOpen) }

// hasHelperCall reports a value with a call the index may evaluate.
func (v strVal) hasHelperCall() bool {
	for _, p := range v {
		if p.call != "" {
			return true
		}
	}
	return false
}

func (v strVal) hasConst() bool {
	for _, p := range v {
		if p.cnst != "" {
			return true
		}
	}
	return false
}

// literals is v's literal text, without its runtime parts.
func (v strVal) literals() string {
	var sb strings.Builder
	for _, p := range v {
		if !p.dyn {
			sb.WriteString(p.lit)
		}
	}
	return sb.String()
}

// template writes v as a URL template. With params, the enclosing method's
// parameters are written as ⟦i⟧ (a helper's own template), else as {}.
// ok is false when literal text holds a marker or the result is too long.
func (v strVal) template(params bool) (string, bool) {
	var sb strings.Builder
	for _, p := range v {
		switch {
		case p.call != "":
			sb.WriteString(helperOpen + p.call)
			for _, a := range p.args {
				t, ok := a.template(params)
				if !ok {
					return "", false
				}
				sb.WriteString(helperSep + t)
			}
			sb.WriteString(helperClose)
		case p.cnst != "":
			sb.WriteString(ConstMarker + p.cnst + ConstMarker)
		case p.dyn && p.param >= 0 && params:
			sb.WriteString(helperOpen + strconv.Itoa(p.param) + helperClose)
		case p.dyn:
			sb.WriteString("{" + JoinTokens(cleanTokens(p.tokens)) + "}")
		default:
			if strings.ContainsAny(p.lit, templateMarks) {
				return "", false
			}
			sb.WriteString(p.lit)
		}
	}
	return sb.String(), sb.Len() <= maxURLTemplate
}

// FillURLTemplate evaluates a client call's URL template and reads it as
// base tokens and a path tail. base reports that the call has runtime parts
// before the template. ok is false when nothing in it could be evaluated or
// the result is not a path; the call then keeps the URL read without it.
//
// A constant's value must be a path ('/api/v1' or 'api/v1'). A template with
// no helper call needs every constant; next to a helper call, an unknown
// constant or helper is a runtime value, as it is in the call's own record.
func FillURLTemplate(tmpl string, base bool, scope URLScope) (tokens []string, tail string, ok bool) {
	e := urlEval{strict: !HasHelperCall(tmpl)}
	v, ok := e.eval(tmpl, base, scope, nil, 0)
	if !ok || !e.filled || e.over {
		return nil, "", false
	}
	out := v.text
	if strings.Contains(out, "://") || strings.HasPrefix(out, "//") {
		return nil, "", false
	}
	if i := strings.IndexAny(out, "?#"); i >= 0 {
		out = out[:i]
	}
	if out == "" {
		return nil, "", false
	}
	if !strings.HasPrefix(out, "/") {
		out = "/" + out
	}
	out = NormalizeHTTPPath(out)
	if !hasLiteralSegment(out) {
		return nil, "", false
	}
	return cleanTokens(v.tokens), out, true
}

type urlEval struct {
	// strict fails on an unknown constant instead of reading it as a
	// runtime value.
	strict bool
	// filled is set once a constant or helper was evaluated.
	filled bool
	calls  int
	// over is set when a bound was hit (a helper that calls itself).
	over bool
}

// eval evaluates tmpl in scope; args are the values of the enclosing
// helper's parameters. It fails when the base can't be told from the path:
// a parameter or an unnamed value right after a runtime base.
func (e *urlEval) eval(tmpl string, base bool, scope URLScope, args []urlValue, depth int) (urlValue, bool) {
	out := urlValue{base: base}
	paramBase := false
	add := func(v urlValue, unsure bool) bool {
		switch {
		case !v.base:
		case out.text != "":
			out.text += "{}"
		case out.base && (unsure || paramBase):
			return false
		default:
			out.base, paramBase = true, unsure
			out.tokens = append(out.tokens, v.tokens...)
		}
		out.text += v.text
		return true
	}
	for tmpl != "" {
		i := strings.IndexAny(tmpl, ConstMarker+helperOpen+"{")
		if i < 0 {
			i = len(tmpl)
		}
		if i > 0 {
			out.text += tmpl[:i]
			tmpl = tmpl[i:]
			continue
		}
		switch {
		case strings.HasPrefix(tmpl, ConstMarker):
			ref, rest, found := strings.Cut(tmpl[len(ConstMarker):], ConstMarker)
			if !found {
				return urlValue{}, false
			}
			tmpl = rest
			v, known := "", false
			if scope.Const != nil {
				v, known = scope.Const(ref)
			}
			if !known || !isPathConst(v) {
				if e.strict {
					return urlValue{}, false
				}
				if !add(urlValue{base: true, tokens: []string{lastDotted(ref)}}, false) {
					return urlValue{}, false
				}
				continue
			}
			e.filled = true
			out.text += v
		case strings.HasPrefix(tmpl, helperOpen):
			body, rest, found := cutHelper(tmpl)
			if !found {
				return urlValue{}, false
			}
			tmpl = rest
			parts := splitHelper(body)
			if n, isParam := paramIndex(parts[0]); isParam {
				if n >= len(args) || !add(args[n], true) {
					return urlValue{}, false // an optional parameter the call leaves out
				}
				continue
			}
			if !add(e.call(parts[0], parts[1:], scope, args, depth), false) {
				return urlValue{}, false
			}
		default: // {tokens}
			toks, rest, found := strings.Cut(tmpl[1:], "}")
			if !found {
				out.text += tmpl[:1]
				tmpl = tmpl[1:]
				continue
			}
			tmpl = rest
			if !add(urlValue{base: true, tokens: SplitTokens(toks)}, toks == "") {
				return urlValue{}, false
			}
		}
	}
	return out, true
}

// call evaluates a helper call. Every method it may reach must give the same
// value; otherwise it is a runtime value named by the helper.
func (e *urlEval) call(name string, argTmpls []string, scope URLScope, args []urlValue, depth int) urlValue {
	short := lastDotted(name)
	unknown := urlValue{base: true, tokens: []string{short}}
	if scope.Helpers == nil {
		return unknown
	}
	if depth >= maxURLHelperDepth {
		e.over = true
		return unknown
	}
	vals := make([]urlValue, len(argTmpls))
	for i, t := range argTmpls {
		v, ok := e.eval(t, false, scope, args, depth)
		if !ok {
			v = urlValue{base: true}
		}
		vals[i] = v
	}
	var got urlValue
	for i, h := range scope.Helpers(name, len(argTmpls)) {
		if e.calls++; e.calls > maxURLHelperCalls {
			e.over = true
			return unknown
		}
		v, ok := e.eval(h.Template, false, h.Scope, vals, depth+1)
		if !ok || i > 0 && !v.equal(got) {
			return unknown
		}
		got = v
	}
	if !got.base && got.text == "" {
		return unknown
	}
	if got.text != "" {
		e.filled = true
	}
	if got.base {
		// The helper's name stands for the env vars it reads.
		got.tokens = append([]string{short}, got.tokens...)
	}
	return got
}

// isPathConst reports a constant value that can be part of a path.
func isPathConst(v string) bool {
	return v != "" && !strings.Contains(v, "://") && !strings.HasPrefix(v, "//") && !strings.ContainsAny(v, " \t?#")
}

// cutHelper splits a template that starts with ⟦ at the matching ⟧.
func cutHelper(s string) (body, rest string, ok bool) {
	depth := 0
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], helperOpen):
			depth++
			i += len(helperOpen)
		case strings.HasPrefix(s[i:], helperClose):
			depth--
			if depth == 0 {
				return s[len(helperOpen):i], s[i+len(helperClose):], true
			}
			i += len(helperClose)
		default:
			i++
		}
	}
	return "", "", false
}

// splitHelper splits a call's body into its name and arguments.
func splitHelper(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], helperOpen):
			depth++
			i += len(helperOpen)
		case strings.HasPrefix(s[i:], helperClose):
			depth--
			i += len(helperClose)
		case depth == 0 && strings.HasPrefix(s[i:], helperSep):
			out = append(out, s[start:i])
			i += len(helperSep)
			start = i
		default:
			i++
		}
	}
	return append(out, s[start:])
}

// paramIndex reads ⟦0⟧'s body. A method name never starts with a digit.
func paramIndex(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}
