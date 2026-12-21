package parse

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
)

// PropNamespace holds the Clojure namespace (from the ns form) on a Clojure
// module and on each var it defines, so alias/name calls resolve by namespace.
// On a C# partial type it is the full namespace the part is declared in.
const PropNamespace = "ns"

// cljFile is the per-file state of the Clojure extractor.
type cljFile struct {
	b       *builder
	ns      string
	mid     graph.NodeID
	aliases map[string]string // alias -> namespace, from :as and :as-alias
	refers  map[string]string // referred name -> namespace, from :refer [..]
	nsSet   map[string]bool   // namespaces the file requires
	defs    map[string]bool   // vars defined at top level in this file
	consts  map[string]bool   // top-level defs bound to a string literal
	types   map[string]bool   // protocols, records and types defined here
}

// extractClojure reads .clj, .cljc and .cljs source into graph IR: the ns
// form becomes the module (and its requires become imports), defn, defn-,
// defmacro, defmulti, def and other def* forms become function nodes (a def
// bound to a string becomes a constant), defmethod and record/type method
// bodies become methods, defprotocol, defrecord, deftype and definterface
// become types. Calls are the head symbols of lists, plus vars named as
// values (a handler in a route map, middleware in a -> chain).
func extractClojure(path string, src []byte) Result {
	b := newBuilder(path, src)
	forms := readClojure(src)
	c := &cljFile{
		b:       b,
		aliases: map[string]string{},
		refers:  map[string]string{},
		nsSet:   map[string]bool{},
		defs:    map[string]bool{},
		consts:  map[string]bool{},
		types:   map[string]bool{},
	}

	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})
	c.mid = moduleID(path)

	// Pass 1: namespace, requires and the vars this file defines.
	c.eachTopLevel(forms, func(f *cljForm) {
		head := cljHead(f)
		switch head {
		case "ns", "in-ns":
			if c.ns == "" && len(f.kids) > 1 && f.kids[1].kind == cljSymbol {
				c.ns = f.kids[1].text
			}
			if head == "ns" {
				for _, clause := range f.kids[2:] {
					if clause.kind == cljList && len(clause.kids) > 0 && clause.kids[0].kind == cljKeyword {
						c.libspecs(clause.kids[0].text, clause.kids[1:])
					}
				}
			}
		case "require", "use", "require-macros":
			c.libspecs(":"+head, f.kids[1:])
		}
		if name, kind := c.defName(f); name != "" {
			c.defs[name] = true
			switch kind {
			case cljDefConst:
				c.consts[name] = true
			case cljDefType:
				c.types[name] = true
			}
			if cljLocal(head) == "defrecord" {
				c.defs["->"+name] = true
				c.defs["map->"+name] = true
			}
		}
	})

	modName := c.ns
	if modName == "" {
		modName = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	mod := graph.Node{ID: c.mid, Kind: KindModule, Name: modName, Path: path}
	if c.ns != "" {
		mod.Props = map[string]string{PropNamespace: c.ns}
	}
	b.put(mod)
	b.edge(fid, c.mid, EdgeContains)
	for ns := range c.nsSet {
		iid := importID(path, ns)
		b.put(graph.Node{ID: iid, Kind: KindImport, Name: ns, Path: path})
		b.edge(c.mid, iid, EdgeImports)
	}

	// Pass 2: definitions and the calls inside them.
	c.eachTopLevel(forms, c.topLevel)
	return b.result("clojure")
}

// eachTopLevel visits top-level forms, looking through do blocks and reader
// conditionals (#?(:clj (defn ...) :cljs (defn ...))). Rich comment blocks
// are skipped: they hold REPL experiments, not code that runs.
func (c *cljFile) eachTopLevel(forms []*cljForm, fn func(*cljForm)) {
	for _, f := range forms {
		if f.prefix == "#?" || f.prefix == "#?@" {
			for _, k := range f.kids {
				if k.kind != cljKeyword {
					c.eachTopLevel([]*cljForm{k}, fn)
				}
			}
			continue
		}
		if f.prefix != "" || f.kind != cljList {
			continue
		}
		switch cljHead(f) {
		case "comment":
			continue
		case "do":
			c.eachTopLevel(f.kids[1:], fn)
			continue
		}
		fn(f)
	}
}

