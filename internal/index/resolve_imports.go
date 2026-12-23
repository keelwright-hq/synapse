package index

import (
	"log/slog"
	"path"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// resolveImports links each module's local imports to the imported file's
// module with an imports edge (module -> module), next to the unresolved
// import:<spec> placeholder the parser records. It covers relative JS/TS
// specifiers (./x, ../x, ./x.js for x.ts, directory index files) and Python
// relative and repo-local absolute imports (including a src/ layout). A
// Python `from pkg import mod` links to pkg/mod.py as well as to pkg.
// Clojure requires resolve by namespace (app.db-util -> app/db_util.clj
// under any source root). Package imports (react, fastapi) and path aliases
// are left unresolved.
func (idx *Indexer) resolveImports(log *slog.Logger) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	files := map[string]bool{}
	modules := map[graph.NodeID]bool{}
	var imports []graph.Node
	pyBindings := map[string][]pyBinding{} // by file
	declared := map[[2]string]bool{}       // file and name of each declaration in a package __init__.py
	err := idx.store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFile:
			if n.Path != "" {
				files[n.Path] = true
			}
		case parse.KindModule:
			modules[n.ID] = true
			if b := pyImportBindings(n); len(b) > 0 {
				pyBindings[n.Path] = b
			}
		case parse.KindFunction, parse.KindType, parse.KindConstant:
			if path.Base(n.Path) == "__init__.py" {
				declared[[2]string{n.Path, n.Name}] = true
			}
		case parse.KindImport:
			if n.Path != "" && n.Name != "" {
				imports = append(imports, n)
			}
		}
		return true
	})
	if err != nil {
		return err
	}

	cljNS := clojureNamespaceFiles(files)
	desired := map[graph.NodeID]map[graph.NodeID]string{}
	for _, imp := range imports {
		target, ok := resolveImportPath(imp.Path, imp.Name, files)
		if isClojurePath(imp.Path) {
			target, ok = resolveClojureImport(imp.Path, imp.Name, cljNS)
		}
		if !ok || target == imp.Path {
			continue
		}
		from, to := graph.NodeID("module:"+imp.Path), graph.NodeID("module:"+target)
		if !modules[from] || !modules[to] {
			continue
		}
		if desired[from] == nil {
			desired[from] = map[graph.NodeID]string{}
		}
		desired[from][to] = imp.Name
	}
	for file, bindings := range pyBindings {
		from := graph.NodeID("module:" + file)
		for _, b := range bindings {
			target, ok := pySubmodule(file, b, files, pyBindings, declared)
			to := graph.NodeID("module:" + target)
			if !ok || target == file || !modules[to] {
				continue
			}
			if desired[from] == nil {
				desired[from] = map[graph.NodeID]string{}
			}
			if _, done := desired[from][to]; !done {
				desired[from][to] = pyJoin(b.mod, b.name)
			}
		}
	}

	ids := make([]graph.NodeID, 0, len(modules))
	for id := range modules {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	linked := 0
	for _, from := range ids {
		existing, err := idx.store.OutEdges(from, parse.EdgeImports)
		if err != nil {
			return err
		}
		for _, e := range existing {
			// Only module->module edges are ours; import placeholders stay.
			if strings.HasPrefix(string(e.To), "module:") {
				if _, keep := desired[from][e.To]; !keep {
					if err := idx.store.DeleteEdge(e.From, e.To, e.Type); err != nil && err != graph.ErrNotFound {
						return err
					}
				}
			}
		}
		targets := make([]graph.NodeID, 0, len(desired[from]))
		for to := range desired[from] {
			targets = append(targets, to)
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
		for _, to := range targets {
			if err := idx.store.PutEdge(graph.Edge{
				From: from, To: to, Type: parse.EdgeImports,
				Props: map[string]string{parse.PropProvenance: parse.ProvenanceExtracted, "spec": desired[from][to]},
			}); err != nil {
				return err
			}
			linked++
		}
	}
	log.Info("index resolved imports", "count", linked)
	return nil
}

// resolveImportPath maps an import specifier written in importer to an indexed
// repo-relative file path.
func resolveImportPath(importer, spec string, files map[string]bool) (string, bool) {
	dir := path.Dir(importer)
	switch path.Ext(importer) {
	case ".py":
		return resolvePythonImport(dir, spec, files)
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") && spec != "." && spec != ".." {
			return "", false
		}
		base := path.Clean(path.Join(dir, spec))
		cands := []string{base}
		// TS ESM imports name the emitted file: ./http.js -> ./http.ts,
		// ./x.mjs -> ./x.mts, ./x.cjs -> ./x.cts.
		if ext := path.Ext(base); ext != "" {
			stem := strings.TrimSuffix(base, ext)
			emitted := map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}
			for _, src := range emitted[ext] {
				cands = append(cands, stem+src)
			}
		}
		for _, ext := range []string{".js", ".ts", ".tsx", ".jsx", ".mjs", ".cjs", ".mts", ".cts"} {
			cands = append(cands, base+ext)
		}
		for _, ext := range []string{".ts", ".tsx", ".js", ".jsx"} {
			cands = append(cands, base+"/index"+ext)
		}
		for _, c := range cands {
			if files[c] {
				return c, true
			}
		}
	}
	return "", false
}

