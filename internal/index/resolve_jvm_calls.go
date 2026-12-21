package index

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// Java calls through a variable with a declared type (`repo.all()`). The
// extractor records the declared type's name (parse.PropTypedCalls); here
// it is resolved like any Java type use (pickJVMType), so two types of the
// same name in different packages stay apart. Methods may be declared in
// Kotlin; the callers are Java only.

// typedCall is one PropTypedCalls entry: the receiver's type name, or
// "$field" for a possibly inherited field, and the argument types.
type typedCall struct {
	recv string
	args []string
}

// parseTypedCalls reads "callee=Type(a;b)" entries by callee.
func parseTypedCalls(raw string) map[string][]typedCall {
	if raw == "" {
		return nil
	}
	out := map[string][]typedCall{}
	for _, e := range strings.Split(raw, ",") {
		callee, rest, ok := strings.Cut(e, "=")
		i := strings.IndexByte(rest, '(')
		if !ok || i <= 0 || !strings.HasSuffix(rest, ")") {
			continue
		}
		c := typedCall{recv: rest[:i]}
		if inner := rest[i+1 : len(rest)-1]; inner != "" {
			c.args = strings.Split(inner, ";")
		}
		out[callee] = append(out[callee], c)
	}
	return out
}

type jvmCallResolver struct {
	types      map[string][]graph.Node
	defsByName map[string][]graph.Node
	imports    map[string][]string
	pkgs       map[string]string

	// byKey holds the types by path#Name, the form a method's ID names its
	// type in, and methods each type's methods by type key and name. supers
	// and subs link types that inherit each other directly. All are built
	// on first use.
	byKey        map[string]graph.Node
	methods      map[jvmMember][]graph.Node
	supers, subs map[string][]string
}

// jvmMember names the methods called name on the type with key owner.
type jvmMember struct{ owner, name string }

func newJVMCallResolver(types, defsByName map[string][]graph.Node, imports map[string][]string, pkgs map[string]string) *jvmCallResolver {
	return &jvmCallResolver{types: types, defsByName: defsByName, imports: imports, pkgs: pkgs}
}

func jvmTypeKey(t graph.Node) string { return t.Path + "#" + t.Name }

// jvmOwnerKey is the key of the type that declares method m, or "".
func jvmOwnerKey(m graph.Node) string {
	if recv := methodReceiver(m); recv != "" && languageFamily(m.Path) == "jvm" {
		return m.Path + "#" + recv
	}
	return ""
}

func (r *jvmCallResolver) pick(user graph.Node, name string) (graph.Node, bool) {
	return pickJVMType(user, name, r.types, constScope{imports: r.imports[user.Path], jvmPkgs: r.pkgs})
}

func (r *jvmCallResolver) link() {
	if r.byKey != nil {
		return
	}
	r.byKey, r.supers, r.subs = map[string]graph.Node{}, map[string][]string{}, map[string][]string{}
	for _, ts := range r.types {
		for _, t := range ts {
			r.byKey[jvmTypeKey(t)] = t
		}
	}
	r.methods = map[jvmMember][]graph.Node{}
	for name, defs := range r.defsByName {
		for _, m := range defs {
			if owner := jvmOwnerKey(m); owner != "" {
				k := jvmMember{owner, name}
				r.methods[k] = append(r.methods[k], m)
			}
		}
	}
	for key, t := range r.byKey {
		for _, name := range strings.Split(t.Props[parse.PropSupertypes], ",") {
			s, ok := r.pick(t, name)
			if sk := jvmTypeKey(s); ok && sk != key && !containsString(r.supers[key], sk) {
				r.supers[key] = append(r.supers[key], sk)
				r.subs[sk] = append(r.subs[sk], key)
			}
		}
	}
	for _, subs := range r.subs {
		sort.Strings(subs)
	}
}

// levels returns key, then its supertypes level by level, nearest first.
func (r *jvmCallResolver) levels(key string) [][]string {
	h := typeHierarchy{supers: r.supers}
	return append([][]string{{key}}, h.ancestors(key)...)
}

// resolve returns the methods call c may name and the key of the receiver's
// type: one method, or several overloads that fit equally well. The method
// is declared on the receiver's type or on its nearest supertype that
// declares one the arguments fit. ok is false when the type is not in the
// repo or declares no such method (a method inherited from a library type).
func (r *jvmCallResolver) resolve(caller graph.Node, callee string, c typedCall) (matches []graph.Node, recvType string, ok bool) {
	r.link()
	var t graph.Node
	if name := strings.TrimPrefix(c.recv, "$"); name != c.recv {
		t, ok = r.inheritedFieldType(caller, name)
	} else {
		t, ok = r.pick(caller, c.recv)
	}
	if !ok {
		return nil, "", false
	}
	recvType = jvmTypeKey(t)
	_, member := splitCalleeQualifier(callee)
	for _, level := range r.levels(recvType) {
		var cands []graph.Node
		for _, key := range level {
			cands = append(cands, r.methods[jvmMember{key, member}]...)
		}
		if m := jvmOverloads(cands, c.args); len(m) > 0 {
			return m, recvType, true
		}
	}
	return nil, "", false
}