// libspecs records namespaces, aliases and referred names from a :require or
// :use clause (or a top-level require call).
func (c *cljFile) libspecs(clause string, specs []*cljForm) {
	switch clause {
	case ":require", ":use", ":require-macros", ":use-macros":
	default:
		return // :import (Java classes), :refer-clojure, :gen-class
	}
	// :refer :all and :use names are not listed; they resolve through the
	// file's imports at index time.
	for _, s := range specs {
		c.libspec("", s)
	}
}

func (c *cljFile) libspec(prefix string, s *cljForm) {
	join := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if s.prefix == "#?" || s.prefix == "#?@" {
		// #?(:clj [a.b :as b]) or #?@(:clj [[a.b] [c.d]]): every branch counts.
		for _, k := range s.kids {
			if k.kind == cljKeyword {
				continue
			}
			if s.prefix == "#?@" && k.kind == cljVector {
				for _, kk := range k.kids {
					c.libspec(prefix, kk)
				}
				continue
			}
			c.libspec(prefix, k)
		}
		return
	}
	switch s.kind {
	case cljSymbol, cljString:
		if s.kind == cljSymbol && strings.HasPrefix(s.text, ":") {
			return
		}
		c.nsSet[join(s.text)] = true
	case cljList, cljVector:
		if len(s.kids) == 0 || (s.kids[0].kind != cljSymbol && s.kids[0].kind != cljString) {
			return
		}
		// A prefix list: (app.db users orders) or [app.db [users :as u]].
		if s.kind == cljList || (len(s.kids) > 1 && s.kids[1].kind != cljKeyword) {
			p := join(s.kids[0].text)
			for _, k := range s.kids[1:] {
				c.libspec(p, k)
			}
			return
		}
		ns := join(s.kids[0].text)
		c.nsSet[ns] = true
		opts := s.kids[1:]
		for i := 0; i+1 < len(opts); i += 2 {
			key, val := opts[i], opts[i+1]
			switch key.text {
			case ":as", ":as-alias":
				if val.kind == cljSymbol {
					c.aliases[val.text] = ns
				}
			case ":refer", ":only":
				if val.kind == cljVector || val.kind == cljList {
					for _, r := range val.kids {
						if r.kind == cljSymbol {
							c.refers[r.text] = ns
						}
					}
				}
			case ":rename":
				if val.kind == cljMap {
					for j := 0; j+1 < len(val.kids); j += 2 {
						from, to := val.kids[j], val.kids[j+1]
						if from.kind == cljSymbol && to.kind == cljSymbol {
							delete(c.refers, from.text)
							c.refers[to.text] = ns
						}
					}
				}
			}
		}
	}
}

type cljDefKind uint8

const (
	cljDefNone cljDefKind = iota
	cljDefFunc
	cljDefConst
	cljDefType
)

// defName returns the var a top-level def form defines.
func (c *cljFile) defName(f *cljForm) (string, cljDefKind) {
	head := cljLocal(cljHead(f))
	if !strings.HasPrefix(head, "def") || len(f.kids) < 2 || f.kids[1].kind != cljSymbol || f.kids[1].prefix != "" {
		return "", cljDefNone
	}
	name := f.kids[1].text
	if strings.Contains(name, "/") {
		return "", cljDefNone
	}
	switch head {
	case "defmethod":
		return "", cljDefNone // adds an implementation, not a var
	case "defprotocol", "defrecord", "deftype", "definterface":
		return name, cljDefType
	case "def", "defonce":
		if v := cljDefValue(f); v != nil && v.kind == cljString && v.prefix == "" {
			return name, cljDefConst
		}
	}
	return name, cljDefFunc
}

// cljDefValue is the value of (def name doc? value).
func cljDefValue(f *cljForm) *cljForm {
	switch len(f.kids) {
	case 3:
		return f.kids[2]
	case 4:
		return f.kids[3]
	}
	return nil
}

func (c *cljFile) withNS(n graph.Node) graph.Node {
	if n.Props == nil {
		n.Props = map[string]string{}
	}
	if c.ns != "" {
		n.Props[PropNamespace] = c.ns
	}
	return n
}

func cljSpan(n graph.Node, f *cljForm) graph.Node {
	if n.Props == nil {
		n.Props = map[string]string{}
	}
	n.Props["start_line"] = strconv.Itoa(f.line)
	n.Props["end_line"] = strconv.Itoa(f.endLine)
	return n
}

