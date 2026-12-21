package rank

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// DefaultEdgeWeights score adjacency by edge type (higher = closer / more relevant).
// Phase 3 families (git / runtime / docs) are explicit so they do not fall back to 0.3.
var DefaultEdgeWeights = map[graph.EdgeType]float64{
	parse.EdgeContains:      0.65,
	parse.EdgeCalls:         0.8,
	parse.EdgeTriggers:      0.75, // event sender → function it triggers
	parse.EdgeImplements:    0.9,
	parse.EdgeInherits:      0.85,
	parse.EdgeReferences:    0.6,
	parse.EdgeConsumes:      0.9,
	parse.EdgeImports:       0.5,
	parse.EdgeCoCommitted:   0.7,  // HISTORICAL co-change
	parse.EdgeObservedCalls: 0.85, // OBSERVED runtime
	parse.EdgeDocuments:     0.6,  // doc ↔ symbol
}

// Options configure neighborhood ranking.
type Options struct {
	Depth    int
	MaxNodes int
	Budget   int // max response characters; 0 = unlimited
	RootDir  string
	// RepoRoots maps logical repo:// names to filesystem roots (workspace mode).
	// When set, snippet extraction prefers the root for the node's repo_uri.
	RepoRoots map[string]string
	Weights   map[graph.EdgeType]float64
	// FamilyWeights optionally scale DefaultEdgeWeights by family (SYN-86).
	FamilyWeights map[EdgeFamily]float64
	// Explain attaches per-family score contributions on each hit (SYN-88).
	Explain bool
	// IncludeExternal lists unresolved symbol:<name> placeholders (builtins,
	// library calls, names the resolver could not bind) as hits. By default they
	// are left out and the seed's direct ones are named in Result.External.
	IncludeExternal bool
}

// ScorePart is one family's contribution to a hit score.
type ScorePart struct {
	Family EdgeFamily `json:"family"`
	Type   string     `json:"edge_type"`
	Weight float64    `json:"weight"`
	Dir    string     `json:"dir"`
}

// Hit is one ranked neighborhood entry.
type Hit struct {
	ID         graph.NodeID `json:"id"`
	RepoURI    string       `json:"repo_uri,omitempty"`
	Kind       string       `json:"kind"`
	Name       string       `json:"name,omitempty"`
	Path       string       `json:"path,omitempty"`
	Score      float64      `json:"score"`
	Depth      int          `json:"depth"`
	EdgeReason string       `json:"edge_reason,omitempty"`
	Explain    []ScorePart  `json:"explain,omitempty"`
	StartLine  int          `json:"start_line,omitempty"`
	EndLine    int          `json:"end_line,omitempty"`
	Snippet    string       `json:"snippet,omitempty"`
}

type repoScopedStore interface {
	PinnedRepo(id graph.NodeID) string
	GetNodeInRepo(repo string, id graph.NodeID) (graph.Node, error)
	OutEdgesInRepo(repo string, from graph.NodeID, edgeType graph.EdgeType) ([]graph.Edge, error)
	InEdgesInRepo(repo string, to graph.NodeID, edgeType graph.EdgeType) ([]graph.Edge, error)
}

