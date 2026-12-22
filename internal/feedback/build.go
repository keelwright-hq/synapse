package feedback

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// Format names the report layout; bump it when a field changes meaning.
const Format = "synapse.feedback.coverage/1"

// manyImplementers is the number of implements edges above which a contract
// operation is flagged (precision hint).
const manyImplementers = 3

// abstractLangs are the languages whose interface and abstract methods the
// extractors mark (type_kind, modifiers, requirement).
var abstractLangs = []string{"clojure", "csharp", "swift"}

var langLabels = map[string]string{
	"go": "Go", "javascript": "JS", "jsx": "JSX", "typescript": "TS", "tsx": "TSX",
	"python": "Python", "swift": "Swift", "java": "Java", "kotlin": "Kotlin",
	"ruby": "Ruby", "php": "PHP", "c": "C", "cpp": "C++", "csharp": "C#", "clojure": "Clojure",
}

func langLabel(lang string) string {
	if l, ok := langLabels[lang]; ok {
		return l
	}
	if lang == "" {
		return "other"
	}
	return lang
}

// route is a code route of one member.
type route struct {
	node   graph.Node
	member string
	method string
	path   string
	test   bool
	fold   bool
}

type builder struct {
	o       Options
	r       *redactor
	reg     *parse.Registry
	max     int
	roots   map[string]string
	declEnv map[string]string // upper-case env -> declaring member
	routes  map[string][]route
	callers map[string][]graph.Node
	rep     *Report
	// typeNames counts non-external type declarations by name per member.
	typeNames map[string]map[string][]graph.Node
	calls     []clientCall
	// hintCounts counts precision hints by kind, listed or not.
	hintCounts map[string]int
	// envs are the env var names each member's code reads (env_reads and
	// settings aliases); aliases map a settings field to its env var.
	envs    map[string]map[string]bool
	aliases map[string]map[string][]string
}

// Build reads the graph and returns the coverage report.
func Build(o Options) (*Report, error) {
	b := &builder{
		o: o, r: newRedactor(o.Names), reg: parse.NewRegistry(), max: o.MaxCards,
		roots: map[string]string{}, declEnv: map[string]string{},
		routes: map[string][]route{}, callers: map[string][]graph.Node{},
		typeNames: map[string]map[string][]graph.Node{},
		envs:      map[string]map[string]bool{}, aliases: map[string]map[string][]string{},
	}
	if b.max <= 0 {
		b.max = 25
	}
	b.rep = &Report{Header: Header{
		Format: Format, Version: o.Version, Commit: o.Commit, OS: o.OS, Arch: o.Arch,
		Date: o.Date, Mode: o.Mode, Members: len(o.Members), Names: o.Names, Snippets: o.Snippets,
	}}
	for _, m := range o.Members {
		b.roots[m.Name] = m.Root
		for _, env := range m.BaseEnv {
			b.declEnv[strings.ToUpper(env)] = m.Name
		}
	}
	for _, m := range o.Members {
		mr, err := b.member(m)
		if err != nil {
			return nil, fmt.Errorf("feedback: member %s: %w", m.Name, err)
		}
		b.rep.Members = append(b.rep.Members, mr)
	}
	if err := b.http(); err != nil {
		return nil, fmt.Errorf("feedback: http: %w", err)
	}
	if o.UsageOmitted {
		b.rep.UsageOmitted = true
	} else {
		b.rep.Usage = usageReport(o.Usage, o.UsageFiles)
	}
	b.typeHints()
	b.rep.HintCounts = sortedCounts(b.hintCounts)
	if len(o.Members) > 1 {
		b.rep.Suggested = b.suggest()
	}
	return b.rep, nil
}

func (b *builder) lang(p string) string {
	if l := b.reg.Lookup(p); l != nil {
		return l.Name
	}
	return ""
}

// fileLabel names an indexed file's language, or for a file no language
// parser read, what it was indexed as.
func (b *builder) fileLabel(p string) string {
	if l := b.lang(p); l != "" {
		return langLabel(l)
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".md", ".markdown":
		return "Markdown docs"
	case ".yaml", ".yml", ".json":
		return "OpenAPI"
	case ".graphql", ".gql", ".graphqls":
		return "GraphQL"
	case ".proto":
		return "Protobuf"
	}
	return langLabel("")
}

func (b *builder) where(member, p string, line int) string {
	w := b.r.file(member, p)
	if line > 0 {
		w += ":" + strconv.Itoa(line)
	}
	return w
}