func (c *cljFile) topLevel(f *cljForm) {
	b := c.b
	head := cljHead(f)
	local := cljLocal(head)
	switch head {
	case "ns", "in-ns", "require", "use", "require-macros", "import":
		return
	}
	switch local {
	case "defmethod":
		c.defmethod(f)
		return
	case "extend-type", "extend-protocol":
		c.extend(f, local)
		return
	}
	name, kind := c.defName(f)
	if name == "" {
		// A top-level expression (a re-frame registration, a route table
		// built by a call): its calls belong to the namespace.
		c.walk(f, c.mid, nil)
		return
	}
	switch kind {
	case cljDefConst:
		id := constID(b.path, name)
		n := cljSpan(c.withNS(graph.Node{ID: id, Kind: KindConstant, Name: name, Path: b.path}), f)
		n.Props[PropConstValue] = cljDefValue(f).text
		b.put(n)
		b.edge(c.mid, id, EdgeContains)
	case cljDefType:
		c.defType(f, local, name)
	default:
		id := funcID(b.path, name)
		n := cljSpan(c.withNS(graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path}), f)
		if local != "defn" {
			n.Props[PropDeclaredAs] = local
		}
		rest := f.kids[2:]
		if len(rest) > 1 && rest[0].kind == cljString && rest[0].prefix == "" {
			n.Props[PropDoc] = rest[0].text
			rest = rest[1:]
		}
		b.put(n)
		b.edge(c.mid, id, EdgeContains)
		if !cljHasParams(local) {
			// def, defonce, defroutes, defschema, defstate: a value, no params.
			c.walkAll(rest, id, nil)
			return
		}
		locals := map[string]bool{}
		for _, k := range rest {
			// One arity's params ([x y]) or several (([x] ...) ([x y] ...)).
			if k.kind == cljVector {
				cljBindings(k, locals)
				break
			}
		}
		for _, k := range rest {
			if k.kind == cljList && len(k.kids) > 0 && k.kids[0].kind == cljVector {
				arity := copyLocals(locals)
				cljBindings(k.kids[0], arity)
				c.walkAll(k.kids[1:], id, arity)
				continue
			}
			if k.kind == cljVector {
				continue // the params themselves
			}
			c.walk(k, id, locals)
		}
	}
}

// cljHasParams reports def forms that take a parameter vector like defn:
// defn, defn-, defmacro, and other macros whose name ends in defn.
func cljHasParams(local string) bool {
	switch local {
	case "defn", "defn-", "defmacro":
		return true
	}
	return strings.HasSuffix(local, "defn") || strings.HasSuffix(local, "defn-")
}

// defType handles defprotocol, definterface, defrecord and deftype.
func (c *cljFile) defType(f *cljForm, local, name string) {
	b := c.b
	tid := typeID(b.path, name)
	t := cljSpan(c.withNS(graph.Node{ID: tid, Kind: KindType, Name: name, Path: b.path}), f)
	t.Props[PropTypeKind] = strings.TrimPrefix(local, "def") // protocol, record, type, interface
	rest := f.kids[2:]
	if len(rest) > 0 && rest[0].kind == cljString && rest[0].prefix == "" {
		t.Props[PropDoc] = rest[0].text
		rest = rest[1:]
	}
	b.put(t)
	b.edge(c.mid, tid, EdgeContains)

	if local == "defprotocol" || local == "definterface" {
		// Protocol methods are functions of the namespace: (save! store x).
		for _, sig := range rest {
			if sig.kind != cljList || len(sig.kids) == 0 || sig.kids[0].kind != cljSymbol {
				continue
			}
			mname := sig.kids[0].text
			id := funcID(b.path, mname)
			n := cljSpan(c.withNS(graph.Node{ID: id, Kind: KindFunction, Name: mname, Path: b.path}), sig)
			n.Props[PropDeclaredAs] = local
			if last := sig.kids[len(sig.kids)-1]; last.kind == cljString {
				n.Props[PropDoc] = last.text
			}
			b.put(n)
			b.edge(tid, id, EdgeContains)
			c.defs[mname] = true
		}
		return
	}

	// defrecord / deftype: [fields] then Protocol (method [this ...] body)...
	fields := map[string]bool{}
	if len(rest) > 0 && rest[0].kind == cljVector {
		cljBindings(rest[0], fields)
		rest = rest[1:]
	}
	for _, k := range rest {
		switch {
		case k.kind == cljSymbol:
			b.addListProp(tid, PropSupertypes, cljLocal(k.text))
		case k.kind == cljList && len(k.kids) > 0 && k.kids[0].kind == cljSymbol:
			c.implMethod(name, k, fields)
		}
	}
}

