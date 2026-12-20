package rank

import (
	"bufio"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// maxSiteCode caps the code text of one site, in bytes.
const maxSiteCode = 160

// siteVia is the edge a walk step followed and the node it stood on.
type siteVia struct {
	edge graph.Edge
	cur  repoNode
}

// site says where to look for the line of the use behind one step: in the
// reached symbol n for affected (it is the user), in the node the walk stood
// on for dependencies. in names that caller for dependencies, unless it is
// the seed itself.
func (sv *siteVia) site(dir, repo string, n graph.Node, seed graph.NodeID) (siteRef, string) {
	user, userRepo, used := n, repo, sv.cur.node
	in := ""
	if dir == "out" {
		user, userRepo, used = sv.cur.node, sv.cur.repo, n
		if user.ID != seed {
			in = symbolLabel(user)
		}
	}
	return siteRef{
		repo:   userRepo,
		path:   user.Path,
		start:  propInt(user.Props, "start_line"),
		end:    propInt(user.Props, "end_line"),
		tokens: siteTokens(sv.edge, used),
	}, in
}

// siteTokens are the names a use is written with, best first: for a
// triggers edge the message types and the sending call (Send, Publish),
// then the used symbol's own name.
func siteTokens(e graph.Edge, used graph.Node) []string {
	var out []string
	if e.Type == parse.EdgeTriggers {
		// event holds "IdentifiedCommand<CreateOrderCommand,bool>" or
		// "OrderPlaced"; via holds "send", "publish:inherited", "step".
		for _, t := range splitTop(e.Props["event"]) {
			if i := strings.IndexByte(t, '<'); i > 0 {
				t = t[:i]
			}
			out = append(out, t)
		}
		for _, t := range strings.Split(e.Props["via"], ",") {
			if i := strings.IndexByte(t, ':'); i >= 0 {
				t = t[:i]
			}
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, strings.ToUpper(t[:1])+t[1:])
			}
		}
	}
	name := used.Name
	if i := strings.IndexAny(name, "<("); i > 0 {
		name = name[:i]
	}
	if name != "" {
		out = append(out, name)
	}
	return out
}

// AddSites fills At and Code on every symbol whose use can be found in its
// file: the first line in the using declaration that names the used symbol
// (or, for a message, its type or the Send/Publish call). abs maps a
// member-relative path to one that can be opened; nil opens paths as they
// are. Symbols whose file cannot be read, or whose use is not written by
// name (a call through a delegate), keep only Line.
func (r *ImpactResult) AddSites(abs PathMapper) {
	files := map[string][]string{}
	read := func(p string) []string {
		if lines, ok := files[p]; ok {
			return lines
		}
		var lines []string
		if f, err := os.Open(p); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				lines = append(lines, sc.Text())
			}
			f.Close()
		}
		files[p] = lines
		return lines
	}
	for i := range r.Files {
		for j := range r.Files[i].Symbols {
			sym := &r.Files[i].Symbols[j]
			st := sym.site
			if st.path == "" || st.start <= 0 || len(st.tokens) == 0 {
				continue
			}
			lines := read(abs.Map(st.repo, st.path))
			if at, code := findSite(lines, st.start, st.end, st.tokens); at > 0 {
				sym.At, sym.Code = at, code
			}
		}
	}
}

// findSite returns the first line in [start, end] (1-based) that names one
// of tokens as a whole word, trying tokens in order, skipping comment lines.
func findSite(lines []string, start, end int, tokens []string) (int, string) {
	if end < start || end > len(lines) {
		end = len(lines)
	}
	for _, tok := range tokens {
		for ln := start; ln <= end; ln++ {
			text := strings.TrimSpace(lines[ln-1])
			if isCommentLine(text) || !containsWord(text, tok) {
				continue
			}
			return ln, clip(text, maxSiteCode)
		}
	}
	return 0, ""
}

func isCommentLine(t string) bool {
	for _, p := range []string{"//", "/*", "*", "#", "--", ";"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func containsWord(s, w string) bool {
	if w == "" {
		return false
	}
	for i := 0; ; {
		k := strings.Index(s[i:], w)
		if k < 0 {
			return false
		}
		k += i
		end := k + len(w)
		if (k == 0 || !isIdentByte(s[k-1])) && (end == len(s) || !isIdentByte(s[end])) {
			return true
		}
		i = k + 1
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// splitTop splits a comma-separated list at the commas outside <...>.
func splitTop(v string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i <= len(v); i++ {
		if i < len(v) {
			switch v[i] {
			case '<':
				depth++
				continue
			case '>':
				depth--
				continue
			case ',':
				if depth > 0 {
					continue
				}
			default:
				continue
			}
		}
		if t := strings.TrimSpace(v[start:i]); t != "" {
			out = append(out, t)
		}
		start = i + 1
	}
	return out
}