// card fills in where, language and (opted in) a snippet.
func (b *builder) card(kind, member, p string, line int, reason, shape string) Card {
	c := Card{Kind: kind, Member: b.r.member(member), Lang: langLabel(b.lang(p)), Reason: reason, Shape: shape}
	if p != "" {
		c.Where = b.where(member, p, line)
	}
	if b.o.Snippets && p != "" && line > 0 {
		c.Snippet = snippet(b.roots[member], p, line)
	}
	return c
}

// member builds the per-repo report and records routes and callers for the
// HTTP pass.
func (b *builder) member(m Member) (MemberReport, error) {
	s := b.o.Store
	mr := MemberReport{Name: b.r.member(m.Name)}
	files := map[string]int{}
	routeLangs := map[string]int{}
	calls := map[string]int{}
	edges := map[string]int{}
	var ids []graph.NodeID
	var abstract []graph.Node
	types := map[graph.NodeID]graph.Node{}
	specs := map[string]*SpecUse{}
	specFiles := map[string]map[string]bool{}
	var contractOps []graph.Node
	var wrapperCallers []graph.Node
	externals := 0
	b.typeNames[m.Name] = map[string][]graph.Node{}
	envs, aliases := map[string]bool{}, map[string][]string{}
	b.envs[m.Name], b.aliases[m.Name] = envs, aliases
	err := s.ForEachNodeInRepo(m.Name, func(n graph.Node) bool {
		ids = append(ids, n.ID)
		for _, e := range strings.Split(n.Props[parse.PropEnvReads], ",") {
			if e != "" {
				envs[strings.ToUpper(e)] = true
			}
		}
		for _, pair := range strings.Split(n.Props[parse.PropEnvAliases], ",") {
			if f, a, ok := strings.Cut(pair, "="); ok {
				f, a = strings.ToUpper(f), strings.ToUpper(a)
				aliases[f] = append(aliases[f], a)
				envs[a] = true
			}
		}
		switch n.Kind {
		case parse.KindFile:
			files[b.fileLabel(n.Path)]++
		case parse.KindOperation:
			if n.Props["source"] == "code" {
				if n.Props["unmounted"] == "1" {
					break
				}
				r := route{node: n, member: m.Name, method: n.Props["method"], path: n.Props["path"], test: n.Props["test"] == "1", fold: bind.RouteFoldsCase(n.Path)}
				b.routes[m.Name] = append(b.routes[m.Name], r)
				if r.test {
					mr.MockRoutes++
				} else {
					routeLangs[langLabel(b.lang(n.Path))]++
				}
				break
			}
			contractOps = append(contractOps, n)
		case parse.KindType:
			if n.Props[parse.PropExternal] == "1" {
				externals++
			} else {
				types[n.ID] = n
				b.typeNames[m.Name][n.Name] = append(b.typeNames[m.Name][n.Name], n)
			}
		case parse.KindMethod:
			if isAbstractCandidate(n) {
				abstract = append(abstract, n)
			}
		}
		if n.Props[parse.PropHTTPClients] != "" {
			b.callers[m.Name] = append(b.callers[m.Name], n)
		}
		wrapped := false
		for _, rec := range parse.DecodeRecords(n.Props[parse.PropHTTPCalls]) {
			if len(rec) < 2 {
				continue
			}
			switch {
			case rec[0] == "direct":
				calls["direct"]++
			case rec[0] == parse.HTTPCallMaybe:
				if settledCall(n, rec) {
					calls["direct"]++
				}
			case !settledCall(n, rec) && !undecidedCall(n, rec):
				calls["wrapper"]++
				wrapped = true
			}
		}
		if wrapped {
			wrapperCallers = append(wrapperCallers, n)
		}
		return true
	})
	if err != nil {
		return mr, err
	}
	cross := 0
	for _, id := range ids {
		out, err := s.OutEdgesInRepo(m.Name, id, "")
		if err != nil {
			return mr, err
		}
		for _, e := range out {
			edges[string(e.Type)]++
			if (e.Type == parse.EdgeReferences || e.Type == parse.EdgeInherits) && e.Props["to_repo"] != "" && e.Props["to_repo"] != m.Name {
				cross++
			}
		}
	}
	b.rep.Contracts.CrossTypeEdges += cross
	if externals > 0 {
		b.rep.Contracts.ExternalTypes = append(b.rep.Contracts.ExternalTypes, Count{Name: b.r.member(m.Name), Count: externals})
	}
	mr.Corpus = Corpus{Files: sortedCounts(files)}
	if m.Stats != nil {
		mr.Corpus.StatsSaved = true
		for _, u := range m.Stats.Unsupported {
			mr.Corpus.NoParser = append(mr.Corpus.NoParser, Count{Name: u.Lang, Count: u.Files})
		}
		for _, u := range m.Stats.NotCode {
			mr.Corpus.NotCode = append(mr.Corpus.NotCode, Count{Name: u.Lang, Count: u.Files})
		}
		for _, fe := range m.Stats.FileErrors {
			op := fe.Op
			if fe.Dropped {
				op += " (earlier nodes dropped)"
			}
			mr.Corpus.ParseErrors = append(mr.Corpus.ParseErrors, b.card("parse_error", m.Name, fe.Path, 0, op,
				fmt.Sprintf("%s: file failed at step %q", langLabel(b.lang(fe.Path)), fe.Op)))
		}
	}
	mr.Routes = sortedCounts(routeLangs)
	mr.ClientCalls = sortedCounts(calls)
	mr.WrapperCalls = b.wrapperCalls(m.Name, wrapperCallers)
	b.rep.HTTP.WrapperUnresolved += mr.WrapperCalls.Unresolved
	mr.Edges = sortedCounts(edges)
	mr.Abstract, err = b.abstract(m.Name, abstract, types)
	if err != nil {
		return mr, err
	}
	if err := b.contracts(m.Name, contractOps, specs, specFiles); err != nil {
		return mr, err
	}
	return mr, nil
}