// implMethod records one inline method body (method [this x] body) or a
// multi-arity one (method ([this] ..) ([this x] ..)) on recv.
func (c *cljFile) implMethod(recv string, k *cljForm, outer map[string]bool) {
	b := c.b
	mname := k.kids[0].text
	id := methodID(b.path, recv, mname)
	n := cljSpan(c.withNS(graph.Node{ID: id, Kind: KindMethod, Name: mname, Path: b.path}), k)
	n.Props["receiver"] = recv
	b.put(n)
	// extend-type on a type declared elsewhere (or a Java class): the
	// namespace holds the method.
	if _, ok := b.nodes[typeID(b.path, recv)]; ok {
		b.edge(typeID(b.path, recv), id, EdgeContains)
	} else {
		b.edge(c.mid, id, EdgeContains)
	}
	body := k.kids[1:]
	if len(body) > 0 && body[0].kind == cljVector {
		locals := copyLocals(outer)
		cljBindings(body[0], locals)
		c.walkAll(body[1:], id, locals)
		return
	}
	for _, arity := range body {
		if arity.kind == cljList && len(arity.kids) > 0 && arity.kids[0].kind == cljVector {
			locals := copyLocals(outer)
			cljBindings(arity.kids[0], locals)
			c.walkAll(arity.kids[1:], id, locals)
		}
	}
}

// defmethod adds one implementation of a multimethod. The node is a method
// named after the multimethod, with the dispatch value as its receiver.
func (c *cljFile) defmethod(f *cljForm) {
	b := c.b
	if len(f.kids) < 4 || f.kids[1].kind != cljSymbol {
		c.walk(f, c.mid, nil)
		return
	}
	multi := f.kids[1].text
	dispatch := cljFormText(b.src, f.kids[2])
	recv := dispatch
	mname := cljLocal(multi)
	id := methodID(b.path, recv, mname)
	n := cljSpan(c.withNS(graph.Node{ID: id, Kind: KindMethod, Name: mname, Path: b.path}), f)
	n.Props["receiver"] = recv
	n.Props[PropDeclaredAs] = "defmethod"
	b.put(n)
	b.edge(c.mid, id, EdgeContains)
	// The multimethod itself: same file, or through an alias.
	c.callRef(f.kids[1], id, nil)
	rest := f.kids[3:]
	if len(rest) > 0 && rest[0].kind == cljSymbol { // optional fn name
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0].kind == cljVector {
		locals := map[string]bool{}
		cljBindings(rest[0], locals)
		c.walkAll(rest[1:], id, locals)
		return
	}
	for _, arity := range rest {
		if arity.kind == cljList && len(arity.kids) > 0 && arity.kids[0].kind == cljVector {
			locals := map[string]bool{}
			cljBindings(arity.kids[0], locals)
			c.walkAll(arity.kids[1:], id, locals)
		}
	}
}

// extend handles (extend-type Type Proto (m [this] ..)) and
// (extend-protocol Proto TypeA (m [this] ..) TypeB (m [this] ..)).
func (c *cljFile) extend(f *cljForm, local string) {
	if len(f.kids) < 3 || f.kids[1].kind != cljSymbol {
		c.walk(f, c.mid, nil)
		return
	}
	recv := cljLocal(f.kids[1].text)
	for _, k := range f.kids[2:] {
		switch {
		case k.kind == cljSymbol:
			if local == "extend-protocol" {
				recv = cljLocal(k.text)
			}
		case k.kind == cljList && len(k.kids) > 0 && k.kids[0].kind == cljSymbol:
			c.implMethod(recv, k, nil)
		}
	}
}

func (c *cljFile) walkAll(forms []*cljForm, caller graph.NodeID, locals map[string]bool) {
	for _, f := range forms {
		c.walk(f, caller, locals)
	}
}

// walk records the calls and var references in f for caller.
func (c *cljFile) walk(f *cljForm, caller graph.NodeID, locals map[string]bool) {
	if f == nil {
		return
	}
	switch f.prefix {
	case "'":
		return // quoted data
	case "#'":
		if f.kind == cljSymbol {
			c.valueRef(f, caller, locals)
		}
		return
	}
	switch f.kind {
	case cljSymbol:
		c.valueRef(f, caller, locals)
	case cljVector, cljMap, cljSet:
		c.walkAll(f.kids, caller, locals)
	case cljList:
		c.walkList(f, caller, locals)
	}
}

