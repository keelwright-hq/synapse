package parse

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// WalkOptions configures repository walking.
type WalkOptions struct {
	// IgnoreDirNames are directory basenames to skip (default: DefaultIgnoreDirNames).
	IgnoreDirNames []string
	// Workers is the concurrent parse pool size (default: GOMAXPROCS).
	Workers int
	// Registry selects parsers; nil uses NewRegistry().
	Registry *Registry
}

// DefaultIgnoreDirNames are skipped unless overridden.
var DefaultIgnoreDirNames = []string{
	"vendor",
	"node_modules",
	"third_party",
	".git",
	".synapse",
	".synapse-out",
}

// WalkResult aggregates per-file parse results and errors.
type WalkResult struct {
	Results []Result
	Errors  []error
}

// WalkFiles walks root, skipping directories in ignoreDirNames (defaulting to
// DefaultIgnoreDirNames when nil) and paths matched by .git/info/exclude or
// .gitignore files under root, and invokes visit for each regular file. As in
// git, files inside an excluded directory cannot be re-included by a later '!'
// rule.
func WalkFiles(root string, ignoreDirNames []string, visit func(path string, d fs.DirEntry) error) error {
	return WalkFilesUnder(root, nil, ignoreDirNames, visit)
}

// WalkFilesUnder is WalkFiles limited to include: absolute paths (folders or
// files) at or under root. Directories that are neither inside an include nor
// on the way to one are pruned, so .gitignore files from root down still
// apply inside the includes. The caller named each include, so an include that
// rules from above would ignore is still walked, and inside it only the
// .gitignore files at or below it apply, as when it is walked as its own root.
// A nil or empty include walks all of root.
func WalkFilesUnder(root string, include []string, ignoreDirNames []string, visit func(path string, d fs.DirEntry) error) error {
	scope := newIncludeScope(include)
	if ignoreDirNames == nil {
		ignoreDirNames = DefaultIgnoreDirNames
	}
	ignoreSet := make(map[string]struct{}, len(ignoreDirNames))
	for _, d := range ignoreDirNames {
		ignoreSet[d] = struct{}{}
	}
	var (
		patterns []gitignore.Pattern
		matcher  gitignore.Matcher
		// fresh holds named includes that upper rules would ignore; each has
		// its own matcher built only from .gitignore files at or below it.
		fresh []*freshRoot
	)
	matcherFor := func(path string) gitignore.Matcher {
		var best *freshRoot
		for _, f := range fresh {
			if withinPath(path, f.dir) && (best == nil || len(f.dir) > len(best.dir)) {
				best = f
			}
		}
		if best != nil {
			return best.matcher
		}
		return matcher
	}
	addGitignore := func(dir string, relParts []string) {
		dirPatterns := readGitignoreFile(filepath.Join(dir, ".gitignore"), relParts)
		if len(dirPatterns) == 0 {
			return
		}
		patterns = append(patterns, dirPatterns...)
		matcher = gitignore.NewMatcher(patterns)
		for _, f := range fresh {
			if withinPath(dir, f.dir) {
				f.patterns = append(f.patterns, dirPatterns...)
				f.matcher = gitignore.NewMatcher(f.patterns)
			}
		}
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relParts := splitRelPath(root, path)
		if d.IsDir() {
			if path != root && scope != nil {
				in, onWay := scope.classify(path)
				if !in && !onWay {
					return filepath.SkipDir
				}
				if onWay || scope.named(path) {
					// Named by the caller, or above a named path: keep it.
					if m := matcherFor(path); scope.named(path) && m != nil && len(relParts) > 0 && m.Match(relParts, true) {
						fresh = append(fresh, &freshRoot{dir: filepath.Clean(path)})
					}
					addGitignore(path, relParts)
					return nil
				}
			}
			if path != root {
				if _, skip := ignoreSet[d.Name()]; skip {
					return filepath.SkipDir
				}
				if m := matcherFor(path); m != nil && len(relParts) > 0 && m.Match(relParts, true) {
					return filepath.SkipDir
				}
			}
			if path == root {
				if excludePatterns := readGitignoreFile(filepath.Join(path, ".git", "info", "exclude"), nil); len(excludePatterns) > 0 {
					patterns = append(patterns, excludePatterns...)
					matcher = gitignore.NewMatcher(patterns)
				}
			}
			addGitignore(path, relParts)
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if scope != nil {
			if in, _ := scope.classify(path); !in {
				return nil
			}
			if scope.named(path) {
				return visit(path, d)
			}
		}
		if m := matcherFor(path); path != root && m != nil && len(relParts) > 0 && m.Match(relParts, false) {
			return nil
		}
		return visit(path, d)
	})
}

