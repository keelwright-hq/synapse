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

// ListSourceFilesReport is ListSourceFiles that also counts the files of
// languages Synapse has no parser for, most files first.
func ListSourceFilesReport(root string, reg *Registry, ignoreDirNames []string, include ...string) ([]string, []SkippedLanguage, error) {
	if reg == nil {
		reg = NewRegistry()
	}
	var files []string
	counts := map[string]int{}
	exts := map[string]map[string]bool{}
	err := WalkFilesUnder(root, include, ignoreDirNames, func(path string, d fs.DirEntry) error {
		if reg.Lookup(path) != nil {
			files = append(files, path)
			return nil
		}
		if lang := UnsupportedLanguage(path); lang != "" {
			counts[lang]++
			if exts[lang] == nil {
				exts[lang] = map[string]bool{}
			}
			exts[lang][strings.ToLower(filepath.Ext(path))] = true
		}
		return nil
	})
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
	return files, skipped, err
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
