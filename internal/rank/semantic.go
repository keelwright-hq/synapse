package rank

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/docs"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// CoChangeHit is one co_committed neighbor (SYN-21).
type CoChangeHit struct {
	ID       graph.NodeID `json:"id"`
	RepoURI  string       `json:"repo_uri,omitempty"`
	Path     string       `json:"path,omitempty"`
	Weight   float64      `json:"weight"`
	Support  int          `json:"support,omitempty"`
	EdgeFrom graph.NodeID `json:"from"`
	EdgeTo   graph.NodeID `json:"to"`
}

// CoChangeFileNode returns the file node CoChanges reads for seed (the seed
// itself, or the file that declares it), so callers can explain an empty or
// short result from the git stats recorded on that node.
func CoChangeFileNode(store graph.Store, seed string) (graph.Node, error) {
	id, err := ResolveSeed(store, seed)
	if err != nil {
		id = graph.NodeID("file:" + strings.TrimPrefix(seed, "file:"))
		if _, err2 := store.GetNode(id); err2 != nil {
			return graph.Node{}, err
		}
	}
	node, err := store.GetNode(id)
	if err != nil {
		return graph.Node{}, err
	}
	if node.Kind == parse.KindFile || node.Path == "" {
		return node, nil
	}
	fileID := graph.NodeID("file:" + node.Path)
	if rss, ok := store.(repoScopedStore); ok {
		repo := ""
		if u := propURI(node); u != "" {
			if parsed, perr := uri.Parse(u); perr == nil {
				repo = parsed.Repo
			}
		}
		if repo == "" {
			repo = rss.PinnedRepo(id)
		}
		if repo != "" {
			return rss.GetNodeInRepo(repo, fileID)
		}
	}
	return store.GetNode(fileID)
}

