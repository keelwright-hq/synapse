package parse

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// maxConstValue caps the string values kept on constant nodes; longer
// literals (SQL, templates) are not names anyone looks up.
const maxConstValue = 200

func constID(path, name string) graph.NodeID {
	return graph.NodeID(fmt.Sprintf("const:%s#%s", path, name))
}

// putConstant records a top-level constant bound to a string literal, with
// its value, contained by parent.
func (b *builder) putConstant(decl *tree_sitter.Node, parent graph.NodeID, name, value string) {
	if name == "" || name == "_" || len(value) > maxConstValue {
		return
	}
	id := constID(b.path, name)
	b.putSpan(decl, graph.Node{
		ID: id, Kind: KindConstant, Name: name, Path: b.path,
		Props: map[string]string{PropConstValue: value},
	})
	b.edge(parent, id, EdgeContains)
}

// looksLikeConstName reports an UPPER_CASE name (ORDERS_TOPIC, MAX2), the
// shape of a constant in Python and JS/TS.
func looksLikeConstName(name string) bool {
	if len(name) < 2 || !(name[0] >= 'A' && name[0] <= 'Z' || name[0] == '_') {
		return false
	}
	letter := false
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z':
			letter = true
		case c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
	}
	return letter
}

// stringLiteral returns the value of a plain string literal node: Go
// interpreted and raw strings, Python strings without interpolation or
// prefixes other than r/u, JS/TS strings and templates without substitutions.
func stringLiteral(b *builder, n *tree_sitter.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	text := b.text(n)
	switch n.Kind() {
	case "interpreted_string_literal":
		v, err := strconv.Unquote(text)
		return v, err == nil
	case "raw_string_literal":
		return trimPair(text, "`")
	case "string":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if k := n.NamedChild(i).Kind(); k == "interpolation" || k == "escape_interpolation" {
				return "", false
			}
		}
		// Python: strip an r/u prefix; b and f strings are not names.
		s := text
		for len(s) > 0 && (s[0] == 'r' || s[0] == 'R' || s[0] == 'u' || s[0] == 'U') {
			s = s[1:]
		}
		for _, q := range []string{`"""`, `'''`, `"`, `'`} {
			if len(s) >= 2*len(q) && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
				return s[len(q) : len(s)-len(q)], true
			}
		}
		return "", false
	case "template_string":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if n.NamedChild(i).Kind() == "template_substitution" {
				return "", false
			}
		}
		return trimPair(text, "`")
	}
	return "", false
}

// trimPair strips one delimiter from each end.
func trimPair(text, q string) (string, bool) {
	if len(text) < 2*len(q) || !strings.HasPrefix(text, q) || !strings.HasSuffix(text, q) {
		return "", false
	}
	return text[len(q) : len(text)-len(q)], true
}

// jsTopLevelConsts records `const NAME = "..."` (or a template without
// substitutions) declared at module level in JS/TS.
func jsTopLevelConsts(b *builder, n *tree_sitter.Node, module graph.NodeID) {
	if n.Kind() != "lexical_declaration" || n.ChildCount() == 0 || b.text(n.Child(0)) != "const" {
		return
	}
	// Directly in the program, or `export const` there; not in a top-level
	// if/for/try block, where current is also empty.
	parent := n.Parent()
	if parent != nil && parent.Kind() == "export_statement" {
		parent = parent.Parent()
	}
	if parent == nil || parent.Kind() != "program" {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		decl := n.NamedChild(i)
		if decl == nil || decl.Kind() != "variable_declarator" {
			continue
		}
		name := field(decl, "name")
		if name == nil || name.Kind() != "identifier" {
			continue
		}
		if v, ok := stringLiteral(b, field(decl, "value")); ok {
			b.putConstant(decl, module, b.text(name), v)
		}
	}
}
