package index

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// constScope is what pickConstant needs beyond the candidates: the user
// file's imports and the Go package names by directory.
type constScope struct {
	imports []string
	goPkgs  goPackageNames
	// goFuncs holds the repository's Go functions by name, for a function
	// used as a value (pickGoFuncValue).
	goFuncs map[string][]graph.Node
	// jvmPkgs holds the package each Java or Kotlin file declares, by path.
	jvmPkgs map[string]string
	// cs holds C# namespaces and usings, to pick among same-named types.
	cs *csNameScope
	// py holds Python imports, to pick among same-named classes.
	py *pyScope
}

// pickGoFuncValue resolves a Go const_refs entry that names a function
// rather than a constant: a function used as a value (`ExtractSource:
// extractClojure`, `http.HandleFunc("/", handler)`, `run := worker.Start`).
// A bare name resolves to the one function of that name in the user's
// directory; pkg.Name to the one in a directory of package pkg. Methods
// used as values (`idx.handle`) are not resolved.
func pickGoFuncValue(user graph.Node, ref string, scope constScope) (graph.Node, bool) {
	if ref == "" || len(scope.goFuncs) == 0 || !strings.EqualFold(filepath.Ext(user.Path), ".go") {
		return graph.Node{}, false
	}
	qualifier, name := "", ref
	if i := strings.LastIndexByte(ref, '.'); i >= 0 {
		qualifier, name = ref[:i], ref[i+1:]
	}
	if strings.Contains(qualifier, ".") {
		return graph.Node{}, false
	}
	userDir := filepath.ToSlash(filepath.Dir(user.Path))
	return onlyOne(scope.goFuncs[name], func(c graph.Node) bool {
		if c.ID == user.ID {
			return false
		}
		dir := filepath.ToSlash(filepath.Dir(c.Path))
		if qualifier == "" {
			return dir == userDir
		}
		return dir != userDir && scope.goPkgs.named(dir, qualifier)
	})
}

// goPackageNames maps a Go directory (slash-separated, repo-relative) to the
// package names its files declare.
type goPackageNames map[string]map[string]bool

func (g goPackageNames) add(dir, name string) {
	if g[dir] == nil {
		g[dir] = map[string]bool{}
	}
	g[dir][name] = true
}

// has reports a file in dir declaring package name.
func (g goPackageNames) has(dir, name string) bool {
	return name != "" && g[dir][name]
}

// named reports whether a pkg.Name qualifier can name dir: the directory's
// own name (what import aliases are rewritten to) or a package declared there.
func (g goPackageNames) named(dir, qualifier string) bool {
	return filepath.Base(dir) == qualifier || g.has(dir, qualifier)
}

// pickMemberConstant resolves a C#, Java or Kotlin constant use.
//
// A qualified use (`Topics.OrderCreated`) needs a constant of that name
// declared by a type named like the qualifier's last part. A bare use
// (`ORDER_CREATED`) tries, in order: the user's own type (or a partial of
// it), the same file (Kotlin), then a constant brought in by the file's imports
// (`import static shop.Topics.*`, `using static Shop.Topics;`, a Kotlin
// import of the constant or its object) or a Kotlin top-level constant in
// the same directory. Each step must find exactly one constant.
func pickMemberConstant(user graph.Node, qualifier string, cands []graph.Node, imports []string) (graph.Node, bool) {
	if qualifier != "" {
		q := qualifier
		if i := strings.LastIndexByte(q, '.'); i >= 0 {
			q = q[i+1:]
		}
		return onlyOne(cands, func(c graph.Node) bool { return c.Props[parse.PropConstContainer] == q })
	}
	own := methodReceiver(user)
	if user.Kind == parse.KindType {
		own = user.Name
	}
	userDir := filepath.ToSlash(filepath.Dir(user.Path))
	tiers := []func(graph.Node) bool{
		func(c graph.Node) bool { return own != "" && c.Props[parse.PropConstContainer] == own },
		// Same file, Kotlin only: a companion object's method sees the outer
		// class's constants, and a file's top-level constants. In C# and Java
		// a bare name in another type of the same file is that type's own
		// member far more often (a property named like a constant).
		func(c graph.Node) bool { return c.Path == user.Path && isKotlinPath(user.Path) },
		func(c graph.Node) bool {
			container := c.Props[parse.PropConstContainer]
			if container == "" && filepath.ToSlash(filepath.Dir(c.Path)) == userDir && languageFamily(c.Path) == languageFamily(user.Path) {
				return true
			}
			for _, imp := range imports {
				if importNamesConstant(imp, container, c.Name) {
					return true
				}
			}
			return false
		},
	}
	for _, in := range tiers {
		var hit []graph.Node
		for _, c := range cands {
			if in(c) {
				hit = append(hit, c)
			}
		}
		if len(hit) == 1 {
			return hit[0], true
		}
		if len(hit) > 1 {
			return graph.Node{}, false
		}
	}
	return graph.Node{}, false
}

