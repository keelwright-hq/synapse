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
	return func(repo, p string) string {
		pre, ok := prefix[repo]
		if !ok || pre == "" || path.IsAbs(p) {
			return p
		}
		return pre + "/" + p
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
