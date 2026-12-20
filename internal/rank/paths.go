package rank

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/uri"
)

// PathMapper turns a member-relative path (the form stored in the graph) into
// a path a reader can open. A nil PathMapper keeps paths as stored.
type PathMapper func(repo, p string) string

// Map applies m, or returns p unchanged when m is nil.
func (m PathMapper) Map(repo, p string) string {
	if m == nil || p == "" {
		return p
	}
	return m(repo, p)
}

// WorkspacePaths returns a PathMapper that prefixes each member's path with
// the member's directory relative to base, so "Services/CatalogService.cs" in
// member webapp becomes "src/WebApp/Services/CatalogService.cs" when base is
// the workspace root. A member outside base gets its absolute directory. It
// returns nil when there are no member roots (a single-repo index, whose
// paths are already relative to its root).
func WorkspacePaths(base string, roots map[string]string) PathMapper {
	if len(roots) == 0 {
		return nil
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return nil
	}
	prefix := make(map[string]string, len(roots))
	for name, root := range roots {
		if root == "" {
			continue
		}
		absRoot, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(absBase, absRoot)
		switch {
		case err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)):
			prefix[name] = filepath.ToSlash(absRoot)
		case rel == ".":
			prefix[name] = ""
		default:
			prefix[name] = filepath.ToSlash(rel)
		}
	}
	return prefixMapper(prefix, "")
}

// AbsolutePaths returns a PathMapper that turns every path into an absolute
// one: under the member's root in a workspace, or under root for a
// single-repo index (roots empty). The MCP server uses it. In the eShop agent
// bench, agents given {"repo":"webapp","path":"src/WebApp/..."} read
// webapp/src/WebApp/...: they joined the member name to a root-relative path.
// An absolute path leaves nothing to join.
func AbsolutePaths(root string, roots map[string]string) PathMapper {
	prefix := make(map[string]string, len(roots))
	for name, r := range roots {
		if r == "" {
			continue
		}
		if abs, err := filepath.Abs(r); err == nil {
			prefix[name] = filepath.ToSlash(abs)
		}
	}
	def := ""
	if len(roots) == 0 && root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			def = filepath.ToSlash(abs)
		}
	}
	if len(prefix) == 0 && def == "" {
		return nil
	}
	return prefixMapper(prefix, def)
}

// prefixMapper joins a member's prefix (or def for a member not in prefix)
// to a relative path.
func prefixMapper(prefix map[string]string, def string) PathMapper {
	return func(repo, p string) string {
		pre, ok := prefix[repo]
		if !ok {
			pre = def
		}
		if pre == "" || path.IsAbs(p) {
			return p
		}
		return strings.TrimSuffix(pre, "/") + "/" + p
	}
}

// repoOfURI returns the member named by a repo:// URI, or "".
func repoOfURI(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := uri.Parse(raw); err == nil {
		return u.Repo
	}
	return ""
}

// MapPaths rewrites every file path in r with m.
func (r *ImpactResult) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for i := range r.Files {
		r.Files[i].Path = m.Map(r.Files[i].Repo, r.Files[i].Path)
	}
}

// MapPaths rewrites every hit path in r with m.
func (r *Result) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for i := range r.Hits {
		r.Hits[i].Path = m.Map(repoOfURI(r.Hits[i].RepoURI), r.Hits[i].Path)
	}
}

// MapPaths rewrites every candidate path in e with m.
func (e *AmbiguousError) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for i := range e.Candidates {
		e.Candidates[i].Path = m.Map(repoOfURI(e.Candidates[i].URI), e.Candidates[i].Path)
	}
}

// MapPaths rewrites every site path in r with m: the caller's file under its
// member, the route and handler files under the member they are in.
func (r *ServiceResult) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for i := range r.Services {
		l := &r.Services[i]
		for j := range l.Sites {
			st := &l.Sites[j]
			// The far end (route or handler) is in the linked member for
			// calls, in the queried member for callers.
			end := l.Repo
			if r.Direction != "calls" {
				end = r.Member
			}
			// Map turns "" into the member directory: leave empty fields
			// empty (a message site has no route file, an HTTP site no
			// handler file).
			for _, f := range []struct {
				repo string
				p    *string
			}{{st.Repo, &st.Path}, {end, &st.RouteFile}, {end, &st.HandlerFile}} {
				if *f.p != "" {
					*f.p = m.Map(f.repo, *f.p)
				}
			}
		}
	}
}