func (c *cljFile) walkList(f *cljForm, caller graph.NodeID, locals map[string]bool) {
	if f.prefix == "#?" || f.prefix == "#?@" {
		for _, k := range f.kids {
			if k.kind != cljKeyword {
				c.walk(k, caller, locals)
			}
		}
		return
	}
	if len(f.kids) == 0 {
		return
	}
	head := f.kids[0]
	if head.kind != cljSymbol || head.prefix != "" {
		c.walkAll(f.kids, caller, locals)
		return
	}
	name := strings.TrimPrefix(head.text, "clojure.core/")
	args := f.kids[1:]
	switch name {
	case "quote":
		return
	case "let", "let*", "loop", "loop*", "binding", "when-let", "if-let", "when-some",
		"if-some", "when-first", "with-open", "with-local-vars", "for", "doseq", "dotimes":
		if len(args) == 0 || args[0].kind != cljVector {
			c.walkAll(args, caller, locals)
			return
		}
		inner := copyLocals(locals)
		bs := args[0].kids
		for i := 0; i < len(bs); i += 2 {
			pat := bs[i]
			var val *cljForm
			if i+1 < len(bs) {
				val = bs[i+1]
			}
			if pat.kind == cljKeyword { // :let [..] :when x :while x in for/doseq
				if pat.text == ":let" && val != nil && val.kind == cljVector {
					for j := 0; j < len(val.kids); j += 2 {
						if j+1 < len(val.kids) {
							c.walk(val.kids[j+1], caller, inner)
						}
						cljBindings(val.kids[j], inner)
					}
					continue
				}
				c.walk(val, caller, inner)
				continue
			}
			c.walk(val, caller, inner)
			if name != "binding" {
				cljBindings(pat, inner)
			}
		}
		c.walkAll(args[1:], caller, inner)
		return
	case "fn", "fn*", "bound-fn":
		inner := copyLocals(locals)
		rest := args
		if len(rest) > 0 && rest[0].kind == cljSymbol {
			inner[rest[0].text] = true
			rest = rest[1:]
		}
		if len(rest) > 0 && rest[0].kind == cljVector {
			cljBindings(rest[0], inner)
			c.walkAll(rest[1:], caller, inner)
			return
		}
		for _, arity := range rest {
			if arity.kind == cljList && len(arity.kids) > 0 && arity.kids[0].kind == cljVector {
				a := copyLocals(inner)
				cljBindings(arity.kids[0], a)
				c.walkAll(arity.kids[1:], caller, a)
			}
		}
		return
	case "letfn":
		inner := copyLocals(locals)
		if len(args) > 0 && args[0].kind == cljVector {
			for _, spec := range args[0].kids {
				if spec.kind == cljList && len(spec.kids) > 0 && spec.kids[0].kind == cljSymbol {
					inner[spec.kids[0].text] = true
				}
			}
			for _, spec := range args[0].kids {
				if spec.kind == cljList && len(spec.kids) > 1 {
					fn := &cljForm{kind: cljList, kids: append([]*cljForm{{kind: cljSymbol, text: "fn"}}, spec.kids[1:]...)}
					c.walkList(fn, caller, inner)
				}
			}
			c.walkAll(args[1:], caller, inner)
			return
		}
	case "catch":
		if len(args) >= 2 && args[1].kind == cljSymbol {
			inner := copyLocals(locals)
			inner[args[1].text] = true
			c.walkAll(args[2:], caller, inner)
			return
		}
	case "->", "->>", "some->", "some->>", "doto":
		// A bare symbol step in a threading form is a call: (-> h wrap-session).
		if len(args) > 0 {
			c.walk(args[0], caller, locals)
			for _, step := range args[1:] {
				if step.kind == cljSymbol && step.prefix == "" && name != "doto" {
					c.callRef(step, caller, locals)
					continue
				}
				c.walk(step, caller, locals)
			}
		}
		return
	}
	c.callRef(head, caller, locals)
	c.walkAll(args, caller, locals)
}

