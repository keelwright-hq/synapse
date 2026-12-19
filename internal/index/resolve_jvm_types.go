package index

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// pickJVMType resolves a Java or Kotlin type_refs or supertypes entry to a
// repo type, following the language's own scoping instead of the
// one-name-in-the-repo rule other families use: a Store from java.util or a
// library must not link to an unrelated repo class named Store.
//
// A qualified name (`shop.util.Clock`, `Outer.Inner`) needs a top-level
// type of that name in package shop.util, or one nested in a type named
// Outer. A bare name tries, in order: the user's file; a single-type import
// (`import shop.store.Store`, or a nested `shop.Outer.Store`); the user's
// package (Java and Kotlin files alike, top-level types only); a wildcard
// import (`import shop.model.*`, `import shop.Outer.*`); and, for Kotlin,
// the user's directory when either file declares no package. Each tier
// must find exactly one type. Nested types inherited from a supertype and
// Kotlin import aliases are not resolved.
func pickJVMType(user graph.Node, ref string, typesByName map[string][]graph.Node, scope constScope) (graph.Node, bool) {
	qualifier, name := "", strings.TrimSpace(ref)
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		qualifier, name = name[:i], name[i+1:]
	}
	cands := typesByName[name]
	if len(cands) == 0 {
		return graph.Node{}, false
	}
	pkgOf := func(p string) string { return scope.jvmPkgs[p] }
	outerOf := func(c graph.Node) string { return c.Props[parse.PropOuterType] }
	// inPkg reports whether spec names pkg or something inside it.
	inPkg := func(spec, pkg string) bool { return pkg == "" || strings.HasPrefix(spec, pkg+".") }
	if qualifier != "" {
		last := qualifier
		if i := strings.LastIndexByte(last, '.'); i >= 0 {
			last = last[i+1:]
		}
		return onlyOne(cands, func(c graph.Node) bool {
			if outer := outerOf(c); outer != "" {
				return outer == last && (qualifier == outer || strings.HasSuffix(qualifier, "."+outer))
			}
			return pkgOf(c.Path) == qualifier
		})
	}

	userPkg := pkgOf(user.Path)
	userDir := filepath.ToSlash(filepath.Dir(user.Path))
	dirOf := func(p string) string { return filepath.ToSlash(filepath.Dir(p)) }
	tiers := []func(graph.Node) bool{
		func(c graph.Node) bool { return c.Path == user.Path },
		// import shop.store.Store; import shop.Outer.Inner
		func(c graph.Node) bool {
			pkg, outer := pkgOf(c.Path), outerOf(c)
			for _, spec := range scope.imports {
				switch {
				case outer != "":
					if inPkg(spec, pkg) && strings.HasSuffix(spec, "."+outer+"."+name) {
						return true
					}
				case pkg == "":
					if spec == name {
						return true
					}
				case spec == pkg+"."+name:
					return true
				}
			}
			return false
		},
		// Same package: top-level types only.
		func(c graph.Node) bool {
			if outerOf(c) != "" {
				return false
			}
			pkg := pkgOf(c.Path)
			if userPkg == "" && pkg == "" {
				return dirOf(c.Path) == userDir
			}
			return pkg == userPkg
		},
		// import shop.model.*; import shop.Outer.*
		func(c graph.Node) bool {
			pkg, outer := pkgOf(c.Path), outerOf(c)
			for _, spec := range scope.imports {
				if outer == "" && pkg != "" && spec == pkg {
					return true
				}
				if outer != "" && inPkg(spec, pkg) && (spec == outer || strings.HasSuffix(spec, "."+outer)) {
					return true
				}
			}
			return false
		},
		// Kotlin files without a package, side by side.
		func(c graph.Node) bool {
			return outerOf(c) == "" && isKotlinPath(user.Path) && (userPkg == "" || pkgOf(c.Path) == "") && dirOf(c.Path) == userDir
		},
	}
	for i, in := range tiers {
		// A single-type import of this name that matched no repo type
		// (`import java.util.List`, a library type) shadows the package
		// and wildcard tiers.
		if i == 2 && importsName(scope.imports, name) {
			return graph.Node{}, false
		}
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

// importsName reports a single-type import whose last part is name.
func importsName(imports []string, name string) bool {
	for _, spec := range imports {
		if spec == name || strings.HasSuffix(spec, "."+name) {
			return true
		}
	}
	return false
}
