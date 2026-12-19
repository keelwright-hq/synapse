package parse

import (
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
)

func TestReadClojureTrickySyntax(t *testing.T) {
	src := `; comment (not a form
(defn a [] (str \( "a ) string \" with quote" \newline))
#_(defn discarded [])
#_ #_ (one) (two)
(defn ^:private ^{:doc "m"} b [x] #(inc %) #{1 2} #"re(gex" @x 'q ` + "`" + `(c ~x ~@x))
#?(:clj (defn c [] 1) :cljs (defn c [] 2))
#:user{:id 1}
#inst "2026-01-01"
(defn d [] (println "unterminated"
`
	forms := readClojure([]byte(src))
	var heads []string
	for _, f := range forms {
		if f.prefix == "#?" {
			heads = append(heads, "#?")
			continue
		}
		if f.kind == cljList && len(f.kids) > 1 {
			heads = append(heads, f.kids[1].text)
		} else {
			heads = append(heads, "other")
		}
	}
	if got := strings.Join(heads, ","); got != "a,b,#?,other,other,d" {
		t.Fatalf("top-level forms = %s", got)
	}
	if forms[0].line != 2 || forms[0].endLine != 2 {
		t.Errorf("a spans %d-%d, want 2-2", forms[0].line, forms[0].endLine)
	}
	if b := forms[1].kids[1]; len(b.meta) != 2 {
		t.Errorf("b has %d metadata forms, want 2", len(b.meta))
	}
}

func TestExtractClojureHyphenatedNamesAndLines(t *testing.T) {
	src := []byte(`(ns app.api.core
  (:require [app.db.users :as users]))

(defn post-feature
  "Creates a feature."
  [req]
  (users/save-user! (:user req)))

(defn- wrap-session [h] h)
`)
	res := extractClojure("src/app/api/core.clj", src)
	byID := map[graph.NodeID]graph.Node{}
	for _, n := range res.Nodes {
		byID[n.ID] = n
	}
	pf, ok := byID["func:src/app/api/core.clj#post-feature"]
	if !ok {
		t.Fatalf("no post-feature node; nodes %v", res.Nodes)
	}
	if pf.Props["start_line"] != "4" || pf.Props["end_line"] != "7" || pf.Props[PropDoc] != "Creates a feature." || pf.Props[PropNamespace] != "app.api.core" {
		t.Errorf("post-feature props = %v", pf.Props)
	}
	if ws := byID["func:src/app/api/core.clj#wrap-session"]; ws.Props[PropDeclaredAs] != "defn-" {
		t.Errorf("wrap-session props = %v", ws.Props)
	}
	if mod := byID["module:src/app/api/core.clj"]; mod.Name != "app.api.core" {
		t.Errorf("module name = %q", mod.Name)
	}
	found := false
	for _, e := range res.Edges {
		if e.From == pf.ID && e.To == "symbol:app.db.users.save-user!" && e.Type == EdgeCalls {
			found = true
		}
	}
	if !found {
		t.Errorf("no call from post-feature to app.db.users.save-user!; edges %v", res.Edges)
	}
}