// libCall keeps the last part of a direct client call's callee (GetAsync,
// fetch, get), which names the library method, not the user's variable.
func libCall(callee string) string {
	if i := strings.LastIndexAny(callee, ".:"); i >= 0 {
		callee = callee[i+1:]
	}
	if callee == "" {
		return "direct"
	}
	return callee
}

// ownerName is the declaring type of a method, from its ID
// (method:src/IStore.cs#IStore.Find(string) -> IStore; Outer.Inner.M -> Inner).
func ownerName(id graph.NodeID) string {
	d := string(id)
	if i := strings.IndexByte(d, '#'); i >= 0 {
		d = d[i+1:]
	}
	if i := strings.IndexByte(d, '('); i >= 0 {
		d = d[:i]
	}
	i := strings.LastIndexByte(d, '.')
	if i < 0 {
		return ""
	}
	d = d[:i]
	if j := strings.LastIndexByte(d, '.'); j >= 0 {
		d = d[j+1:]
	}
	return d
}

// settledCall reports a record of a C# call that the index found to be an
// HttpClient call through a receiver declared in another file: the
// HTTPCallMaybe record itself, or the wrapper record of the same call.
func settledCall(n graph.Node, rec []string) bool {
	if len(rec) < 8 || rec[0] == "direct" || n.Props[parse.PropHTTPSettled] == "" {
		return false
	}
	settled := false
	for _, l := range strings.Split(n.Props[parse.PropHTTPSettled], ",") {
		settled = settled || l == rec[7]
	}
	if !settled || rec[0] == parse.HTTPCallMaybe {
		return settled
	}
	for _, r := range parse.DecodeRecords(n.Props[parse.PropHTTPCalls]) {
		if len(r) >= 8 && r[0] == parse.HTTPCallMaybe && r[1] == rec[1] && r[5] == rec[5] && r[6] == rec[6] && r[7] == rec[7] {
			return true
		}
	}
	return false
}

// undecidedCall reports a recorded C# call that may or may not send a
// request: its URL is only a string parameter passed on, or only a helper
// method's result, and the index resolved no client call at its line.
func undecidedCall(n graph.Node, rec []string) bool {
	if len(rec) < 8 || rec[5] != "" || !strings.EqualFold(filepath.Ext(n.Path), ".cs") {
		return false
	}
	if rec[6] == "" && !(len(rec) >= 10 && parse.HasHelperCall(rec[9])) {
		return false
	}
	for _, c := range parse.DecodeRecords(n.Props[parse.PropHTTPClients]) {
		if len(c) >= 4 && c[3] == rec[7] {
			return false
		}
	}
	return true
}

func isAbstractCandidate(n graph.Node) bool {
	if n.Props[parse.PropRequirement] == "true" {
		return true
	}
	for _, m := range strings.Split(n.Props[parse.PropModifiers], ",") {
		if m == "abstract" {
			return true
		}
	}
	ext := strings.ToLower(filepath.Ext(n.Path))
	return ext == ".cs" || strings.HasPrefix(ext, ".clj")
}

