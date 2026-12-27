package index

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/keelwright-hq/synapse/internal/contract/graphql"
	"github.com/keelwright-hq/synapse/internal/contract/openapi"
	"github.com/keelwright-hq/synapse/internal/contract/protobuf"
	"github.com/keelwright-hq/synapse/internal/docs"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// Store combines graph persistence with fingerprint/ownership metadata.
type Store interface {
	graph.Store
	MetaStore
}

// Stats summarizes an index run.
type Stats struct {
	Processed int `json:"processed"`
	Skipped   int `json:"skipped"`
	Deleted   int `json:"deleted"`
	Errors    int `json:"errors"`
	// Dropped counts files indexed by an earlier run that failed to read or
	// parse in this one. Their previous nodes and edges were removed, so no
	// query, HTTP binding, doc link or co-change answer uses stale code.
	// Each is also in FileErrors, with Dropped set.
	Dropped int `json:"dropped,omitempty"`
	// Unsupported lists source files of languages with no parser, which the
	// run left out of the graph.
	Unsupported []parse.SkippedLanguage `json:"unsupported,omitempty"`
	// NotCode lists files that are not source code and that nothing read:
	// SQL, YAML that is not an OpenAPI spec, Terraform, Razor views, scripts.
	NotCode []parse.SkippedLanguage `json:"not_code,omitempty"`
	// FileErrors lists the files that failed, sorted by path. Errors also
	// counts failures that belong to no file, such as call resolution.
	FileErrors []FileError `json:"file_errors,omitempty"`
}

// FileError is one file the run could not parse, store or delete.
type FileError struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Op   string `json:"op"`
	Err  string `json:"err"`
	// Dropped is true when the file had been indexed before and its previous
	// nodes were removed because of this failure.
	Dropped bool `json:"dropped,omitempty"`
}

// Ref is the file as repo:path, the form every per-file error line carries.
func (e FileError) Ref() string { return e.Repo + ":" + e.Path }

func (e FileError) String() string {
	s := e.Ref() + ": " + e.Op + ": " + e.Err
	if e.Dropped {
		s += " (previous index of this file removed)"
	}
	return s
}

// Options configure Indexer.Run.
type Options struct {
	Workers        int
	IgnoreDirNames []string
	Registry       *parse.Registry
	Logger         *slog.Logger
	Repo           string // repo:// name; required for URI assignment (caller supplies default)
	// Include limits the walk to these paths (absolute, or relative to the
	// working directory) at or under root. File paths stay relative to root.
	// Files indexed earlier outside Include are deleted. Empty = all of root.
	Include []string
}

// Indexer incrementally parses a repo and upserts into Store.
type Indexer struct {
	store Store
	repo  string     // repo:// name of the run, for nodes made after parsing
	mu    sync.Mutex // serializes multi-step graph replaces
}

// New returns an Indexer writing to store.
func New(store Store) *Indexer {
	return &Indexer{store: store}
}