// callRef records a call to the var named by sym in head position.
func (c *cljFile) callRef(sym *cljForm, caller graph.NodeID, locals map[string]bool) {
	name := sym.text
	if name == "" || locals[name] || strings.HasSuffix(name, "#") || name == "/" {
		return
	}
	if q, member, ok := cljSplit(name); ok {
		ns := c.resolveQualifier(q)
		if ns == "" || member == "" {
			return
		}
		if (ns == "clojure.core" && !c.defs[member]) || cljTestNS(ns) {
			return
		}
		c.emitCall(caller, ns+"."+member)
		return
	}
	// Java interop and constructors: (.method obj), (Foo. x), (..).
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return
	}
	// (->Order ..) and (map->Order ..) build a record: a use of the type.
	for _, p := range []string{"->", "map->"} {
		if rest := strings.TrimPrefix(name, p); rest != name && rest != "" && rest[0] >= 'A' && rest[0] <= 'Z' {
			c.b.addListProp(caller, PropTypeRefs, rest)
			return
		}
	}
	if ns, ok := c.refers[name]; ok {
		if !cljTestNS(ns) {
			c.emitCall(caller, ns+"."+name)
		}
		return
	}
	if c.consts[name] {
		c.b.addListProp(caller, PropConstRefs, name)
		return
	}
	if !c.defs[name] && isCljCore(name) {
		return
	}
	c.emitCall(caller, name)
}

// valueRef records a var named as a value: (map handle-row rows), a route
// map {:post post-feature}, #'app. Bare names count only when this file
// defines or refers them, so locals and core functions add nothing.
func (c *cljFile) valueRef(sym *cljForm, caller graph.NodeID, locals map[string]bool) {
	name := sym.text
	if name == "" || locals[name] || strings.HasSuffix(name, "#") {
		return
	}
	if q, member, ok := cljSplit(name); ok {
		if member == "" || (member[0] >= 'A' && member[0] <= 'Z') {
			return // s/Str, schema types
		}
		ns := c.resolveQualifier(q)
		if ns == "" || ns == "clojure.core" || cljTestNS(ns) {
			return
		}
		// Only namespaces this file requires (or its own): Math/PI is Java.
		if !c.nsSet[ns] && ns != c.ns {
			return
		}
		c.emitCall(caller, ns+"."+member)
		return
	}
	switch {
	case c.consts[name]:
		c.b.addListProp(caller, PropConstRefs, name)
	case c.types[name]: // (satisfies? Store x), (instance? Order o)
		c.b.addListProp(caller, PropTypeRefs, name)
	case c.defs[name]:
		c.emitCall(caller, name)
	case c.refers[name] != "":
		c.emitCall(caller, c.refers[name]+"."+name)
	}
}

// emitCall records caller -> symbol:callee. A qualified callee is written
// ns.name; a var of this file called bare stays bare, so the index resolves
// it in this file first.
func (c *cljFile) emitCall(caller graph.NodeID, callee string) {
	if caller == "" {
		return
	}
	sid := symbolID(callee)
	c.b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: callee})
	c.b.edge(caller, sid, EdgeCalls)
}

// resolveQualifier maps the part before / to a namespace: an alias, a
// namespace written in full, or "" for Java classes and JS globals.
func (c *cljFile) resolveQualifier(q string) string {
	if ns, ok := c.aliases[q]; ok {
		return ns
	}
	if q == "js" {
		return ""
	}
	last := q
	if i := strings.LastIndexByte(q, '.'); i >= 0 {
		last = q[i+1:]
	}
	if last == "" || (last[0] >= 'A' && last[0] <= 'Z') {
		return "" // Math/abs, java.util.UUID/randomUUID
	}
	return q
}

// cljTestNS reports the test frameworks whose macros (is, testing, are)
// fill test bodies; calls to them say nothing about the code under test.
func cljTestNS(ns string) bool {
	return ns == "clojure.test" || ns == "cljs.test"
}

// cljSplit splits ns/name. A lone "/" is division, not a qualified name.
func cljSplit(sym string) (string, string, bool) {
	i := strings.IndexByte(sym, '/')
	if i <= 0 || sym == "/" {
		return "", "", false
	}
	return sym[:i], sym[i+1:], true
}

// cljHead is the head symbol of a list form, or "".
func cljHead(f *cljForm) string {
	if f == nil || f.kind != cljList || len(f.kids) == 0 || f.kids[0].kind != cljSymbol {
		return ""
	}
	return f.kids[0].text
}

// cljLocal drops a namespace or alias: s/defn -> defn.
func cljLocal(sym string) string {
	if _, member, ok := cljSplit(sym); ok {
		return member
	}
	return sym
}

