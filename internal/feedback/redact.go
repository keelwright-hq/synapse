package feedback

import (
	"fmt"
	"path"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// redactor turns identifiers into stable placeholders (Type#3, ENV#4,
// member#2/…/File#41.cs) unless names are kept. A name gets the same
// placeholder everywhere in one report.
type redactor struct {
	names bool
	seen  map[string]map[string]int
}

func newRedactor(names bool) *redactor {
	return &redactor{names: names, seen: map[string]map[string]int{}}
}

func (r *redactor) id(class, name string) string {
	m := r.seen[class]
	if m == nil {
		m = map[string]int{}
		r.seen[class] = m
	}
	n, ok := m[name]
	if !ok {
		n = len(m) + 1
		m[name] = n
	}
	return fmt.Sprintf("%s#%d", class, n)
}

// id2 is id that keeps the name with --names.
func (r *redactor) id2(class, name string) string {
	if r.names {
		return name
	}
	return r.id(class, name)
}

func (r *redactor) member(name string) string {
	if r.names || name == "" {
		return name
	}
	return r.id("member", name)
}

func (r *redactor) env(name string) string {
	if r.names {
		return name
	}
	return r.id("ENV", strings.ToUpper(name))
}

func (r *redactor) host(name string) string {
	if r.names {
		return name
	}
	return r.id("host", name)
}

// file keeps the extension and how deep the file sits: member#2/…/File#41.cs.
func (r *redactor) file(member, p string) string {
	if r.names {
		if member == "" {
			return p
		}
		return member + "/" + p
	}
	ext := path.Ext(p)
	out := "File#" + strings.TrimPrefix(r.id("File", member+"/"+p), "File#") + ext
	if strings.Contains(p, "/") {
		out = "…/" + out
	}
	if member != "" {
		out = r.member(member) + "/" + out
	}
	return out
}

// symbol redacts a dotted name part by part: Type#3.Method#7.
func (r *redactor) symbol(name string, kind string) string {
	if r.names || name == "" {
		return name
	}
	parts := strings.Split(name, ".")
	for i, p := range parts {
		class := "Type"
		if i == len(parts)-1 {
			switch kind {
			case parse.KindMethod:
				class = "Method"
			case parse.KindFunction:
				class = "Func"
			case parse.KindModule, parse.KindFile:
				class = "Module"
			}
		}
		parts[i] = r.id(class, p)
	}
	return strings.Join(parts, ".")
}

// route keeps a path's shape: generic segments (api, v1) stay, parameters
// become {param} and other literals {seg}.
func (r *redactor) route(p string) string {
	if r.names {
		return p
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		switch {
		case s == "":
		case strings.HasPrefix(s, "{") || strings.HasPrefix(s, ":") || strings.HasPrefix(s, "<"):
			segs[i] = "{param}"
		case bind.GenericSegment(s):
		default:
			segs[i] = "{seg}"
		}
	}
	return "/" + strings.Join(segs, "/")
}

// list redacts each name with fn.
func (r *redactor) list(names []string, fn func(string) string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = fn(n)
	}
	return out
}