type freshRoot struct {
	dir      string
	patterns []gitignore.Pattern
	matcher  gitignore.Matcher
}

// withinPath reports whether path is dir or lies under it.
func withinPath(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	if path == dir {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// includeScope answers whether a walked path is inside one of the included
// paths, or is a folder on the way down to one.
type includeScope struct {
	paths []string // cleaned absolute paths
}

func newIncludeScope(include []string) *includeScope {
	if len(include) == 0 {
		return nil
	}
	s := &includeScope{}
	for _, p := range include {
		s.paths = append(s.paths, filepath.Clean(p))
	}
	return s
}

func (s *includeScope) classify(path string) (in, onWay bool) {
	path = filepath.Clean(path)
	sep := string(filepath.Separator)
	for _, inc := range s.paths {
		if path == inc || strings.HasPrefix(path, strings.TrimSuffix(inc, sep)+sep) {
			return true, false
		}
		if strings.HasPrefix(inc, strings.TrimSuffix(path, sep)+sep) {
			onWay = true
		}
	}
	return false, onWay
}

func (s *includeScope) named(path string) bool {
	path = filepath.Clean(path)
	for _, inc := range s.paths {
		if path == inc {
			return true
		}
	}
	return false
}

func splitRelPath(root, path string) []string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == "" {
		return nil
	}
	return strings.Split(filepath.ToSlash(rel), "/")
}

func readGitignoreFile(filePath string, domain []string) []gitignore.Pattern {
	f, err := os.Open(filePath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var domCopy []string
	if len(domain) > 0 {
		domCopy = append([]string(nil), domain...)
	}
	var out []gitignore.Pattern
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, gitignore.ParsePattern(line, domCopy))
	}
	return out
}

// WalkTree walks root, skipping ignored dirs, and parses registered source files concurrently.
func WalkTree(root string, opts WalkOptions) (WalkResult, error) {
	if err := EnsureRootExists(root); err != nil {
		return WalkResult{}, err
	}
	if opts.Registry == nil {
		opts.Registry = NewRegistry()
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}

	type job struct {
		path string
	}
	jobs := make(chan job, workers*2)
	var (
		mu  sync.Mutex
		out WalkResult
		wg  sync.WaitGroup
	)

	worker := func() {
		defer wg.Done()
		for j := range jobs {
			res, err := ParseFile(opts.Registry, j.path)
			mu.Lock()
			if err != nil {
				out.Errors = append(out.Errors, fmt.Errorf("%s: %w", j.path, err))
			} else if !res.Skipped {
				out.Results = append(out.Results, res)
			}
			mu.Unlock()
		}
	}

	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go worker()
	}

	err := WalkFiles(root, opts.IgnoreDirNames, func(path string, d fs.DirEntry) error {
		if opts.Registry.Lookup(path) == nil {
			return nil
		}
		jobs <- job{path: path}
		return nil
	})
	close(jobs)
	wg.Wait()
	if err != nil {
		return out, err
	}
	return out, nil
}

// ListSourceFiles returns registered source paths under root (sync, for tests).
func ListSourceFiles(root string, reg *Registry, ignoreDirNames []string) ([]string, error) {
	if reg == nil {
		reg = NewRegistry()
	}
	var files []string
	err := WalkFiles(root, ignoreDirNames, func(path string, d fs.DirEntry) error {
		if reg.Lookup(path) == nil {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, err
}

// EnsureRootExists is a tiny helper for clearer Walk errors.
func EnsureRootExists(root string) error {
	st, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("parse: not a directory: %s", root)
	}
	return nil
}