// inheritedFieldType finds the type of a field the caller's type inherits,
// resolved from the file that declares the field.
func (r *jvmCallResolver) inheritedFieldType(caller graph.Node, name string) (graph.Node, bool) {
	own := jvmOwnerKey(caller)
	if own == "" {
		return graph.Node{}, false
	}
	for _, level := range r.levels(own)[1:] {
		var decl []graph.Node
		var typ string
		for _, key := range level {
			fields := map[string][]string{}
			addVarTypes(fields, r.byKey[key].Props[parse.PropVarTypes])
			if ts := fields[name]; len(ts) > 0 {
				decl, typ = append(decl, r.byKey[key]), ts[0]
				if len(ts) > 1 {
					return graph.Node{}, false
				}
			}
		}
		if len(decl) == 1 && typ != "?" {
			return r.pick(decl[0], typ)
		}
		if len(decl) > 0 {
			return graph.Node{}, false
		}
	}
	return graph.Node{}, false
}

// dispatch returns the methods that override or implement target on the
// types below recvType: a Java instance method is overridable unless it is
// final, private or static. A type's member is the method with target's
// parameter list, or the only one of its name and parameter count (a
// generic interface implemented with a concrete type). As for C#
// (dispatchTargets), test files count only for callers in test files, and
// above maxDispatchTargets none is linked.
func (r *jvmCallResolver) dispatch(caller, target graph.Node, recvType string) []graph.NodeID {
	fixed := func(m graph.Node) bool {
		return hasModifier(m, "private") || hasModifier(m, "static")
	}
	if fixed(target) || hasModifier(target, "final") {
		return nil
	}
	sig := jvmParams(target)
	callerIsTest := parse.IsTestPath(caller.Path)
	var out []graph.NodeID
	for _, key := range (&typeHierarchy{subs: r.subs}).descendants(recvType) {
		var named, exact []graph.NodeID
		for _, m := range r.methods[jvmMember{key, target.Name}] {
			params := jvmParams(m)
			if m.ID == target.ID || fixed(m) || len(params) != len(sig) || !callerIsTest && parse.IsTestPath(m.Path) {
				continue
			}
			named = append(named, m.ID)
			if strings.Join(params, ",") == strings.Join(sig, ",") {
				exact = append(exact, m.ID)
			}
		}
		if len(exact) > 0 {
			out = append(out, exact...)
		} else if len(named) == 1 {
			out = append(out, named...)
		}
	}
	if len(out) > maxDispatchTargets {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// jvmParams returns m's parameter types without type arguments or
// qualifiers. A Java varargs parameter keeps its "...".
func jvmParams(m graph.Node) []string {
	params := splitParams(methodSig(m))
	for i, p := range params {
		if j := strings.IndexByte(p, '<'); j >= 0 {
			if k := strings.LastIndexByte(p, '>'); k > j {
				p = p[:j] + p[k+1:]
			}
		}
		base := strings.TrimSuffix(p, "...")
		params[i] = base[strings.LastIndexByte(base, '.')+1:] + p[len(base):]
	}
	return params
}

// jvmOverloads returns the candidates a call with args can name: those that
// take that many arguments and no argument type rules out, a varargs method
// only when no other fits. Among several, the one with the most parameters
// of exactly the argument's type; all of them when that is a tie.
func jvmOverloads(cands []graph.Node, args []string) []graph.Node {
	var best []graph.Node
	bestExact, bestVar := -1, true
	for _, m := range cands {
		params := jvmParams(m)
		variadic := len(params) > 0 && strings.HasSuffix(params[len(params)-1], "...")
		if !variadic && len(args) != len(params) || variadic && len(args) < len(params)-1 {
			continue
		}
		exact, fits := 0, true
		for i, a := range args {
			p := params[min(i, len(params)-1)]
			if strings.HasSuffix(p, "...") {
				if p = strings.TrimSuffix(p, "..."); a == "null" {
					continue // a null array
				}
			}
			a = a[strings.LastIndexByte(a, '.')+1:]
			if a == p {
				exact++
			} else if !jvmArgFits(a, p, m) {
				fits = false
				break
			}
		}
		if !fits || variadic && !bestVar {
			continue
		}
		switch {
		case !variadic && bestVar, exact > bestExact:
			best, bestExact, bestVar = []graph.Node{m}, exact, variadic
		case exact == bestExact:
			best = append(best, m)
		}
	}
	return best
}

var javaNumericTo = map[string]string{
	"byte":  "short int long float double",
	"short": "int long float double",
	"char":  "int long float double",
	"int":   "long float double",
	"long":  "float double",
	"float": "double",
}

// jvmArgFits reports false only when no Java conversion takes an argument
// of type a (not p itself) to a Java parameter of type p.
func jvmArgFits(a, p string, m graph.Node) bool {
	if a == "?" || !strings.EqualFold(filepath.Ext(m.Path), ".java") {
		return true
	}
	prim := func(t string) bool { return t == "double" || t == "boolean" || javaNumericTo[t] != "" }
	switch {
	case a == "null":
		return !prim(p)
	case p == "String":
		return false // String is final: only a String fits
	case prim(a) && prim(p):
		return containsString(strings.Fields(javaNumericTo[a]), p)
	case a == "String":
		return !prim(p) && !strings.HasSuffix(p, "[]")
	}
	return true
}