// abstract counts interface and abstract methods that no call reaches.
func (b *builder) abstract(member string, cands []graph.Node, types map[graph.NodeID]graph.Node) (AbstractReport, error) {
	s := b.o.Store
	ar := AbstractReport{Checked: []string{}}
	for _, l := range abstractLangs {
		ar.Checked = append(ar.Checked, langLabel(l))
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })
	byPathName := map[string]graph.Node{}
	for _, t := range types {
		byPathName[t.Path+"#"+t.Name] = t
	}
	for _, n := range cands {
		owner := byPathName[n.Path+"#"+ownerName(n.ID)]
		iface := owner.Props[parse.PropTypeKind] == "interface" || owner.Props[parse.PropTypeKind] == "protocol"
		if !iface && n.Props[parse.PropRequirement] != "true" && !strings.Contains(n.Props[parse.PropModifiers], "abstract") {
			continue
		}
		ar.Total++
		callers, err := s.InEdgesInRepo(member, n.ID, parse.EdgeCalls)
		if err != nil {
			return ar, err
		}
		if len(callers) > 0 {
			continue
		}
		ar.NoCallers++
		impls := 0
		if owner.ID != "" {
			inh, err := s.InEdgesInRepo(member, owner.ID, parse.EdgeInherits)
			if err != nil {
				return ar, err
			}
			impls = len(inh)
		}
		if impls == 0 {
			ar.NoCallersNoImpl++
		}
		if len(ar.Cards) < b.max {
			what := "abstract method"
			if iface {
				what = "interface method"
			}
			ar.Cards = append(ar.Cards, b.card("abstract_no_callers", member, n.Path, propInt(n.Props, "start_line"), "no callers",
				fmt.Sprintf("%s: %s %s, 0 callers; its type has %d implementation(s)", langLabel(b.lang(n.Path)), what, b.r.symbol(owner.Name+"."+n.Name, n.Kind), impls)))
		}
	}
	return ar, nil
}

// contracts summarizes a member's spec operations and flags operations
// bound to many implementers, or to clients and mocks.
func (b *builder) contracts(member string, ops []graph.Node, specs map[string]*SpecUse, files map[string]map[string]bool) error {
	s := b.o.Store
	sort.Slice(ops, func(i, j int) bool { return ops[i].ID < ops[j].ID })
	for _, op := range ops {
		kind := contractKind(op)
		su := specs[kind]
		if su == nil {
			su = &SpecUse{Member: b.r.member(member), Kind: kind}
			specs[kind] = su
			files[kind] = map[string]bool{}
		}
		files[kind][op.Path] = true
		su.Operations++
		var impls []graph.Edge
		bound, cross := false, false
		for _, typ := range []graph.EdgeType{parse.EdgeImplements, parse.EdgeConsumes} {
			in, err := s.InEdgesInRepo(member, op.ID, typ)
			if err != nil {
				return err
			}
			if len(in) > 0 {
				bound = true
			}
			for _, e := range in {
				if r := e.Props["from_repo"]; r != "" && r != member {
					cross = true
				}
			}
			if typ == parse.EdgeImplements {
				impls = in
			}
		}
		if bound {
			su.Bound++
		}
		if cross {
			su.CrossBound++
		}
		opName := b.r.route(op.Props["path"])
		if op.Props["method"] != "" {
			opName = strings.ToUpper(op.Props["method"]) + " " + opName
		}
		if len(impls) > manyImplementers {
			langs := map[string]int{}
			for _, e := range impls {
				from := e.Props["from_repo"]
				if from == "" {
					from = member
				}
				if n, err := s.GetNodeInRepo(from, e.From); err == nil {
					langs[langLabel(b.lang(n.Path))]++
				}
			}
			b.hint(b.card("many_implementers", member, op.Path, 0, "bound to many implementers",
				fmt.Sprintf("%s operation %s bound as implemented by %d symbols (%s)", kind, opName, len(impls), joinCounts(sortedCounts(langs)))))
		}
		for _, e := range impls {
			from := e.Props["from_repo"]
			if from == "" {
				from = member
			}
			n, err := s.GetNodeInRepo(from, e.From)
			if err != nil {
				continue
			}
			what := ""
			switch {
			case parse.IsTestPath(n.Path):
				what = "test or mock code"
			case n.Props[parse.PropHTTPClients] != "" || strings.HasSuffix(n.Name, "Client") || strings.Contains(n.Name, "Client."):
				what = "a client"
			}
			if what == "" {
				continue
			}
			b.hint(b.card("client_or_mock_implements", from, n.Path, propInt(n.Props, "start_line"), "implements from "+what,
				fmt.Sprintf("%s: %s %s bound as implementing %s operation %s", langLabel(b.lang(n.Path)), n.Kind, b.r.symbol(n.Name, n.Kind), kind, opName)))
		}
	}
	kinds := make([]string, 0, len(specs))
	for k := range specs {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		su := specs[k]
		su.Files = len(files[k])
		b.rep.Contracts.Specs = append(b.rep.Contracts.Specs, *su)
	}
	return nil
}