// Run walks root, skips unchanged files by content hash, replaces changed file
// subgraphs, and removes orphans for deleted files.
func (idx *Indexer) Run(root string, opts Options) (Stats, error) {
	if err := parse.EnsureRootExists(root); err != nil {
		return Stats{}, err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Stats{}, err
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	reg := opts.Registry
	if reg == nil {
		reg = parse.NewRegistry()
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}
	repo := opts.Repo
	if repo == "" {
		repo = filepath.Base(root)
	}
	if _, err := uri.NormalizeRepo(repo); err != nil {
		return Stats{}, fmt.Errorf("index: repo name: %w", err)
	}
	idx.repo = repo
	// Every line of this run names the repo, so a workspace log can be read
	// member by member.
	log = log.With("repo", repo)

	include, err := absIncludes(root, opts.Include)
	if err != nil {
		return Stats{}, err
	}
	files, others, err := parse.ListSourceFilesReport(root, reg, opts.IgnoreDirNames, include...)
	if err != nil {
		return Stats{}, err
	}
	unsupported := parse.SkippedFiles(others, parse.UnsupportedLanguage)
	for _, u := range unsupported {
		log.Warn("index skipped language (no parser)", "lang", u.Lang, "files", u.Files, "extensions", strings.Join(u.Extensions, ","))
	}
	oasSpecs, err := openapi.ListSpecFiles(root, opts.IgnoreDirNames, include...)
	if err != nil {
		return Stats{}, err
	}
	gqlSpecs, err := graphql.ListSpecFiles(root, opts.IgnoreDirNames, include...)
	if err != nil {
		return Stats{}, err
	}
	protoSpecs, err := protobuf.ListSpecFiles(root, opts.IgnoreDirNames, include...)
	if err != nil {
		return Stats{}, err
	}
	docFiles, err := docs.ListDocFiles(root, opts.IgnoreDirNames, include...)
	if err != nil {
		return Stats{}, err
	}
	type contractKind byte
	const (
		contractNone contractKind = iota
		contractOpenAPI
		contractGraphQL
		contractProtobuf
		contractDocs
	)
	specKind := make(map[string]contractKind, len(oasSpecs)+len(gqlSpecs)+len(protoSpecs)+len(docFiles))
	for _, abs := range oasSpecs {
		specKind[abs] = contractOpenAPI
	}
	for _, abs := range gqlSpecs {
		if _, ok := specKind[abs]; !ok {
			specKind[abs] = contractGraphQL
		}
	}
	for _, abs := range protoSpecs {
		if _, ok := specKind[abs]; !ok {
			specKind[abs] = contractProtobuf
		}
	}
	for _, abs := range docFiles {
		if _, ok := specKind[abs]; !ok {
			specKind[abs] = contractDocs
		}
	}
	// Avoid double-processing if a path somehow appears in both lists.
	merged := make([]string, 0, len(files)+len(oasSpecs)+len(gqlSpecs)+len(protoSpecs)+len(docFiles))
	seenAbs := make(map[string]struct{}, len(files)+len(oasSpecs)+len(gqlSpecs)+len(protoSpecs)+len(docFiles))
	for _, abs := range files {
		if _, ok := seenAbs[abs]; ok {
			continue
		}
		seenAbs[abs] = struct{}{}
		merged = append(merged, abs)
	}
	for _, abs := range oasSpecs {
		if _, ok := seenAbs[abs]; ok {
			continue
		}
		seenAbs[abs] = struct{}{}
		merged = append(merged, abs)
	}
	for _, abs := range gqlSpecs {
		if _, ok := seenAbs[abs]; ok {
			continue
		}
		seenAbs[abs] = struct{}{}
		merged = append(merged, abs)
	}
	for _, abs := range protoSpecs {
		if _, ok := seenAbs[abs]; ok {
			continue
		}
		seenAbs[abs] = struct{}{}
		merged = append(merged, abs)
	}
	for _, abs := range docFiles {
		if _, ok := seenAbs[abs]; ok {
			continue
		}
		seenAbs[abs] = struct{}{}
		merged = append(merged, abs)
	}

	// YAML holds OpenAPI specs, which are read.
	notCode := parse.SkippedFiles(others, func(path string) string {
		if _, read := seenAbs[path]; read {
			return ""
		}
		return parse.NotCode(path)
	})
	log.Info("index started", "files", len(merged))

	existing, err := idx.store.ListFingerprints()
	if err != nil {
		return Stats{}, err
	}

	seen := make(map[string]struct{}, len(merged))
	type job struct {
		absPath string
		relPath string
		kind    contractKind
	}
	jobs := make(chan job, workers*2)
	var (
		stats  Stats
		wg     sync.WaitGroup
		statMu sync.Mutex
		errMu  sync.Mutex
		errs   []error
	)
	var fileErrs []FileError
	recordFailure := func(path, op string, err error, dropped bool) {
		fe := FileError{Repo: repo, Path: path, Op: op, Err: err.Error(), Dropped: dropped}
		errs = append(errs, fmt.Errorf("%s: %w", fe.Ref()+": "+op, err))
		fileErrs = append(fileErrs, fe)
		log.Error("index "+op+" failed", "file", fe.Ref(), "path", path, "err", err, "dropped", dropped)
	}
	fileFailed := func(path, op string, err error) { recordFailure(path, op, err, false) }

	inc := func(field *int) {
		statMu.Lock()
		*field++
		statMu.Unlock()
	}

	// unreadable handles a file that is on disk but could not be read or
	// parsed. If an earlier run indexed it, its nodes describe code that is
	// no longer there, so they are removed, as for a deleted file; the next
	// run that parses the file indexes it again. Keeping them and marking
	// them stale would need every reader (ranking, HTTP binding, doc links,
	// co-change, MCP) to honour the mark, and one that missed it would
	// answer from old code without saying so.
	unreadable := func(path, op string, err error) {
		dropped := false
		var dropErr error
		if _, ok := existing[path]; ok {
			if dropErr = idx.deleteFile(path); dropErr == nil {
				dropped = true
				inc(&stats.Dropped)
			}
		}
		errMu.Lock()
		recordFailure(path, op, err, dropped)
		if dropErr != nil {
			fileFailed(path, "drop", dropErr)
		}
		errMu.Unlock()
		inc(&stats.Errors)
		if dropErr != nil {
			inc(&stats.Errors)
		}
	}

	worker := func() {
		defer wg.Done()
		for j := range jobs {
			hash, err := hashFile(j.absPath)
			if err != nil {
				unreadable(j.relPath, "hash", err)
				continue
			}
			prev, ok, err := idx.store.GetFingerprint(j.relPath)
			if err != nil {
				errMu.Lock()
				fileFailed(j.relPath, "fingerprint lookup", err)
				errMu.Unlock()
				inc(&stats.Errors)
				continue
			}
			if ok && prev == hash {
				inc(&stats.Skipped)
				log.Debug("index skip unchanged", "path", j.relPath)
				continue
			}

			var res parse.Result
			switch j.kind {
			case contractOpenAPI:
				res, err = openapi.ParseFile(j.absPath, j.relPath)
			case contractGraphQL:
				res, err = graphql.ParseFile(j.absPath, j.relPath)
			case contractProtobuf:
				res, err = protobuf.ParseFile(j.absPath, j.relPath, []string{root})
			case contractDocs:
				res, err = docs.ParseFile(j.absPath, j.relPath)
			default:
				res, err = parse.ParseFile(reg, j.absPath)
			}
			if err != nil {
				unreadable(j.relPath, "parse", err)
				continue
			}
			if res.Skipped {
				inc(&stats.Skipped)
				continue
			}
			if j.kind == contractNone {
				res = rewritePaths(res, j.absPath, j.relPath)
				res = recordCallees(res)
			}
			res = assignRepoURIs(res, repo)
			if err := idx.replaceFile(j.relPath, hash, res); err != nil {
				errMu.Lock()
				fileFailed(j.relPath, "replace", err)
				errMu.Unlock()
				inc(&stats.Errors)
				continue
			}
			inc(&stats.Processed)
			log.Debug("index processed", "path", j.relPath)
		}
	}

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}
	for _, abs := range merged {
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			close(jobs)
			wg.Wait()
			return stats, err
		}
		rel = filepath.ToSlash(rel)
		seen[rel] = struct{}{}
		jobs <- job{absPath: abs, relPath: rel, kind: specKind[abs]}
	}
	close(jobs)
	wg.Wait()

	for path := range existing {
		if _, ok := seen[path]; ok {
			continue
		}
		if err := idx.deleteFile(path); err != nil {
			fileFailed(path, "delete", err)
			stats.Errors++
			continue
		}
		stats.Deleted++
		log.Debug("index deleted", "path", path)
	}

	if stats.Processed > 0 || stats.Deleted > 0 || stats.Dropped > 0 {
		if err := idx.resolveCalls(log); err != nil {
			errs = append(errs, fmt.Errorf("resolve calls: %w", err))
			stats.Errors++
			log.Error("index resolve calls failed", "err", err)
		}
		if err := idx.resolveInterfaceMembers(); err != nil {
			errs = append(errs, fmt.Errorf("resolve interface members: %w", err))
			stats.Errors++
			log.Error("index resolve interface members failed", "err", err)
		}
		if err := idx.resolveImports(log); err != nil {
			errs = append(errs, fmt.Errorf("resolve imports: %w", err))
			stats.Errors++
			log.Error("index resolve imports failed", "err", err)
		}
		if err := idx.resolveHTTP(repo, log); err != nil {
			errs = append(errs, fmt.Errorf("resolve http: %w", err))
			stats.Errors++
			log.Error("index resolve http failed", "err", err)
		}
		if err := idx.resolveEvents(log); err != nil {
			errs = append(errs, fmt.Errorf("resolve events: %w", err))
			stats.Errors++
			log.Error("index resolve events failed", "err", err)
		}
		if err := idx.resolveMessages(log); err != nil {
			errs = append(errs, fmt.Errorf("resolve messages: %w", err))
			stats.Errors++
			log.Error("index resolve messages failed", "err", err)
		}
		if err := idx.resolveGRPC(log); err != nil {
			errs = append(errs, fmt.Errorf("resolve grpc: %w", err))
			stats.Errors++
			log.Error("index resolve grpc failed", "err", err)
		}
	}

	stats.Unsupported = unsupported
	stats.NotCode = notCode
	sort.Slice(fileErrs, func(i, j int) bool {
		if fileErrs[i].Path != fileErrs[j].Path {
			return fileErrs[i].Path < fileErrs[j].Path
		}
		return fileErrs[i].Op < fileErrs[j].Op
	})
	stats.FileErrors = fileErrs
	// Not "index complete": in a workspace this runs once per member, and the
	// CLI prints the summary for the whole run.
	log.Info("index repo files done",
		"processed", stats.Processed,
		"skipped", stats.Skipped,
		"deleted", stats.Deleted,
		"errors", stats.Errors,
		"dropped", stats.Dropped,
	)
	if len(errs) > 0 && stats.Processed == 0 && stats.Skipped == 0 && stats.Deleted == 0 {
		return stats, errs[0]
	}
	return stats, nil
}

