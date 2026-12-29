package index

import (
	"path"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// maxPyReexports bounds how many files a re-exported name is followed through.
const maxPyReexports = 8

// pyBinding is one name a Python file imports: `from mod import name as
// local`, `import mod as local` (name empty) or `from mod import *` (both
// local and name are "*").
type pyBinding struct{ local, mod, name string }

type pyModule struct {
	files []string // best first; empty unless found is pyResolved
	found pyFound
}

// pyScope answers which class a name means in a Python file, following the
// file's imports instead of asking for the only class of that name.
type pyScope struct {
	files    map[string]bool
	dirs     map[string]bool
	tops     map[string]bool        // names of top-level package directories
	specs    map[[2]string]pyModule // answers of modules, by importer and spec
	byBase   map[string][]string    // "client.py" -> files with that base name
	bindings map[string][]pyBinding // by file
	// assigned holds, by file and name, what the file's top level sets the
	// name to (PropPyAssigned).
	assigned map[[2]string]string
}

// pyDecls is what a lookup may end at. For classes it is their names alone.
// For calls it is the functions, plus the methods and classes that a name set
// by assignment (`register = registry.register`) can lead to.
type pyDecls struct {
	byName  map[string][]graph.Node
	defs    map[string][]graph.Node // functions and methods; nil for classes
	classes map[string][]graph.Node
}

func newPyScope() *pyScope {
	return &pyScope{files: map[string]bool{}, dirs: map[string]bool{}, specs: map[[2]string]pyModule{}, byBase: map[string][]string{}, bindings: map[string][]pyBinding{}, assigned: map[[2]string]string{}}
}

// add records a Python module node.
func (s *pyScope) add(n graph.Node) {
	if n.Path == "" || languageFamily(n.Path) != "py" || s.files[n.Path] {
		return
	}
	s.files[n.Path] = true
	s.byBase[path.Base(n.Path)] = append(s.byBase[path.Base(n.Path)], n.Path)
	for d := path.Dir(n.Path); d != "." && d != "/" && !s.dirs[d]; d = path.Dir(d) {
		s.dirs[d] = true
	}
	if b := pyImportBindings(n); len(b) > 0 {
		s.bindings[n.Path] = b
	}
	for _, entry := range strings.Split(n.Props[parse.PropPyAssigned], ",") {
		if name, value, ok := strings.Cut(entry, "="); ok {
			s.assigned[[2]string{n.Path, name}] = value
		}
	}
}

// pyImportBindings reads the names a Python module node records as imported.
func pyImportBindings(n graph.Node) []pyBinding {
	var out []pyBinding
	for _, entry := range strings.Split(n.Props[parse.PropPyImports], ",") {
		local, target, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		mod, name, _ := strings.Cut(target, ":")
		out = append(out, pyBinding{local: local, mod: mod, name: name})
	}
	return out
}

// pyFound says how a lookup ended.
type pyFound int

const (
	// pyUnknown: the file's imports do not settle it (an attribute of a
	// value, a star import of a library, a name made at run time).
	pyUnknown pyFound = iota
	// pyElsewhere: the name is imported, but from outside the repository, or
	// from several repository modules that disagree.
	pyElsewhere
	pyResolved
)

// pickPythonType resolves a Python type_refs or supertypes entry (`DbClient`,
// `client_mod.DbClient`) to a repository class: the one the file declares,
// else the one its imports lead to, through re-exports and star imports. A
// name imported from outside the repository links to nothing. When the
// imports do not settle the name, the only class of that name is taken.
func pickPythonType(user graph.Node, ref string, typesByName map[string][]graph.Node, s *pyScope) (graph.Node, bool) {
	qualifier, name := splitCalleeQualifier(ref)
	if len(typesByName[name]) == 0 && !s.imports(user.Path, name) {
		return graph.Node{}, false
	}
	var t graph.Node
	var found pyFound
	if qualifier == "" {
		t, found = s.lookup(user.Path, name, pyDecls{byName: typesByName}, maxPyReexports)
	} else {
		t, found = s.lookupIn(user.Path, strings.Split(qualifier, "."), name, pyDecls{byName: typesByName}, maxPyReexports)
	}
	switch {
	case found == pyResolved:
		return t, true
	case found == pyUnknown && len(typesByName[name]) == 1:
		return typesByName[name][0], true
	}
	return graph.Node{}, false
}

// pickPythonCall resolves a Python call to the function it names in the
// caller's file: `score` as pickPythonBareCall does, `ranker.score` through the
// module its qualifier names, with re-exports and star imports followed.
// pyUnknown leaves a qualified call to the name-based tiers; pyElsewhere means
// the call must not link by name either.
func pickPythonCall(caller graph.Node, calleeName string, defsByName, funcsByName, typesByName map[string][]graph.Node, s *pyScope) (graph.Node, pyFound) {
	d := pyDecls{byName: funcsByName, defs: defsByName, classes: typesByName}
	qualifier, name := splitCalleeQualifier(calleeName)
	if qualifier == "" {
		return pickPythonBareCall(caller, name, d, s)
	}
	segs := strings.Split(qualifier, ".")
	// "_" stands for a receiver that is not a name, not for `import x as _`.
	if segs[0] == "_" || !s.imports(caller.Path, segs[0]) || hasPythonName(caller, parse.PropPyLocals, segs[0]) {
		return graph.Node{}, pyUnknown
	}
	// A class or function the file declares itself replaces the import.
	for _, own := range [][]graph.Node{funcsByName[segs[0]], typesByName[segs[0]]} {
		for _, n := range own {
			if n.Path == caller.Path {
				return graph.Node{}, pyUnknown
			}
		}
	}
	return s.lookupIn(caller.Path, segs, name, d, maxPyReexports)
}

// pickPythonBareCall resolves `score(i)`. A bare Python name is one the file
// declares, one it imports, or a builtin: never a method (`print` is not
// Report.print) unless the file sets the name to one, and never a function of
// another file it does not import. So the answer is pyResolved or pyElsewhere, and the name-based tiers, which
// guess by folder, are not asked.
func pickPythonBareCall(caller graph.Node, name string, decls pyDecls, s *pyScope) (graph.Node, pyFound) {
	if hasPythonName(caller, parse.PropPyClassCalls, name) {
		// Code in class scope sees the methods defined above it.
		class := caller.Name
		if caller.Kind != parse.KindType {
			class = methodReceiver(caller)
		}
		for _, d := range decls.defs[name] {
			if d.Path == caller.Path && d.Kind == parse.KindMethod && methodReceiver(d) == class {
				return d, pyResolved
			}
		}
	}
	// The file's own function replaces a module-level import of the name, but
	// not one written inside the caller.
	inner := hasPythonName(caller, parse.PropPyInnerImports, name)
	if !inner {
		for _, f := range decls.byName[name] {
			if f.Path == caller.Path {
				return f, pyResolved
			}
		}
	}
	if hasPythonName(caller, parse.PropPyLocals, name) {
		return graph.Node{}, pyElsewhere
	}
	if _, ok := s.assigned[[2]string{caller.Path, name}]; ok && !inner {
		if f, found := s.lookupAssigned(caller.Path, name, decls, maxPyReexports); found == pyResolved {
			return f, pyResolved
		}
		return graph.Node{}, pyElsewhere
	}
	f, found := s.lookupImported(caller.Path, name, decls, maxPyReexports)
	if found != pyResolved {
		return graph.Node{}, pyElsewhere
	}
	return f, pyResolved
}

// pickPythonPassed resolves a name passed as an argument (`add_task(send)`) to
// the function it names: like a call of that name, but only when the file's
// own declarations and imports settle it, never by the name alone. Most
// arguments are values and resolve to nothing. The extractor has already left
// out names that are local where the call is, so PropPyLocals, which also holds
// the names of every lambda and comprehension in the caller, is not asked.
func pickPythonPassed(caller graph.Node, name string, defsByName, funcsByName, typesByName map[string][]graph.Node, s *pyScope) (graph.Node, bool) {
	qualifier, last := splitCalleeQualifier(name)
	if qualifier == "self" || qualifier == "cls" {
		class := methodReceiver(caller)
		for _, m := range defsByName[last] {
			if class != "" && m.Path == caller.Path && m.Kind == parse.KindMethod && methodReceiver(m) == class {
				return m, true
			}
		}
		return graph.Node{}, false
	}
	if caller.Props[parse.PropPyLocals] != "" {
		props := make(map[string]string, len(caller.Props))
		for k, v := range caller.Props {
			props[k] = v
		}
		delete(props, parse.PropPyLocals)
		caller.Props = props
	}
	m, found := pickPythonCall(caller, name, defsByName, funcsByName, typesByName, s)
	return m, found == pyResolved
}

// hasPythonName reports a name in one of caller's name lists, such as
// PropPyLocals: the imported names that are a parameter or variable in it.
func hasPythonName(caller graph.Node, prop, name string) bool {
	for _, n := range strings.Split(caller.Props[prop], ",") {
		if n != "" && n == name {
			return true
		}
	}
	return false
}

func (s *pyScope) imports(file, name string) bool {
	for _, b := range s.bindings[file] {
		if b.local == name {
			return true
		}
	}
	return false
}

// lookup finds the class or function a bare name means in file.
func (s *pyScope) lookup(file, name string, d pyDecls, depth int) (graph.Node, pyFound) {
	for _, t := range d.byName[name] {
		if t.Path == file {
			return t, pyResolved
		}
	}
	if _, ok := s.assigned[[2]string{file, name}]; ok && d.defs != nil {
		return s.lookupAssigned(file, name, d, depth)
	}
	return s.lookupImported(file, name, d, depth)
}

// lookupAssigned finds the function that a name set at the top level of file
// means: `score = impl.score`, `register = registry.register`.
func (s *pyScope) lookupAssigned(file, name string, d pyDecls, depth int) (graph.Node, pyFound) {
	value := s.assigned[[2]string{file, name}]
	if depth == 0 || strings.HasSuffix(value, "()") {
		return graph.Node{}, pyUnknown // an instance is not a function
	}
	qualifier, last := splitCalleeQualifier(value)
	if qualifier == "" {
		return s.lookup(file, last, d, depth-1)
	}
	segs := strings.Split(qualifier, ".")
	if f, found := s.lookupIn(file, segs, last, d, depth-1); found == pyResolved {
		return f, found
	}
	class, found := s.classOf(file, segs, d, depth-1)
	if found != pyResolved {
		return graph.Node{}, found
	}
	for _, m := range d.defs[last] {
		if m.Path == class.Path && m.Kind == parse.KindMethod && methodReceiver(m) == class.Name {
			return m, pyResolved
		}
	}
	return graph.Node{}, pyUnknown
}

// classOf finds the class that a dotted name in file is, or is an instance
// of: `Registry`, `registry` after `registry = Registry()`, or either reached
// through an import.
func (s *pyScope) classOf(file string, segs []string, d pyDecls, depth int) (graph.Node, pyFound) {
	if depth == 0 {
		return graph.Node{}, pyUnknown
	}
	classes := pyDecls{byName: d.classes}
	last := segs[len(segs)-1]
	if len(segs) == 1 {
		if value, ok := s.assigned[[2]string{file, last}]; ok {
			class, instance := strings.CutSuffix(value, "()")
			if !instance {
				return graph.Node{}, pyUnknown
			}
			return s.classOf(file, strings.Split(class, "."), d, depth-1)
		}
		if t, found := s.lookup(file, last, classes, depth-1); found == pyResolved {
			return t, found
		}
	} else if t, found := s.lookupIn(file, segs[:len(segs)-1], last, classes, depth-1); found == pyResolved {
		return t, found
	}
	var c pyChoice
	for _, b := range s.bindings[file] {
		if b.local != segs[0] {
			continue
		}
		mod, name := b.mod, b.name
		if len(segs) > 1 {
			mod, name = pyJoin(b.mod, append([]string{b.name}, segs[1:len(segs)-1]...)...), last
		}
		if name == "" {
			continue
		}
		c.add(s.lookupEach(file, mod, func(f string) (graph.Node, pyFound) {
			return s.classOf(f, []string{name}, d, depth-1)
		}))
	}
	return c.result()
}

// lookupImported is lookup without what file declares itself.
func (s *pyScope) lookupImported(file, name string, d pyDecls, depth int) (graph.Node, pyFound) {
	if depth == 0 {
		return graph.Node{}, pyUnknown
	}
	var c pyChoice
	for _, b := range s.bindings[file] {
		if b.local != name {
			continue
		}
		if b.name == "" {
			c.add(graph.Node{}, pyUnknown) // a module, not a class
			continue
		}
		c.add(s.lookupEach(file, b.mod, func(mod string) (graph.Node, pyFound) {
			return s.lookup(mod, b.name, d, depth-1)
		}))
	}
	if c.seen {
		return c.result()
	}
	for _, b := range s.bindings[file] {
		if b.local != "*" {
			continue
		}
		t, found := s.lookupEach(file, b.mod, func(mod string) (graph.Node, pyFound) {
			return s.lookup(mod, name, d, depth-1)
		})
		if found == pyResolved {
			c.add(t, found)
		}
	}
	return c.result()
}

// lookupIn finds the class name reached through a dotted qualifier written in
// file: a module (`client_mod.DbClient`, `libs.db.client.DbClient`) or an
// enclosing class (`Outer.Inner`).
func (s *pyScope) lookupIn(file string, qualifier []string, name string, d pyDecls, depth int) (graph.Node, pyFound) {
	if depth == 0 {
		return graph.Node{}, pyUnknown
	}
	var c pyChoice
	for _, b := range s.bindings[file] {
		if b.local != qualifier[0] {
			continue
		}
		_, found := s.modules(file, b.mod)
		// `from pkg import build` is what pkg/__init__.py calls build, when it
		// has one, and not the module pkg/build.py.
		object := false
		if b.name != "" && found == pyResolved {
			_, f := s.lookupEach(file, b.mod, func(mod string) (graph.Node, pyFound) {
				return s.lookup(mod, b.name, d, depth-1)
			})
			object = f == pyResolved
		}
		spec := pyJoin(b.mod, append([]string{b.name}, qualifier[1:]...)...)
		if _, f := s.modules(file, spec); f == pyResolved && !object {
			c.add(s.lookupEach(file, spec, func(sub string) (graph.Node, pyFound) {
				return s.lookup(sub, name, d, depth-1)
			}))
			continue
		}
		if found != pyResolved || b.name == "" {
			if found == pyResolved {
				found = pyUnknown
			}
			c.add(graph.Node{}, found)
			continue
		}
		// `from libs import client_mod`, where libs/__init__.py imports it.
		c.add(s.lookupEach(file, b.mod, func(mod string) (graph.Node, pyFound) {
			return s.lookupIn(mod, append([]string{b.name}, qualifier[1:]...), name, d, depth-1)
		}))
	}
	if c.seen {
		if t, found := c.result(); found != pyUnknown {
			return t, found
		}
	}
	if len(qualifier) == 1 {
		// Outer.Inner: both classes are declared in one file.
		if outer, found := s.lookup(file, qualifier[0], d, depth-1); found == pyResolved && outer.Kind == parse.KindType {
			for _, t := range d.byName[name] {
				if t.Path == outer.Path {
					return t, pyResolved
				}
			}
		}
	}
	return graph.Node{}, pyUnknown
}

// pyChoice combines the outcomes of several imports of one name
// (`try: from a import X`, `except ImportError: from b import X`).
type pyChoice struct {
	seen    bool
	unknown bool
	hits    map[graph.NodeID]graph.Node
}

func (c *pyChoice) add(t graph.Node, found pyFound) {
	c.seen = true
	switch found {
	case pyResolved:
		if c.hits == nil {
			c.hits = map[graph.NodeID]graph.Node{}
		}
		c.hits[t.ID] = t
	case pyUnknown:
		c.unknown = true
	}
}

func (c *pyChoice) result() (graph.Node, pyFound) {
	switch {
	case len(c.hits) == 1:
		for _, t := range c.hits {
			return t, pyResolved
		}
	case len(c.hits) == 0 && (c.unknown || !c.seen):
		return graph.Node{}, pyUnknown
	}
	return graph.Node{}, pyElsewhere
}

// pyJoin appends names to a module spec: ("..", "db") -> "..db".
func pyJoin(mod string, names ...string) string {
	for _, n := range names {
		if n == "" {
			continue
		}
		if mod != "" && !strings.HasSuffix(mod, ".") {
			mod += "."
		}
		mod += n
	}
	return mod
}

// modules maps a module spec written in importer to the repository files it
// can mean, best first. A spec that names nothing in the repository is
// pyElsewhere.
func (s *pyScope) modules(importer, spec string) ([]string, pyFound) {
	key := [2]string{importer, spec}
	m, ok := s.specs[key]
	if !ok {
		m.files, m.found = s.findModules(importer, spec)
		s.specs[key] = m
	}
	return m.files, m.found
}

// lookupEach looks a name up in each file that spec can mean, until one
// settles it. Next to app/types.py, `from types import new_kind` still means
// the top-level types.py when app/types.py has no such name.
func (s *pyScope) lookupEach(importer, spec string, look func(file string) (graph.Node, pyFound)) (graph.Node, pyFound) {
	files, found := s.modules(importer, spec)
	for _, f := range files {
		if t, found := look(f); found != pyUnknown {
			return t, found
		}
	}
	if found == pyResolved {
		found = pyUnknown // the module is known, the name in it is not
	}
	return graph.Node{}, found
}

func (s *pyScope) findModules(importer, spec string) ([]string, pyFound) {
	var found []string
	for i, f := range pythonImportCandidates(path.Dir(importer), spec, s.files) {
		// Python imports from a directory that is not itself a package. The
		// nearest file is taken as it is, since that directory can be unknown
		// here; one further out must follow the rule.
		if f != importer && (i == 0 || !s.insidePackage(f, spec)) {
			found = append(found, f)
		}
	}
	if len(found) > 0 {
		return found, pyResolved
	}
	if strings.HasPrefix(spec, ".") {
		return nil, pyUnknown
	}
	// A source root resolvePythonImport does not try (backend/tests importing
	// from backend/src): a file whose path ends in the module's, below a
	// directory that is not itself a package. The one nearest the importer.
	rel := strings.ReplaceAll(spec, ".", "/")
	best, bestShared, tie := "", -1, false
	for _, tail := range []string{rel + ".py", rel + "/__init__.py"} {
		for _, f := range s.byBase[path.Base(tail)] {
			root, ok := strings.CutSuffix(f, "/"+tail)
			if !ok || f == importer || s.files[root+"/__init__.py"] {
				continue
			}
			switch n := sharedDirs(importer, f); {
			case n > bestShared:
				best, bestShared, tie = f, n, false
			case n == bestShared:
				tie = true
			}
		}
	}
	if best != "" && !tie {
		return []string{best}, pyResolved
	}
	if tie || s.hasPackageDir(rel) {
		return nil, pyUnknown
	}
	return nil, pyElsewhere
}

// insidePackage reports whether the directory an absolute spec would be
// imported from to reach file is a package itself. The top of the index never
// counts as one.
func (s *pyScope) insidePackage(file, spec string) bool {
	rel := strings.ReplaceAll(spec, ".", "/")
	for _, tail := range []string{rel + ".py", rel + "/__init__.py"} {
		if root, ok := strings.CutSuffix(file, "/"+tail); ok {
			return s.files[root+"/__init__.py"]
		}
	}
	return false
}

// hasPackageDir reports a repository directory that could be the module's
// top-level package, so a spec below it is ours even when no file matches.
func (s *pyScope) hasPackageDir(rel string) bool {
	if s.tops == nil {
		s.tops = map[string]bool{}
		for d := range s.dirs {
			if !s.files[path.Join(path.Dir(d), "__init__.py")] {
				s.tops[path.Base(d)] = true
			}
		}
	}
	top, _, _ := strings.Cut(rel, "/")
	return s.tops[top]
}

// sharedDirs counts the leading directories two paths have in common.
func sharedDirs(a, b string) int {
	as, bs := strings.Split(path.Dir(a), "/"), strings.Split(path.Dir(b), "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	return n
}