func resolvePythonImport(dir, spec string, files map[string]bool) (string, bool) {
	if found := pythonImportCandidates(dir, spec, files); len(found) > 0 {
		return found[0], true
	}
	return "", false
}

// pythonImportCandidates lists every file resolvePythonImport could answer
// with, best first. An absolute import has more than one when a folder nearer
// the importer holds a file of the same name.
func pythonImportCandidates(dir, spec string, files map[string]bool) []string {
	var bases []string
	if strings.HasPrefix(spec, ".") {
		dots := len(spec) - len(strings.TrimLeft(spec, "."))
		d := dir
		for i := 1; i < dots; i++ {
			d = path.Dir(d)
		}
		rest := strings.TrimLeft(spec, ".")
		if rest == "" {
			bases = append(bases, d)
		} else {
			bases = append(bases, path.Join(d, strings.ReplaceAll(rest, ".", "/")))
		}
	} else {
		// An absolute import is relative to the project's package root, which
		// may be nested (svc/src/app/x.py imports `app.models`): try each
		// ancestor of the importing file, closest first, then a src/ layout.
		mod := strings.ReplaceAll(spec, ".", "/")
		for d := dir; ; d = path.Dir(d) {
			if d == "." || d == "/" || d == "" {
				bases = append(bases, mod, path.Join("src", mod))
				break
			}
			bases = append(bases, path.Join(d, mod))
		}
	}
	var found []string
	for _, b := range bases {
		for _, c := range []string{b + ".py", b + "/__init__.py"} {
			if files[c] {
				found = append(found, c)
			}
		}
	}
	return found
}

// pySubmodule returns the file of the module that `from pkg import mod`
// imports, when the name is a module of pkg. A name that pkg/__init__.py
// declares, or imports from somewhere else, is that object and not the
// module, as in Python; a name __init__.py sets by plain assignment is not
// seen and still counts as the module.
func pySubmodule(importer string, b pyBinding, files map[string]bool, bindings map[string][]pyBinding, declared map[[2]string]bool) (string, bool) {
	if b.name == "" || b.name == "*" {
		return "", false
	}
	pkg, ok := resolvePythonImport(path.Dir(importer), b.mod, files)
	if !ok {
		// A package without __init__.py.
		return resolvePythonImport(path.Dir(importer), pyJoin(b.mod, b.name), files)
	}
	if path.Base(pkg) != "__init__.py" {
		return "", false // a name in a plain module
	}
	base := path.Join(path.Dir(pkg), b.name)
	target := base + ".py"
	if !files[target] {
		if target = base + "/__init__.py"; !files[target] {
			return "", false
		}
	}
	if pkg == importer {
		return target, true // `from . import mod` in the package itself
	}
	if declared[[2]string{pkg, b.name}] {
		return "", false
	}
	for _, own := range bindings[pkg] {
		if own.local != b.name {
			continue
		}
		// `from . import mod` or `import pkg.mod as mod` in __init__.py binds
		// the module itself.
		f, ok := resolvePythonImport(path.Dir(pkg), own.mod, files)
		if !ok || !(f == pkg && own.name == b.name || f == target && own.name == "") {
			return "", false
		}
	}
	return target, true
}

func isClojurePath(p string) bool {
	switch path.Ext(p) {
	case ".clj", ".cljc", ".cljs":
		return true
	}
	return false
}

// clojureNamespaceFiles maps each namespace a Clojure file could hold to the
// files that could hold it: src/app/db_util.clj -> app.db-util, db-util and
// src.app.db-util (the source root is not known, so every suffix counts).
func clojureNamespaceFiles(files map[string]bool) map[string][]string {
	out := map[string][]string{}
	for f := range files {
		if !isClojurePath(f) {
			continue
		}
		parts := strings.Split(strings.TrimSuffix(f, path.Ext(f)), "/")
		for i := range parts {
			ns := strings.ReplaceAll(strings.Join(parts[i:], "."), "_", "-")
			out[ns] = append(out[ns], f)
		}
	}
	for ns := range out {
		sort.Strings(out[ns])
	}
	return out
}

// resolveClojureImport picks the file of a required namespace: the only
// candidate, else the one with the importer's extension (.cljs requiring a
// namespace that has both a .clj and a .cljs file), else a .cljc file.
func resolveClojureImport(importer, ns string, byNS map[string][]string) (string, bool) {
	cands := byNS[ns]
	if len(cands) == 1 {
		return cands[0], true
	}
	for _, ext := range []string{path.Ext(importer), ".cljc"} {
		var hit []string
		for _, c := range cands {
			if path.Ext(c) == ext {
				hit = append(hit, c)
			}
		}
		if len(hit) == 1 {
			return hit[0], true
		}
	}
	return "", false
}