// absIncludes makes each include absolute and checks that it exists and lies
// at or under root.
func absIncludes(root string, include []string) ([]string, error) {
	if len(include) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(include))
	for _, p := range include {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("index: path %s: %w", p, err)
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("index: path %s is outside root %s", p, root)
		}
		out = append(out, abs)
	}
	return out, nil
}

type fileBatchStore interface {
	ReplaceFileGraph(relPath, hash string, nodes []graph.Node, edges []graph.Edge, owned []graph.NodeID) error
	DeleteFileGraph(relPath string) error
}

func (idx *Indexer) replaceFile(relPath, hash string, res parse.Result) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	owned := ownedNodeIDs(res)
	if bs, ok := idx.store.(fileBatchStore); ok {
		return bs.ReplaceFileGraph(relPath, hash, res.Nodes, res.Edges, owned)
	}
	old, err := idx.store.GetOwnedNodes(relPath)
	if err != nil {
		return err
	}
	for _, id := range old {
		if err := idx.store.DeleteNode(id); err != nil && err != graph.ErrNotFound {
			return err
		}
	}
	for _, n := range res.Nodes {
		if err := idx.store.PutNode(n); err != nil {
			return err
		}
	}
	for _, e := range res.Edges {
		if err := idx.store.PutEdge(e); err != nil {
			return err
		}
	}
	if err := idx.store.PutOwnedNodes(relPath, owned); err != nil {
		return err
	}
	return idx.store.PutFingerprint(relPath, hash)
}