// CoChanges returns top co_committed neighbors for a seed path/symbol.
func CoChanges(store graph.Store, seed string, limit int) ([]CoChangeHit, error) {
	if limit <= 0 {
		limit = 20
	}
	id, err := ResolveSeed(store, seed)
	if err != nil {
		// Allow bare relative paths as file seeds.
		id = graph.NodeID("file:" + strings.TrimPrefix(seed, "file:"))
		if _, err2 := store.GetNode(id); err2 != nil {
			return nil, err
		}
	}
	node, _ := store.GetNode(id)
	fileID := id
	if node.Kind != parse.KindFile && node.Path != "" {
		fileID = graph.NodeID("file:" + node.Path)
	}
	rss, hasRSS := store.(repoScopedStore)
	seedRepo := ""
	if u := propURI(node); u != "" {
		if parsed, err := uri.Parse(u); err == nil {
			seedRepo = parsed.Repo
		}
	}
	if seedRepo == "" && hasRSS {
		seedRepo = rss.PinnedRepo(id)
	}
	var out, in []graph.Edge
	if hasRSS && seedRepo != "" {
		out, err = rss.OutEdgesInRepo(seedRepo, fileID, parse.EdgeCoCommitted)
		if err != nil {
			return nil, err
		}
		in, err = rss.InEdgesInRepo(seedRepo, fileID, parse.EdgeCoCommitted)
		if err != nil {
			return nil, err
		}
	} else {
		out, err = store.OutEdges(fileID, parse.EdgeCoCommitted)
		if err != nil {
			return nil, err
		}
		in, err = store.InEdges(fileID, parse.EdgeCoCommitted)
		if err != nil {
			return nil, err
		}
	}
	all := append(out, in...)
	hits := make([]CoChangeHit, 0, len(all))
	for _, e := range all {
		other := e.To
		otherRepo := ""
		if e.Props != nil {
			otherRepo = e.Props["to_repo"]
		}
		if other == fileID {
			other = e.From
			if e.Props != nil {
				otherRepo = e.Props["from_repo"]
			}
		}
		var on graph.Node
		if hasRSS && otherRepo != "" {
			on, err = rss.GetNodeInRepo(otherRepo, other)
		} else {
			on, err = store.GetNode(other)
		}
		if err != nil {
			continue
		}
		w, _ := strconv.ParseFloat(e.Props[parse.PropWeight], 64)
		sup, _ := strconv.Atoi(e.Props[parse.PropSupport])
		hits = append(hits, CoChangeHit{
			ID: other, Path: on.Path, Weight: w, Support: sup,
			RepoURI: propURI(on), EdgeFrom: e.From, EdgeTo: e.To,
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Weight > hits[j].Weight })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// HotPathHit is one observed_calls neighbor (SYN-21).
type HotPathHit struct {
	ID       graph.NodeID `json:"id"`
	RepoURI  string       `json:"repo_uri,omitempty"`
	Name     string       `json:"name,omitempty"`
	Count    int          `json:"count"`
	LastSeen string       `json:"last_seen,omitempty"`
	Dir      string       `json:"dir"` // out|in
}

// HotPaths returns observed_calls neighbors sorted by frequency.
func HotPaths(store graph.Store, seed string, limit int) ([]HotPathHit, error) {
	if limit <= 0 {
		limit = 20
	}
	id, err := ResolveSeed(store, seed)
	if err != nil {
		return nil, err
	}
	rss, hasRSS := store.(repoScopedStore)
	out, err := store.OutEdges(id, parse.EdgeObservedCalls)
	if err != nil {
		return nil, err
	}
	in, err := store.InEdges(id, parse.EdgeObservedCalls)
	if err != nil {
		return nil, err
	}
	var hits []HotPathHit
	for _, e := range out {
		var n graph.Node
		if hasRSS && e.Props != nil && e.Props["to_repo"] != "" {
			n, err = rss.GetNodeInRepo(e.Props["to_repo"], e.To)
		} else {
			n, err = store.GetNode(e.To)
		}
		if err != nil {
			continue
		}
		c, _ := strconv.Atoi(e.Props[parse.PropCount])
		hits = append(hits, HotPathHit{
			ID: n.ID, Name: n.Name, RepoURI: propURI(n), Count: c,
			LastSeen: e.Props[parse.PropLastSeen], Dir: "out",
		})
	}
	for _, e := range in {
		var n graph.Node
		if hasRSS && e.Props != nil && e.Props["from_repo"] != "" {
			n, err = rss.GetNodeInRepo(e.Props["from_repo"], e.From)
		} else {
			n, err = store.GetNode(e.From)
		}
		if err != nil {
			continue
		}
		c, _ := strconv.Atoi(e.Props[parse.PropCount])
		hits = append(hits, HotPathHit{
			ID: n.ID, Name: n.Name, RepoURI: propURI(n), Count: c,
			LastSeen: e.Props[parse.PropLastSeen], Dir: "in",
		})
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Count > hits[j].Count })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// DocHit is documentation tied to a symbol (SYN-21).
type DocHit struct {
	ID      graph.NodeID `json:"id"`
	RepoURI string       `json:"repo_uri,omitempty"`
	Kind    string       `json:"kind"`
	Name    string       `json:"name,omitempty"`
	Path    string       `json:"path,omitempty"`
	Snippet string       `json:"snippet,omitempty"`
	Line    int          `json:"line,omitempty"` // 1-based line in Path; text output prints path:line instead of the id
	Source  string       `json:"source"`         // edge|prop|text
}

// DocsForSymbol returns documenting nodes and/or PropDoc text for a symbol.
func DocsForSymbol(store graph.Store, seed string, root string, limit int) ([]DocHit, error) {
	return DocsForSymbolWithRoots(store, seed, root, nil, limit)
}

// DocsForSymbolWithRoots returns documenting nodes and/or PropDoc text for a symbol,
// resolving member repo roots when operating across a multi-repo workspace.
//
// The seed may also be a value instead of a name: a route path
// ("/api/v1/orders", "GET /api/v1/orders/{id}", a full URL) or a constant's
// string value. Docs then come from every route and constant carrying that
// value, plus Markdown files that contain it as text. A constant seed also
// finds Markdown that quotes its value without naming it.
func DocsForSymbolWithRoots(store graph.Store, seed string, root string, repoRoots map[string]string, limit int) ([]DocHit, error) {
	if limit <= 0 {
		limit = 20
	}
	opts := Options{RootDir: root, RepoRoots: repoRoots}
	literal := docLiteral(seed)
	var ids []graph.NodeID
	if literal != "" {
		// A path or value can name a route and constants at once; take all.
		routes, err := routeMatches(store, seed)
		if err != nil {
			return nil, err
		}
		consts, err := docConstantMatches(store, literal)
		if err != nil {
			return nil, err
		}
		for _, n := range append(routes, consts...) {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		id, err := ResolveSeed(store, seed)
		switch {
		case err == nil:
			ids = append(ids, id)
		case literal == "" || !errors.Is(err, graph.ErrNotFound):
			// An ambiguous name ("Foo.Bar", "my-service") keeps its ranked
			// candidates, and a store error stays an error.
			return nil, err
		}
		// A literal nothing in the graph carries: search Markdown text only.
	}
	var hits []DocHit
	seen := map[graph.NodeID]bool{}
	for _, id := range ids {
		node, err := store.GetNode(id)
		if err != nil {
			continue
		}
		if literal == "" && node.Kind == parse.KindConstant && docs.LinkableLiteral(node.Props[parse.PropConstValue]) {
			literal = node.Props[parse.PropConstValue]
		}
		found, err := docHitsFor(store, opts, id, node)
		if err != nil {
			return nil, err
		}
		for _, h := range found {
			if h.Source == "edge" {
				if seen[h.ID] {
					continue
				}
				seen[h.ID] = true
			}
			hits = append(hits, h)
		}
	}
	if literal != "" {
		for _, h := range docTextHits(store, opts, literal) {
			if seen[h.ID] {
				continue
			}
			seen[h.ID] = true
			hits = append(hits, h)
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	if len(hits) == 0 {
		if literal != "" {
			return nil, fmt.Errorf("%w: no docs for %s (no Markdown file contains %q)", graph.ErrNotFound, seed, literal)
		}
		return nil, fmt.Errorf("%w: no docs for %s", graph.ErrNotFound, seed)
	}
	return hits, nil
}

// docHitsFor returns the PropDoc text on node and the docs linked to it by
// documents edges.
func docHitsFor(store graph.Store, opts Options, id graph.NodeID, node graph.Node) ([]DocHit, error) {
	var hits []DocHit
	if doc := node.Props[parse.PropDoc]; doc != "" {
		hits = append(hits, DocHit{
			ID: id, Kind: node.Kind, Name: node.Name, Path: node.Path,
			RepoURI: propURI(node), Snippet: doc, Source: "prop",
		})
	}
	rss, hasRSS := store.(repoScopedStore)
	in, err := store.InEdges(id, parse.EdgeDocuments)
	if err != nil {
		return nil, err
	}
	for _, e := range in {
		var n graph.Node
		if hasRSS && e.Props != nil && e.Props["from_repo"] != "" {
			n, err = rss.GetNodeInRepo(e.Props["from_repo"], e.From)
		} else {
			n, err = store.GetNode(e.From)
		}
		if err != nil {
			continue
		}
		docRoot := rootForNode(opts, n)
		startLine := propInt(e.Props, "start_line")
		endLine := propInt(e.Props, "end_line")
		if startLine <= 0 || endLine <= 0 {
			startLine = propInt(n.Props, "start_line")
			endLine = propInt(n.Props, "end_line")
		}
		snippet := extractSnippet(docRoot, n, startLine, endLine)
		if snippet == "" {
			snippet = findDocMentionSnippet(docRoot, n.Path, node.Name, string(id))
		}
		hits = append(hits, DocHit{
			ID: n.ID, Kind: n.Kind, Name: n.Name, Path: n.Path,
			RepoURI: propURI(n), Snippet: snippet, Line: startLine, Source: "edge",
		})
	}
	return hits, nil
}

// docConstantMatches finds constants holding literal: the same string, or
// for a path the same route after normalizing parameters, as index-time
// linking does ("/api/widgets/{id}" finds a constant "/api/widgets/<int:id>").
func docConstantMatches(store graph.Store, literal string) ([]graph.Node, error) {
	var out []graph.Node
	err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindConstant && docs.MatchLiteral(n.Props[parse.PropConstValue], literal) {
			out = append(out, n)
		}
		return true
	})
	return out, err
}

// docLiteral returns the value a docs seed names by value: a route path
// (method dropped, query and fragment kept off) or a quoted or punctuated
// string such as "orders.created". It is "" for a plain identifier.
func docLiteral(seed string) string {
	q := strings.TrimSpace(seed)
	if strings.HasPrefix(q, uri.Scheme+"://") {
		return ""
	}
	if len(q) >= 2 && (q[0] == '"' || q[0] == '\'' || q[0] == '`') && q[len(q)-1] == q[0] {
		q = q[1 : len(q)-1]
	}
	if m, rest, found := strings.Cut(q, " "); found && isMethodWord(m) {
		q = strings.TrimSpace(rest)
	}
	if strings.HasPrefix(q, "http://") || strings.HasPrefix(q, "https://") {
		if u, err := url.Parse(q); err == nil && u.Path != "" {
			q = u.Path
		}
	}
	if strings.HasPrefix(q, "/") {
		if i := strings.IndexAny(q, "?#"); i > 0 {
			q = q[:i]
		}
	}
	if !docs.LinkableLiteral(q) {
		return ""
	}
	return q
}

// maxDocTextHits caps the Markdown files a text search returns.
const maxDocTextHits = 20

// docTextHits searches every indexed Markdown file for literal written as a
// token (quoted, in backticks, in a URL, or bare), and returns one hit per
// file with the first matching line. It covers docs that quote a value the
// index did not link, such as a path no indexed route or constant holds.
func docTextHits(store graph.Store, opts Options, literal string) []DocHit {
	var docNodes []graph.Node
	_ = store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindDoc && n.Path != "" {
			docNodes = append(docNodes, n)
		}
		return true
	})
	sort.Slice(docNodes, func(i, j int) bool {
		if docNodes[i].Path != docNodes[j].Path {
			return docNodes[i].Path < docNodes[j].Path
		}
		return propURI(docNodes[i]) < propURI(docNodes[j])
	})
	var hits []DocHit
	for _, n := range docNodes {
		rootDir := rootForNode(opts, n)
		if rootDir == "" {
			continue
		}
		line, text := findLiteralLine(filepath.Join(rootDir, filepath.FromSlash(n.Path)), literal)
		if line == 0 {
			continue
		}
		hits = append(hits, DocHit{
			ID: n.ID, Kind: n.Kind, Name: n.Name, Path: n.Path,
			RepoURI: propURI(n), Snippet: text, Line: line, Source: "text",
		})
		if len(hits) >= maxDocTextHits {
			break
		}
	}
	return hits
}

func findLiteralLine(full, literal string) (int, string) {
	f, err := os.Open(full)
	if err != nil {
		return 0, ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		text := sc.Text()
		// Paths compare after normalizing parameters, so only a value
		// can be ruled out with a plain substring test.
		if !strings.HasPrefix(literal, "/") && !strings.Contains(text, literal) {
			continue
		}
		for _, tok := range docs.LiteralTokens(text) {
			if docs.MatchLiteral(tok, literal) {
				return lineNo, strings.TrimSpace(text)
			}
		}
	}
	return 0, ""
}

func findDocMentionSnippet(rootDir, relPath, symName, symID string) string {
	if rootDir == "" || relPath == "" {
		return ""
	}
	full := filepath.Join(rootDir, filepath.FromSlash(relPath))
	f, err := os.Open(full)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	firstNonEmpty := ""
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if firstNonEmpty == "" {
			firstNonEmpty = line
		}
		if (symName != "" && strings.Contains(line, symName)) || (symID != "" && strings.Contains(line, symID)) {
			return line
		}
	}
	return firstNonEmpty
}

func propURI(n graph.Node) string {
	if n.Props == nil {
		return ""
	}
	return n.Props[uri.PropKey]
}
