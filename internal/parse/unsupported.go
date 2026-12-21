package parse

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// unsupportedLanguages names source languages Synapse has no parser for, by
// file extension, so an index run can say what it left out instead of
// skipping a whole language without a word. Extensions shared by unrelated
// formats (.m, .r, .pl as Prolog) are left out.
var unsupportedLanguages = map[string]string{
	".rs":     "rust",
	".scala":  "scala",
	".sc":     "scala",
	".ex":     "elixir",
	".exs":    "elixir",
	".erl":    "erlang",
	".hrl":    "erlang",
	".hs":     "haskell",
	".lua":    "lua",
	".dart":   "dart",
	".jl":     "julia",
	".ml":     "ocaml",
	".mli":    "ocaml",
	".fs":     "fsharp",
	".fsx":    "fsharp",
	".vb":     "visual-basic",
	".pm":     "perl",
	".groovy": "groovy",
	".zig":    "zig",
	".nim":    "nim",
	".cr":     "crystal",
	".elm":    "elm",
	".mm":     "objective-c++",
	".vue":    "vue",
	".svelte": "svelte",
	".rkt":    "racket",
	".scm":    "scheme",
	".lisp":   "common-lisp",
	".fnl":    "fennel",
	".hx":     "haxe",
	".purs":   "purescript",
	".gleam":  "gleam",
	".sol":    "solidity",
}

// notCode names files that are not source code in a parsed or unsupported
// language but that people ask about (schemas, infrastructure, views,
// scripts), so an index run can say it did not read them. JSON, markup and
// assets are left out: most repos hold many, and nobody expects them in a
// code graph.
var notCode = map[string]string{
	".sql":    "sql",
	".yaml":   "yaml",
	".yml":    "yaml",
	".tf":     "terraform",
	".tfvars": "terraform",
	".hcl":    "hcl",
	".cshtml": "razor",
	".razor":  "razor",
	".sh":     "shell",
	".bash":   "shell",
	".ps1":    "powershell",
}

// UnsupportedLanguage returns the language of a source file Synapse cannot
// parse, or "" for supported files and for files that are not source code.
func UnsupportedLanguage(path string) string {
	return unsupportedLanguages[strings.ToLower(filepath.Ext(path))]
}

// SkippedLanguage counts the files of one language an index run left out.
type SkippedLanguage struct {
	Lang       string   `json:"lang"`
	Files      int      `json:"files"`
	Extensions []string `json:"extensions"`
}

// SkippedFiles groups paths by the kind name returns for each (paths with no
// kind are ignored), most files first.
func SkippedFiles(paths []string, kind func(string) string) []SkippedLanguage {
	counts := map[string]int{}
	exts := map[string]map[string]bool{}
	for _, path := range paths {
		lang := kind(path)
		if lang == "" {
			continue
		}
		counts[lang]++
		if exts[lang] == nil {
			exts[lang] = map[string]bool{}
		}
		exts[lang][strings.ToLower(filepath.Ext(path))] = true
	}
	return sortedSkipped(counts, exts)
}

// MergeSkipped adds up the counts of several runs (the members of a
// workspace), most files first.
func MergeSkipped(lists ...[]SkippedLanguage) []SkippedLanguage {
	counts := map[string]int{}
	exts := map[string]map[string]bool{}
	for _, list := range lists {
		for _, s := range list {
			counts[s.Lang] += s.Files
			if exts[s.Lang] == nil {
				exts[s.Lang] = map[string]bool{}
			}
			for _, e := range s.Extensions {
				exts[s.Lang][e] = true
			}
		}
	}
	return sortedSkipped(counts, exts)
}

// NotCode returns the kind of a file that is not source code but worth
// naming when it is left out (sql, yaml, terraform, razor, ...), or "".
func NotCode(path string) string {
	return notCode[strings.ToLower(filepath.Ext(path))]
}

// ListSourceFilesReport is ListSourceFiles that also returns every other
// file under root, for SkippedFiles. Some of those are read by another
// reader (Markdown, OpenAPI specs); the caller removes them.
func ListSourceFilesReport(root string, reg *Registry, ignoreDirNames []string, include ...string) (files, others []string, err error) {
	if reg == nil {
		reg = NewRegistry()
	}
	err = WalkFilesUnder(root, include, ignoreDirNames, func(path string, d fs.DirEntry) error {
		if reg.Lookup(path) != nil {
			files = append(files, path)
			return nil
		}
		others = append(others, path)
		return nil
	})
	return files, others, err
}

func sortedSkipped(counts map[string]int, exts map[string]map[string]bool) []SkippedLanguage {
	var skipped []SkippedLanguage
	for lang, n := range counts {
		s := SkippedLanguage{Lang: lang, Files: n}
		for e := range exts[lang] {
			s.Extensions = append(s.Extensions, e)
		}
		sort.Strings(s.Extensions)
		skipped = append(skipped, s)
	}
	sort.Slice(skipped, func(i, j int) bool {
		if skipped[i].Files != skipped[j].Files {
			return skipped[i].Files > skipped[j].Files
		}
		return skipped[i].Lang < skipped[j].Lang
	})
	return skipped
}

// FormatSkippedLanguages renders skipped languages for the index summary:
// "rust (812 .rs files), vue (3 .vue files)".
func FormatSkippedLanguages(skipped []SkippedLanguage) string {
	parts := make([]string, 0, len(skipped))
	for _, s := range skipped {
		noun := "files"
		if s.Files == 1 {
			noun = "file"
		}
		parts = append(parts, s.Lang+" ("+strconv.Itoa(s.Files)+" "+strings.Join(s.Extensions, "/")+" "+noun+")")
	}
	return strings.Join(parts, ", ")
}
