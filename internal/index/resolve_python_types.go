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
	file  string
	found pyFound
}

// pyScope answers which class a name means in a Python file, following the
// file's imports instead of asking for the only class of that name.
type pyScope struct {
	files    map[string]bool
	dirs     map[string]bool
	tops     map[string]bool        // names of top-level package directories
	modules  map[[2]string]pyModule // answers of module, by importer and spec
	byBase   map[string][]string    // "client.py" -> files with that base name
	bindings map[string][]pyBinding // by file
}

func newPyScope() *pyScope {
	return &pyScope{files: map[string]bool{}, dirs: map[string]bool{}, modules: map[[2]string]pyModule{}, byBase: map[string][]string{}, bindings: map[string][]pyBinding{}}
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
		t, found = s.lookup(user.Path, name, typesByName, maxPyReexports)
	} else {
		t, found = s.lookupIn(user.Path, strings.Split(qualifier, "."), name, typesByName, maxPyReexports)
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
	qualifier, name := splitCalleeQualifier(calleeName)
	if qualifier == "" {
		return pickPythonBareCall(caller, name, defsByName[name], funcsByName, s)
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
	return s.lookupIn(caller.Path, segs, name, funcsByName, maxPyReexports)
}

// pickPythonBareCall resolves `score(i)`. A bare Python name is one the file
// declares, one it imports, or a builtin: never a method (`print` is not
// Report.print), and never a function of another file it does not import. So
// the answer is pyResolved or pyElsewhere, and the name-based tiers, which
// guess by folder, are not asked.
func pickPythonBareCall(caller graph.Node, name string, defs []graph.Node, funcsByName map[string][]graph.Node, s *pyScope) (graph.Node, pyFound) {
	if hasPythonName(caller, parse.PropPyClassCalls, name) {
		// Code in class scope sees the methods defined above it.
		class := caller.Name
		if caller.Kind != parse.KindType {
			class = methodReceiver(caller)
		}
		for _, d := range defs {
			if d.Path == caller.Path && d.Kind == parse.KindMethod && methodReceiver(d) == class {
				return d, pyResolved
			}
		}
	}
	// The file's own function replaces a module-level import of the name, but
	// not one written inside the caller.
	if !hasPythonName(caller, parse.PropPyInnerImports, name) {
		for _, f := range funcsByName[name] {
			if f.Path == caller.Path {
				return f, pyResolved
			}
		}
	}
	if hasPythonName(caller, parse.PropPyLocals, name) {
		return graph.Node{}, pyElsewhere
	}
	f, found := s.lookupImported(caller.Path, name, funcsByName, maxPyReexports)
	if found != pyResolved {
		return graph.Node{}, pyElsewhere
	}
	return f, pyResolved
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

// lookup finds the class a bare name means in file.
func (s *pyScope) lookup(file, name string, typesByName map[string][]graph.Node, depth int) (graph.Node, pyFound) {
	for _, t := range typesByName[name] {
		if t.Path == file {
			return t, pyResolved
		}
	}
	return s.lookupImported(file, name, typesByName, depth)
}

// lookupImported is lookup without what file declares itself.
func (s *pyScope) lookupImported(file, name string, typesByName map[string][]graph.Node, depth int) (graph.Node, pyFound) {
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
		mod, found := s.module(file, b.mod)
		if found != pyResolved {
			c.add(graph.Node{}, found)
			continue
		}
		c.add(s.lookup(mod, b.name, typesByName, depth-1))
	}
	if c.seen {
		return c.result()
	}
	for _, b := range s.bindings[file] {
		if b.local != "*" {
			continue
		}
		if mod, found := s.module(file, b.mod); found == pyResolved {
			if t, found := s.lookup(mod, name, typesByName, depth-1); found == pyResolved {
				c.add(t, found)
			}
		}
	}
	return c.result()
}

// lookupIn finds the class name reached through a dotted qualifier written in
// file: a module (`client_mod.DbClient`, `libs.db.client.DbClient`) or an
// enclosing class (`Outer.Inner`).
func (s *pyScope) lookupIn(file string, qualifier []string, name string, typesByName map[string][]graph.Node, depth int) (graph.Node, pyFound) {
	if depth == 0 {
		return graph.Node{}, pyUnknown
	}
	var c pyChoice
	for _, b := range s.bindings[file] {
		if b.local != qualifier[0] {
			continue
		}
		mod, found := s.module(file, b.mod)
		// `from pkg import build` is what pkg/__init__.py calls build, when it
		// has one, and not the module pkg/build.py.
		object := false
		if b.name != "" && found == pyResolved {
			_, f := s.lookup(mod, b.name, typesByName, depth-1)
			object = f == pyResolved
		}
		spec := pyJoin(b.mod, append([]string{b.name}, qualifier[1:]...)...)
		if sub, f := s.module(file, spec); f == pyResolved && !object {
			c.add(s.lookup(sub, name, typesByName, depth-1))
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
		c.add(s.lookupIn(mod, append([]string{b.name}, qualifier[1:]...), name, typesByName, depth-1))
	}
	if c.seen {
		if t, found := c.result(); found != pyUnknown {
			return t, found
		}
	}
	if len(qualifier) == 1 {
		// Outer.Inner: both classes are declared in one file.
		if outer, found := s.lookup(file, qualifier[0], typesByName, depth-1); found == pyResolved && outer.Kind == parse.KindType {
			for _, t := range typesByName[name] {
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

// module maps a module spec written in importer to a repository file. A spec
// that names nothing in the repository is pyElsewhere.
func (s *pyScope) module(importer, spec string) (string, pyFound) {
	key := [2]string{importer, spec}
	m, ok := s.modules[key]
	if !ok {
		m.file, m.found = s.findModule(importer, spec)
		s.modules[key] = m
	}
	return m.file, m.found
}

func (s *pyScope) findModule(importer, spec string) (string, pyFound) {
	if f, ok := resolvePythonImport(path.Dir(importer), spec, s.files); ok && f != importer {
		return f, pyResolved
	}
	if strings.HasPrefix(spec, ".") {
		return "", pyUnknown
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
		return best, pyResolved
	}
	if tie || s.hasPackageDir(rel) {
		return "", pyUnknown
	}
	return "", pyElsewhere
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