// importNamesConstant reports whether an import spec (wildcards already
// trimmed by the extractors) brings constant name of container into scope:
// `shop.Topics` or `shop.Topics.ORDER_CREATED`, or `shop.ORDER_CREATED` for
// a Kotlin top-level constant.
func importNamesConstant(spec, container, name string) bool {
	spec = strings.TrimSpace(strings.TrimSuffix(spec, ".*"))
	if container == "" {
		return spec == name || strings.HasSuffix(spec, "."+name)
	}
	for _, s := range []string{container, container + "." + name} {
		if spec == s || strings.HasSuffix(spec, "."+s) {
			return true
		}
	}
	return false
}

func onlyOne(cands []graph.Node, keep func(graph.Node) bool) (graph.Node, bool) {
	var hit []graph.Node
	for _, c := range cands {
		if keep(c) {
			hit = append(hit, c)
		}
	}
	if len(hit) != 1 {
		return graph.Node{}, false
	}
	return hit[0], true
}

func isKotlinPath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".kt", ".kts":
		return true
	}
	return false
}

// pickGoType resolves one Go type_refs entry. A bare name resolves to the
// one type of that name in the user's directory (its package). pkg.Name
// resolves to the one type of that name in another directory that package
// pkg can name and that the user's file imports by path. Same-named types
// elsewhere in the repository are never picked. A package-level declaration
// using a type of its own package says nothing about impact and is skipped.
func pickGoType(user graph.Node, ref string, typesByName map[string][]graph.Node, scope constScope) (graph.Node, bool) {
	qualifier, name := "", ref
	if i := strings.LastIndexByte(ref, '.'); i >= 0 {
		qualifier, name = ref[:i], ref[i+1:]
	}
	if name == "" || strings.Contains(qualifier, ".") {
		return graph.Node{}, false
	}
	userDir := filepath.ToSlash(filepath.Dir(user.Path))
	if qualifier == "" && user.Kind == parse.KindPackage {
		return graph.Node{}, false
	}
	return onlyOne(typesByName[name], func(c graph.Node) bool {
		if c.ID == user.ID || !strings.EqualFold(filepath.Ext(c.Path), ".go") {
			return false
		}
		dir := filepath.ToSlash(filepath.Dir(c.Path))
		if qualifier == "" {
			return dir == userDir
		}
		return dir != userDir && scope.goPkgs.named(dir, qualifier) && goImportsDir(scope.imports, dir, scope.goPkgs)
	})
}

// goImportsDir reports whether one of a Go file's import paths names the
// repository directory dir. An import path names the longest Go directory
// of the repository (goPkgs) that is a suffix of it, so
// example.com/shop/internal/model names internal/model and not a model/
// folder at the root. A major-version suffix on the import path is ignored.
func goImportsDir(imports []string, dir string, goPkgs goPackageNames) bool {
	if dir == "." || dir == "" {
		return false
	}
	for _, imp := range imports {
		if goImportedDir(imp, goPkgs) == dir {
			return true
		}
	}
	return false
}

// goImportedDir returns the longest Go directory of the repository that an
// import path ends in, or "" when none does.
func goImportedDir(imp string, goPkgs goPackageNames) string {
	imp = strings.Trim(strings.TrimSpace(imp), "\"`")
	for {
		segs := strings.Split(imp, "/")
		for k := 0; k < len(segs); k++ {
			if cand := strings.Join(segs[k:], "/"); goPkgs[cand] != nil {
				return cand
			}
		}
		i := strings.LastIndexByte(imp, '/')
		if i < 0 || !isGoMajorVersionSeg(imp[i+1:]) {
			return ""
		}
		imp = imp[:i]
	}
}

func isGoMajorVersionSeg(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, r := range s[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