// cljBindings adds the names a binding form introduces: symbols, vectors and
// map destructuring ({:keys [a b] :as m}).
func cljBindings(f *cljForm, into map[string]bool) {
	if f == nil {
		return
	}
	switch f.kind {
	case cljSymbol:
		if f.text != "&" && f.text != "_" {
			into[cljLocal(f.text)] = true // {:keys [a/b]} binds b
		}
	case cljVector, cljMap, cljList:
		for _, k := range f.kids {
			cljBindings(k, into)
		}
	}
}

func copyLocals(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m)+4)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// cljFormText renders a short form (a dispatch value) for a node ID.
func cljFormText(_ []byte, f *cljForm) string {
	switch f.kind {
	case cljSymbol, cljKeyword, cljOther:
		return f.text
	case cljString:
		return strconv.Quote(f.text)
	case cljVector:
		parts := make([]string, 0, len(f.kids))
		for _, k := range f.kids {
			parts = append(parts, cljFormText(nil, k))
		}
		return "[" + strings.Join(parts, " ") + "]"
	}
	return "_"
}

// isCljCore reports clojure.core special forms, macros and functions common
// enough that an unresolved call to them is noise.
func isCljCore(name string) bool {
	_, ok := cljCore[name]
	return ok
}

var cljCore = func() map[string]struct{} {
	names := strings.Fields(`
def if do let let* quote var fn fn* loop loop* recur throw try catch finally
monitor-enter monitor-exit new set! . .. -> ->> some-> some->> cond-> cond->> as->
doto when when-not when-let if-let if-not when-some if-some when-first cond condp case
and or not = == not= < > <= >= + - * inc dec max min mod rem quot abs
str println prn print printf pr format pr-str prn-str print-str
map mapv filter filterv remove reduce reduce-kv into conj conj! assoc assoc! assoc-in
dissoc dissoc! update update-in get get-in contains? keys vals key val first second
ffirst rest next nnext last butlast nth nthrest nthnext count empty? not-empty empty seq
vec vector list list* hash-map hash-set array-map sorted-map sorted-set set apply
partial comp identity constantly some every? not-any? not-every? keep keep-indexed
map-indexed concat mapcat range repeat repeatedly iterate cycle take drop take-while
drop-while take-last drop-last sort sort-by group-by frequencies distinct dedupe merge
merge-with select-keys zipmap interleave interpose partition partition-by
partition-all split-at split-with flatten reverse shuffle rand rand-int rand-nth
for doseq dotimes while atom deref reset! swap! swap-vals! reset-vals!
compare-and-set! add-watch remove-watch future future-cancel promise deliver delay
force realized? ref dosync alter commute ref-set agent send send-off await
keyword name namespace symbol gensym nil? some? true? false? string? number?
keyword? symbol? map? vector? seq? seqable? coll? list? set? fn? ifn? int? integer?
zero? pos? neg? even? odd? nat-int? pos-int? boolean? char? double? float? uuid?
inst? boolean int long double float char byte short bigint bigdec num
ex-info ex-data ex-message ex-cause instance? type class meta with-meta vary-meta
declare binding letfn with-open with-redefs with-local-vars lazy-seq lazy-cat doall
dorun run! juxt fnil memoize trampoline subs re-find re-matches re-seq re-pattern
assert comment time identical? hash compare some-fn every-pred update-vals
update-keys parse-long parse-double parse-boolean parse-uuid random-uuid sequence
transduce eduction completing into-array to-array aget aset alength cons peek pop
disj disj! persistent! transient require in-ns import refer refer-clojure use eval
macroexpand macroexpand-1 slurp spit read-string read-line line-seq locking io!
bound-fn bound-fn* with-bindings delay? volatile! vswap! vreset! tap> add-tap
find-ns create-ns resolve ns-resolve requiring-resolve the-ns ns-name
satisfies? extends? reify proxy extend implements? defmethod defmulti
max-key min-key not-empty char-escape-string keys vals mapcat pmap pcalls pvalues
tree-seq file-seq xml-seq iteration halt-when cat reduced reduced? unreduced ensure-reduced
with-out-str with-in-str record? exists? var? special-symbol? sorted? counted? reversible?
is are testing thrown? thrown-with-msg? use-fixtures run-tests defproject
`)
	m := make(map[string]struct{}, len(names))
	for _, n := range names {
		m[n] = struct{}{}
	}
	return m
}()