func contractKind(op graph.Node) string {
	switch {
	case op.Props["grpc_path"] != "":
		return "protobuf"
	case op.Props["gql_root"] != "":
		return "graphql"
	}
	return "openapi"
}

// scopedTypeLangs resolve a type name by scope (same file, package or
// import), so a link to a name declared twice is not a guess there.
var scopedTypeLangs = map[string]bool{"go": true, "java": true, "kotlin": true}

// typeHints flags type names declared more than once in the set that type
// references or inherits point at, where the link was made by name: from a
// language without scoped type resolution, or from another member.
func (b *builder) typeHints() {
	type decl struct {
		member string
		node   graph.Node
	}
	byName := map[string][]decl{}
	for _, m := range b.o.Members {
		for name, decls := range b.typeNames[m.Name] {
			for _, d := range decls {
				byName[name] = append(byName[name], decl{m.Name, d})
			}
		}
	}
	type hint struct {
		name  string
		decls []decl
		links int
	}
	var hints []hint
	for name, decls := range byName {
		if len(decls) < 2 {
			continue
		}
		links := 0
		for _, d := range decls {
			for _, typ := range []graph.EdgeType{parse.EdgeReferences, parse.EdgeInherits} {
				in, err := b.o.Store.InEdgesInRepo(d.member, d.node.ID, typ)
				if err != nil {
					continue
				}
				for _, e := range in {
					from := e.Props["from_repo"]
					if from != "" && from != d.member || !scopedTypeLangs[b.lang(d.node.Path)] {
						links++
					}
				}
			}
		}
		if links > 0 {
			sort.Slice(decls, func(i, j int) bool {
				return decls[i].member+string(decls[i].node.ID) < decls[j].member+string(decls[j].node.ID)
			})
			hints = append(hints, hint{name, decls, links})
		}
	}
	sort.Slice(hints, func(i, j int) bool {
		if hints[i].links != hints[j].links {
			return hints[i].links > hints[j].links
		}
		return hints[i].name < hints[j].name
	})
	for _, h := range hints {
		d := h.decls[0]
		members := map[string]bool{}
		for _, x := range h.decls {
			members[x.member] = true
		}
		b.hint(b.card("same_name_types", d.member, d.node.Path, propInt(d.node.Props, "start_line"), "type link made by name",
			fmt.Sprintf("%s: %d type reference(s) or inherits point at %s, a name %d types declare in %d member(s)", langLabel(b.lang(d.node.Path)), h.links, b.r.symbol(h.name, parse.KindType), len(h.decls), len(members))))
	}
}

// hint counts a precision hint by kind and lists it while its kind has
// fewer than --max-items listed.
func (b *builder) hint(c Card) {
	if b.hintCounts == nil {
		b.hintCounts = map[string]int{}
	}
	b.hintCounts[c.Kind]++
	if b.hintCounts[c.Kind] <= b.max {
		b.rep.Hints = append(b.rep.Hints, c)
	}
}

func sortedCounts(m map[string]int) []Count {
	out := make([]Count, 0, len(m))
	for k, v := range m {
		out = append(out, Count{Name: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func joinCounts(cs []Count) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = fmt.Sprintf("%s %d", c.Name, c.Count)
	}
	return strings.Join(parts, ", ")
}

func propInt(props map[string]string, key string) int {
	n, _ := strconv.Atoi(props[key])
	return n
}

// snippet reads up to 5 lines around line from root/p.
func snippet(root, p string, line int) []string {
	if root == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(p)))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if n < line-2 {
			continue
		}
		if n > line+2 {
			break
		}
		out = append(out, strings.TrimRight(sc.Text(), " \t"))
	}
	return out
}