// Result is a ranked neighborhood pack.
type Result struct {
	Seed      graph.NodeID `json:"seed"`
	Hits      []Hit        `json:"hits"`
	Truncated bool         `json:"truncated,omitempty"`
	// External names the unresolved calls and references the seed makes directly
	// (symbol:<name> placeholders such as fetch or append), sorted, when they are
	// not listed as hits.
	External []string `json:"external,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
}

// Neighborhood BFS-ranks nodes around seed with edge weights and optional budget.
func Neighborhood(store graph.Store, seed graph.NodeID, opts Options) (Result, error) {
	if opts.Depth <= 0 {
		opts.Depth = 2
	}
	if opts.MaxNodes <= 0 {
		opts.MaxNodes = 32
	}
	weights := opts.Weights
	if weights == nil && opts.FamilyWeights != nil {
		weights = WeightsFromFamilies(opts.FamilyWeights)
	}
	if weights == nil {
		weights = DefaultEdgeWeights
	}

	seedNode, err := store.GetNode(seed)
	if err != nil {
		return Result{}, err
	}

	rss, _ := store.(repoScopedStore)
	seedRepo := ""
	if rss != nil {
		seedRepo = rss.PinnedRepo(seed)
		if seedRepo == "" && seedNode.Props != nil {
			if u, perr := uri.Parse(seedNode.Props[uri.PropKey]); perr == nil {
				seedRepo = u.Repo
			}
		}
	}

	type nodeKey struct {
		repo string
		id   graph.NodeID
	}
	type item struct {
		repo    string
		id      graph.NodeID
		depth   int
		score   float64
		reason  string
		explain []ScorePart
	}
	seedItem := item{repo: seedRepo, id: seed, depth: 0, score: 1.0, reason: "seed"}
	queue := []item{seedItem}
	best := map[nodeKey]item{{repo: seedRepo, id: seed}: seedItem}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= opts.Depth {
			continue
		}
		// An unresolved symbol:<name> placeholder is shared by every call to that
		// name in the repo (append, len, fetch), so walking through it would list
		// unrelated callers. It is a leaf.
		if cur.depth > 0 && isPlaceholderID(cur.id) {
			continue
		}
		// Walking up to the enclosing file, module or package says where the
		// seed lives; walking back down would list everything else in that
		// file, which crowds out the code the seed is connected to.
		if cur.depth > 0 && cur.reason == "in:"+string(parse.EdgeContains) && isContainerID(cur.id) {
			continue
		}
		var (
			out []graph.Edge
			in  []graph.Edge
		)
		if rss != nil && cur.repo != "" {
			out, err = rss.OutEdgesInRepo(cur.repo, cur.id, "")
			if err != nil {
				return Result{}, err
			}
			in, err = rss.InEdgesInRepo(cur.repo, cur.id, "")
			if err != nil {
				return Result{}, err
			}
		} else {
			out, err = store.OutEdges(cur.id, "")
			if err != nil {
				return Result{}, err
			}
			in, err = store.InEdges(cur.id, "")
			if err != nil {
				return Result{}, err
			}
		}

		visit := func(e graph.Edge, dir string, neighbor graph.NodeID, neighborRepo string) {
			if neighborRepo == "" {
				neighborRepo = cur.repo
			}
			baseW := weights[e.Type]
			if baseW == 0 {
				baseW = 0.3
			}
			w := baseW * edgeSignalMultiplier(e.Props)
			if baseW <= 0.99 && w > 0.99 {
				w = 0.99
			}
			score := cur.score * w
			reason := fmt.Sprintf("%s:%s", dir, edgeLabel(e))
			var explain []ScorePart
			if opts.Explain {
				explain = append(append([]ScorePart{}, cur.explain...), ScorePart{
					Family: FamilyOf(e.Type),
					Type:   string(e.Type),
					Weight: w,
					Dir:    dir,
				})
			}
			nKey := nodeKey{repo: neighborRepo, id: neighbor}
			next := item{repo: neighborRepo, id: neighbor, depth: cur.depth + 1, score: score, reason: reason, explain: explain}
			if prev, ok := best[nKey]; ok {
				if next.score <= prev.score {
					return
				}
			}
			best[nKey] = next
			queue = append(queue, next)
		}

		for _, e := range out {
			toRepo := ""
			if e.Props != nil {
				toRepo = e.Props["to_repo"]
			}
			visit(e, "out", e.To, toRepo)
		}
		for _, e := range in {
			fromRepo := ""
			if e.Props != nil {
				fromRepo = e.Props["from_repo"]
			}
			visit(e, "in", e.From, fromRepo)
		}
	}

	hits := make([]Hit, 0, len(best))
	var external []string
	for _, it := range best {
		if it.depth > 0 && !opts.IncludeExternal && isPlaceholderID(it.id) {
			if it.depth == 1 {
				external = append(external, strings.TrimPrefix(string(it.id), "symbol:"))
			}
			continue
		}
		var node graph.Node
		if rss != nil && it.repo != "" {
			node, err = rss.GetNodeInRepo(it.repo, it.id)
		} else {
			node, err = store.GetNode(it.id)
		}
		if err != nil {
			if err == graph.ErrNotFound {
				continue
			}
			return Result{}, err
		}
		h := Hit{
			ID:         node.ID,
			RepoURI:    propURI(node),
			Kind:       node.Kind,
			Name:       node.Name,
			Path:       node.Path,
			Score:      it.score,
			Depth:      it.depth,
			EdgeReason: it.reason,
			Explain:    it.explain,
			StartLine:  propInt(node.Props, "start_line"),
			EndLine:    propInt(node.Props, "end_line"),
		}
		if node.Kind == parse.KindSymbol {
			h.Path = ""
		} else {
			h.Snippet = extractSnippet(rootForNode(opts, node), node, h.StartLine, h.EndLine)
		}
		hits = append(hits, h)
	}

	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Depth != hits[j].Depth {
			return hits[i].Depth < hits[j].Depth
		}
		iPlaceholder := hits[i].Kind == parse.KindSymbol || hits[i].Kind == parse.KindImport
		jPlaceholder := hits[j].Kind == parse.KindSymbol || hits[j].Kind == parse.KindImport
		if iPlaceholder != jPlaceholder {
			return !iPlaceholder
		}
		if hits[i].ID != hits[j].ID {
			return hits[i].ID < hits[j].ID
		}
		return hits[i].RepoURI < hits[j].RepoURI
	})

	hits = dropCoveredContainers(hits)
	out := Result{Seed: seedNode.ID, Hits: hits, External: uniqueSorted(external)}
	if len(out.Hits) > opts.MaxNodes {
		out.Hits = out.Hits[:opts.MaxNodes]
		out.Truncated = true
	}
	if opts.Budget > 0 {
		out.Hits, out.Truncated = PackBudget(out.Hits, opts.Budget)
	}
	return out, nil
}

func isPlaceholderID(id graph.NodeID) bool {
	return strings.HasPrefix(string(id), "symbol:")
}

func isContainerID(id graph.NodeID) bool {
	s := string(id)
	return strings.HasPrefix(s, "file:") || strings.HasPrefix(s, "module:") || strings.HasPrefix(s, "package:")
}

func isContainerKind(kind string) bool {
	return kind == parse.KindFile || kind == parse.KindModule || kind == parse.KindPackage
}

// dropCoveredContainers leaves out file, module and package hits whose file
// another hit already names: they repeat a path the reader has. The seed and
// containers of files no other hit names are kept.
func dropCoveredContainers(hits []Hit) []Hit {
	type fileKey struct{ repo, path string }
	repoOf := func(h Hit) string {
		if u, err := uri.Parse(h.RepoURI); err == nil {
			return u.Repo
		}
		return ""
	}
	covered := map[fileKey]bool{}
	for _, h := range hits {
		if h.Path != "" && (h.Depth == 0 || !isContainerKind(h.Kind)) {
			covered[fileKey{repoOf(h), h.Path}] = true
		}
	}
	out := hits[:0]
	for _, h := range hits {
		if h.Depth > 0 && isContainerKind(h.Kind) && covered[fileKey{repoOf(h), h.Path}] {
			continue
		}
		out = append(out, h)
	}
	return out
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	sort.Strings(in)
	out := in[:0]
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// PackBudget keeps hits in order until estimated character budget is exhausted.
func PackBudget(hits []Hit, budget int) ([]Hit, bool) {
	if budget <= 0 || len(hits) == 0 {
		return hits, false
	}
	var (
		used  int
		out   []Hit
		trunc bool
	)
	for _, h := range hits {
		cost := estimateChars(h)
		if used+cost > budget && len(out) > 0 {
			trunc = true
			break
		}
		if used+cost > budget && len(out) == 0 {
			// Always keep at least the first hit, truncated snippet.
			h.Snippet = truncate(h.Snippet, max(0, budget-80))
			out = append(out, h)
			trunc = true
			break
		}
		out = append(out, h)
		used += cost
	}
	if len(out) < len(hits) {
		trunc = true
	}
	return out, trunc
}

func estimateChars(h Hit) int {
	n := len(h.ID) + len(h.Kind) + len(h.Name) + len(h.Path) + len(h.EdgeReason) + len(h.Snippet) + 48
	return n
}

func truncate(s string, n int) string {
	if n < 0 {
		n = 0
	}
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func propInt(props map[string]string, key string) int {
	if props == nil {
		return 0
	}
	v, err := strconv.Atoi(props[key])
	if err != nil {
		return 0
	}
	return v
}

// edgeSignalMultiplier returns a log-scaled multiplier in [0.80, 1.40] based on
// per-edge weight, count, and support properties (1.0 when absent or equal to 1).
// When both weight and count/support are present, count/support reinforces weight
// rather than overwriting it.
func edgeSignalMultiplier(props map[string]string) float64 {
	if props == nil {
		return 1.0
	}
	var (
		weight, count, support float64
		hasWeight, hasCount    bool
	)
	if raw := props[parse.PropWeight]; raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			weight = v
			hasWeight = true
		}
	}
	if raw := props[parse.PropCount]; raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			count = v
			hasCount = true
		}
	}
	if raw := props[parse.PropSupport]; raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			support = v
		}
	}

	signal := 1.0
	switch {
	case hasWeight:
		signal = weight
		aux := count
		if support > aux {
			aux = support
		}
		if aux > 1.0 {
			signal *= 1.0 + 0.1*math.Log2(aux)
		}
	case hasCount:
		signal = count
	case support > 0:
		signal = support
	default:
		return 1.0
	}
	if signal <= 0 || signal == 1.0 {
		return 1.0
	}
	mult := 1.0 + 0.08*math.Log2(signal)
	if mult < 0.80 {
		return 0.80
	}
	if mult > 1.40 {
		return 1.40
	}
	return mult
}

func extractSnippet(root string, node graph.Node, start, end int) string {
	if node.Path == "" {
		return ""
	}
	path := node.Path
	if root != "" && !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if start > 0 && end >= start && start <= len(lines) {
		if end > len(lines) {
			end = len(lines)
		}
		return strings.Join(lines[start-1:end], "\n")
	}
	// Fallback: first line containing the symbol name.
	if node.Name == "" {
		return ""
	}
	for i, line := range lines {
		if strings.Contains(line, node.Name) {
			from := i
			to := i + 1
			if to > len(lines) {
				to = len(lines)
			}
			return strings.Join(lines[from:to], "\n")
		}
	}
	return ""
}

// ResolveSeed finds a node by exact Phase-1 ID, unique name, or canonical repo:// URI.
func ResolveSeed(store graph.Store, query string) (graph.NodeID, error) {
	if query == "" {
		return "", fmt.Errorf("rank: empty seed")
	}
	if strings.HasPrefix(query, uri.Scheme+"://") {
		n, err := store.GetNodeByURI(query)
		if err == nil {
			return n.ID, nil
		}
		if !errors.Is(err, graph.ErrNotFound) {
			return "", fmt.Errorf("symbol %q: %w", query, err)
		}
		return resolveUnsigned(store, query)
	}
	if n, err := store.GetNode(graph.NodeID(query)); err == nil {
		return n.ID, nil
	}
	if strings.Contains(query, "#") {
		return resolveUnsigned(store, query)
	}
	var (
		codeMatches []graph.Node
		defMatches  []graph.Node
		symMatches  []graph.Node
		// memberExact and memberSuffix hold declarations named by a
		// Type.Member query (see memberQuery).
		memberExact, memberSuffix []graph.Node
	)
	member, isMember := memberQuery(query)
	// Name lookup scans nodes until we know uniqueness (0/1) or ambiguity (≥2).
	// Real definition nodes take precedence over unresolved symbol/import placeholders,
	// and callable/type definitions take precedence over package/file containers.
	err := store.ForEachNode(func(n graph.Node) bool {
		if n.Name == query || string(n.ID) == query {
			switch n.Kind {
			case parse.KindSymbol, parse.KindImport:
				symMatches = append(symMatches, n)
			case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindOperation, parse.KindSchema, parse.KindConstant:
				codeMatches = append(codeMatches, n)
				defMatches = append(defMatches, n)
			default:
				defMatches = append(defMatches, n)
			}
		}
		if isMember {
			switch n.Kind {
			case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindConstant:
				frag := declFragment(n.ID)
				if frag == member {
					memberExact = append(memberExact, n)
				} else if strings.HasSuffix(frag, "."+member) {
					memberSuffix = append(memberSuffix, n)
				}
			}
		}
		return true
	})
	if err != nil {
		return "", err
	}
	matches := defMatches
	if len(matches) > 1 {
		// A C# type declared in the code wins over an external stub of the
		// same name (a member's stub for a type another member declares).
		if real := withoutExternalTypes(matches); len(real) > 0 {
			matches = real
		}
		if real := withoutExternalTypes(codeMatches); len(real) > 0 {
			codeMatches = real
		}
	}
	if len(matches) > 1 && len(codeMatches) == 1 {
		matches = codeMatches
	}
	if len(matches) > 1 {
		// A Swift type shares its name with its extensions and with the module
		// named after its file (Foo.swift). One type declaration wins over those.
		if decl, ok := uniqueTypeDeclaration(matches); ok {
			matches = []graph.Node{decl}
		}
	}
	if len(matches) == 0 {
		// "ITenantStore.Find", "Indexer.resolveTypeEdges", "(*Indexer).index",
		// "Store::save": a member named by its type. A nested type's member
		// ("Inner.run" for Outer.Inner.run) matches by suffix when nothing
		// matches exactly.
		matches = memberExact
		if len(matches) == 0 {
			matches = memberSuffix
		}
	}
	if len(matches) == 0 {
		// "eShop.WebAppComponents.Services.ICatalogService": a declaration
		// named with its namespace or package.
		if matches, err = qualifiedMatches(store, query); err != nil {
			return "", err
		}
	}
	if len(matches) == 0 {
		// "/api/orders", "post /api/orders/{id}", or a full URL: code routes.
		if matches, err = routeMatches(store, query); err != nil {
			return "", err
		}
	}
	if len(matches) == 0 {
		// "orders.created": the constant whose string value it is.
		if matches, err = constantValueMatches(store, query); err != nil {
			return "", err
		}
	}
	if len(matches) == 0 {
		matches = symMatches
	}
	if len(matches) > 1 {
		// Production code wins over tests and mocks when it is the only
		// production match.
		if prod := productionOnly(matches); len(prod) == 1 {
			matches = prod
		}
	}
	if len(matches) == 1 {
		if u := propURI(matches[0]); u != "" {
			_, _ = store.GetNodeByURI(u)
		}
		return matches[0].ID, nil
	}
	if len(matches) == 0 {
		return "", newNotFoundError(store, query)
	}
	return "", newAmbiguousError(query, matches)
}

// resolveUnsigned finds the one declaration whose repo:// URI or node ID is
// ref plus a parameter list: "repo://api/src/S.cs#method:S.Find" for
// "...#method:S.Find(string)". Overloads are an AmbiguousError; a ref that
// already has a parameter list, or matches nothing, is a NotFoundError.
func resolveUnsigned(store graph.Store, ref string) (graph.NodeID, error) {
	if !strings.Contains(ref, "(") {
		prefix := ref
		if u, err := uri.Normalize(ref); err == nil {
			prefix = u
		}
		prefix += "("
		var matches []graph.Node
		if err := store.ForEachNode(func(n graph.Node) bool {
			if strings.HasPrefix(string(n.ID), prefix) || strings.HasPrefix(propURI(n), prefix) {
				matches = append(matches, n)
			}
			return true
		}); err != nil {
			return "", err
		}
		if len(matches) > 1 {
			return "", newAmbiguousError(ref, matches)
		}
		if len(matches) == 1 {
			if u := propURI(matches[0]); u != "" {
				_, _ = store.GetNodeByURI(u) // pins the member in a workspace
			}
			return matches[0].ID, nil
		}
	}
	return "", newNotFoundError(store, ref)
}

// memberQuery turns a Type.Member seed into the form node IDs use after
// '#': "::" becomes ".", a Go method expression "(*T).M" or "(T).M" becomes
// "T.M", and a trailing "()" is dropped. It reports false for a query with
// no qualifier or one that looks like a path or URL.
func memberQuery(query string) (string, bool) {
	q := strings.TrimSpace(query)
	if q == "" || strings.ContainsAny(q, "/ #") {
		return "", false
	}
	q = strings.ReplaceAll(q, "::", ".")
	if strings.HasPrefix(q, "(") {
		if i := strings.Index(q, ")."); i > 0 {
			q = strings.TrimPrefix(q[1:i], "*") + q[i+1:]
		}
	}
	q = strings.TrimSuffix(q, "()")
	i := strings.LastIndexByte(q, '.')
	if i <= 0 || i == len(q)-1 {
		return "", false
	}
	return q, true
}

// declFragment returns the declaration part of a node ID, after '#' and
// without a parameter list: "ITenantStore.Find" for
// "method:src/ITenantStore.cs#ITenantStore.Find(string)".
func declFragment(id graph.NodeID) string {
	s := string(id)
	i := strings.LastIndexByte(s, '#')
	if i < 0 {
		return ""
	}
	s = s[i+1:]
	if j := strings.IndexByte(s, '('); j >= 0 {
		s = s[:j]
	}
	return s
}

// withoutExternalTypes drops external type stubs (props external=1).
func withoutExternalTypes(nodes []graph.Node) []graph.Node {
	out := make([]graph.Node, 0, len(nodes))
	for _, n := range nodes {
		if n.Kind == parse.KindType && n.Props[parse.PropExternal] == "1" {
			continue
		}
		out = append(out, n)
	}
	return out
}

// rootForNode picks the filesystem root for snippet extraction.
func rootForNode(opts Options, node graph.Node) string {
	if opts.RepoRoots != nil && node.Props != nil {
		if raw := node.Props[uri.PropKey]; raw != "" {
			if u, err := uri.Parse(raw); err == nil {
				if root, ok := opts.RepoRoots[u.Repo]; ok && root != "" {
					return root
				}
			}
		}
	}
	return opts.RootDir
}

// Search returns nodes whose name or id contains query, best match first,
// capped at limit (default 20). See SearchRanked.
func Search(store graph.Store, query string, limit int) ([]graph.Node, error) {
	nodes, _, err := SearchRanked(store, query, limit)
	return nodes, err
}

// SearchRanked returns nodes whose name or id contains query, best match
// first, capped at limit (default 20), and the number of matches before the
// cap. Order: a declaration named by a qualified query
// ("Ns.Type", "Type.Method"), an exact name, the same name in another case,
// a name that starts with query, a name that contains it (in any case), then
// an id that contains it. Within a tier, definitions come before members and
// containers, declarations before external type stubs, production code
// before tests and mocks, then by id.
func SearchRanked(store graph.Store, query string, limit int) ([]graph.Node, int, error) {
	if limit <= 0 {
		limit = 20
	}
	lower := strings.ToLower(query)
	type scored struct {
		n    graph.Node
		tier int
	}
	var out []scored
	seen := map[graph.NodeID]bool{}
	if query != "" {
		qual, err := qualifiedMatches(store, query)
		if err != nil {
			return nil, 0, err
		}
		if member, ok := memberQuery(query); ok {
			_ = store.ForEachNode(func(n graph.Node) bool {
				switch n.Kind {
				case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindConstant:
					if declFragment(n.ID) == member {
						qual = append(qual, n)
					}
				}
				return true
			})
		}
		for _, n := range qual {
			if !seen[n.ID] {
				seen[n.ID] = true
				out = append(out, scored{n, 0})
			}
		}
	}
	err := store.ForEachNode(func(n graph.Node) bool {
		if seen[n.ID] {
			return true
		}
		tier := -1
		switch {
		case query == "":
			tier = 6
		case n.Name == query:
			tier = 1
		case strings.EqualFold(n.Name, query):
			tier = 2
		case strings.HasPrefix(strings.ToLower(n.Name), lower):
			tier = 3
		case strings.Contains(strings.ToLower(n.Name), lower):
			tier = 4
		case strings.Contains(string(n.ID), query):
			tier = 5
		}
		if tier >= 0 {
			out = append(out, scored{n, tier})
		}
		return true
	})
	if err != nil {
		return nil, 0, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if ra, rb := kindRank(a.n.Kind), kindRank(b.n.Kind); ra != rb {
			return ra < rb
		}
		// A declaration in the code before an external type stub.
		if ea, eb := a.n.Props[parse.PropExternal] == "1", b.n.Props[parse.PropExternal] == "1"; ea != eb {
			return !ea
		}
		if ta, tb := isTestNode(a.n), isTestNode(b.n); ta != tb {
			return !ta
		}
		return a.n.ID < b.n.ID
	})
	total := len(out)
	if len(out) > limit {
		out = out[:limit]
	}
	nodes := make([]graph.Node, len(out))
	for i, s := range out {
		nodes[i] = s.n
	}
	return nodes, total, nil
}

// FindReferences returns nodes with an incoming edge of the given type (default calls).
func FindReferences(store graph.Store, target graph.NodeID, edgeType graph.EdgeType) ([]graph.Edge, error) {
	if edgeType == "" {
		edgeType = parse.EdgeCalls
	}
	edges, err := store.InEdges(target, edgeType)
	if err != nil || len(edges) > 0 || edgeType != parse.EdgeCalls {
		return edges, err
	}
	// Fallback for unlinked graphs (e.g. raw ParseFile fixtures): if target is the
	// unique function/method definition for its name, check incoming calls to symbol:<Name>.
	tn, err := store.GetNode(target)
	if err != nil || (tn.Kind != parse.KindFunction && tn.Kind != parse.KindMethod) || tn.Name == "" {
		return edges, nil
	}
	defCount := 0
	_ = store.ForEachNode(func(n graph.Node) bool {
		if (n.Kind == parse.KindFunction || n.Kind == parse.KindMethod) && n.Name == tn.Name {
			defCount++
			return defCount < 2
		}
		return true
	})
	if defCount != 1 {
		return edges, nil
	}
	symID := graph.NodeID("symbol:" + tn.Name)
	symEdges, err := store.InEdges(symID, edgeType)
	if err != nil {
		return edges, nil
	}
	return symEdges, nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// uniqueTypeDeclaration returns the single type declaration in matches when
// every other match is an extension of it, a file/module/package container, or
// one of its own constructors (a C# or Java constructor is a method named after
// its type, declared in the same file). Any other definition (a function, a
// second declaration) keeps it ambiguous.
func uniqueTypeDeclaration(matches []graph.Node) (graph.Node, bool) {
	var decl graph.Node
	found := 0
	var ctors []graph.Node
	for _, m := range matches {
		switch {
		case m.Kind == parse.KindType && m.Props[parse.PropExtension] == "":
			decl = m
			found++
		case m.Kind == parse.KindType, m.Kind == parse.KindModule, m.Kind == parse.KindFile, m.Kind == parse.KindPackage:
		case m.Kind == parse.KindMethod:
			ctors = append(ctors, m)
		default:
			return graph.Node{}, false
		}
	}
	if found != 1 {
		return graph.Node{}, false
	}
	for _, c := range ctors {
		if !isConstructorOf(c, decl) {
			return graph.Node{}, false
		}
	}
	return decl, true
}

// isConstructorOf reports whether method m is a constructor of type t:
// same repo, same file, same name, and t is its receiver
// (method:<path>#T.T(...)). In a workspace two members can hold the same path,
// so the repo from each node's repo:// URI must match too.
func isConstructorOf(m, t graph.Node) bool {
	if m.Path != t.Path || m.Name != t.Name || nodeRepo(m) != nodeRepo(t) {
		return false
	}
	return strings.HasPrefix(string(m.ID), fmt.Sprintf("method:%s#%s.%s(", t.Path, t.Name, t.Name))
}

// nodeRepo is the repo segment of n's repo:// URI, or "" for a single-repo
// graph without URIs.
func nodeRepo(n graph.Node) string {
	raw := propURI(n)
	if raw == "" {
		return ""
	}
	u, err := uri.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Repo
}
