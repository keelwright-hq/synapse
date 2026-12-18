package parse

import "testing"

func TestGoImportDirName(t *testing.T) {
	for spec, want := range map[string]string{
		"github.com/keelwright-hq/synapse/internal/git": "git",
		"example.com/x/v2":   "x",
		"gopkg.in/yaml.v3":   "yaml.v3",
		"fmt":                "fmt",
		"example.com/v2":     "example.com",
		"example.com/vendor": "vendor",
	} {
		if got := goImportDirName(spec); got != want {
			t.Errorf("goImportDirName(%q) = %q, want %q", spec, got, want)
		}
	}
}

func TestGoFileUnalias(t *testing.T) {
	st := &goFile{aliases: map[string]string{"synapsegit": "git"}}
	for in, want := range map[string]string{
		"synapsegit.AnalyzeReport":   "git.AnalyzeReport",
		"synapsegit.Options.Default": "git.Options.Default",
		"git.AnalyzeReport":          "git.AnalyzeReport",
		"AnalyzeReport":              "AnalyzeReport",
		"x.synapsegit":               "x.synapsegit",
	} {
		if got := st.unalias(in); got != want {
			t.Errorf("unalias(%q) = %q, want %q", in, got, want)
		}
	}
}