func (idx *Indexer) deleteFile(relPath string) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if bs, ok := idx.store.(fileBatchStore); ok {
		return bs.DeleteFileGraph(relPath)
	}
	old, err := idx.store.GetOwnedNodes(relPath)
	if err != nil {
		return err
	}
	for _, id := range old {
		if err := idx.store.DeleteNode(id); err != nil && err != graph.ErrNotFound {
			return err
		}
	}
	if err := idx.store.DeleteOwnedNodes(relPath); err != nil {
		return err
	}
	return idx.store.DeleteFingerprint(relPath)
}

func ownedNodeIDs(res parse.Result) []graph.NodeID {
	ids := make([]graph.NodeID, 0, len(res.Nodes))
	for _, n := range res.Nodes {
		// Shared unresolved call targets are not file-owned so other files keep edges.
		if n.Kind == parse.KindSymbol {
			continue
		}
		ids = append(ids, n.ID)
	}
	return ids
}

// extractVersion is mixed into every file fingerprint. Bump it when an
// extractor starts recording props that index-time resolution needs, so an
// upgraded binary re-parses files whose content did not change instead of
// resolving against nodes that lack those props. Bump it too when a resolver
// builds new edges from props already stored: a run that skips every file
// does not resolve, so an up-to-date index would never get them.
const extractVersion = "2026-12-csharp-static-library-calls"

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	h.Write([]byte(extractVersion + "\x00"))
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// rewritePaths remaps absolute file paths in IR to repo-relative slash paths.
func rewritePaths(res parse.Result, absPath, relPath string) parse.Result {
	relPath = filepath.ToSlash(relPath)
	absSlash := filepath.ToSlash(absPath)
	absNative := absPath

	rewriteID := func(id graph.NodeID) graph.NodeID {
		s := string(id)
		s = strings.ReplaceAll(s, absSlash, relPath)
		if absNative != absSlash {
			s = strings.ReplaceAll(s, absNative, relPath)
		}
		return graph.NodeID(s)
	}

	out := parse.Result{Path: relPath, Lang: res.Lang}
	for _, n := range res.Nodes {
		n.ID = rewriteID(n.ID)
		switch n.Path {
		case absSlash, absNative, res.Path:
			n.Path = relPath
		}
		if n.Kind == parse.KindFile {
			n.Name = filepath.Base(relPath)
		}
		if n.Kind == parse.KindSymbol {
			n.Path = ""
		}
		out.Nodes = append(out.Nodes, n)
	}
	for _, e := range res.Edges {
		e.From = rewriteID(e.From)
		e.To = rewriteID(e.To)
		out.Edges = append(out.Edges, e)
	}
	out.Normalize()
	return out
}

// assignRepoURIs sets props.repo_uri on nodes that can receive a canonical URI.
func assignRepoURIs(res parse.Result, repo string) parse.Result {
	for i := range res.Nodes {
		n := &res.Nodes[i]
		canonical, ok, err := uri.Assign(repo, n.Path, n.Kind, n.Name, string(n.ID))
		if err != nil || !ok {
			continue
		}
		if n.Props == nil {
			n.Props = map[string]string{}
		}
		n.Props[uri.PropKey] = canonical
	}
	return res
}
