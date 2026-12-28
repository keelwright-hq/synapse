package index_test

import (
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

const (
	// Names that equal the created type's, in the same method.
	csNewClash = `using Shop.Core;
namespace Shop.Api;

public class Clash
{
    public void Param(Other Update) { new Update(1).Adjust(2); Update.Adjust(3); }
    public void Local() { Other Update = null; new Update(1).Adjust(2); Update.Adjust(3); }
    public void Static() { new Parser(1).Adjust(2); Parser.Parse(); }
    public void Two() { new Update(1).Adjust(2); new Parser(1).Adjust(2); }
    public void Factory() { var u = new Update(1).Adjust(2); u.Log(); }
}
`
	csNewModel = `namespace Shop.Core;

public class BaseUpdate { public void Log() { } }
public class Update : BaseUpdate
{
    public Update(int id) { }
    public int Max { get; set; }
    public Update Adjust(int by) => this;
}
public class Batch<T> { public void Send() { } }
public class Other { public void Adjust(int by) { } }
public class Parser
{
    public Parser(int id) { }
    public static Update Parse() => null;
    public void Adjust(int by) { }
}
`
	csNewCallers = `using Shop.Core;
namespace Shop.Api;

public class Callers
{
    public void Plain()
    {
        var u = new Update(1)
            .Adjust(2);
    }
    public void Initializer() { var u = new Update(1) { Max = 3 }.Adjust(2); }
    public void Parens() { (new Update(1)).Adjust(2); }
    public void Inherited() { new Update(1).Log(); }
    public void Generic() { new Batch<int>().Send(); }
    public void Library() { new Unknown().Adjust(2); }
}
`
	// The file declares a property named like the created type.
	csNewShadowed = `using Shop.Core;
namespace Shop.Api;

public class Shadowed
{
    public Other Update { get; set; }
    public void Run() { new Update(1).Adjust(2); Update.Adjust(3); }
}
`
)

// A call on a new object links to the method of the type it creates, in one
// repository.
func TestIndexerCSharpCallOnNewObject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "Model.cs", csNewModel)
	writeFile(t, root, "Callers.cs", csNewCallers)
	writeFile(t, root, "Shadowed.cs", csNewShadowed)
	writeFile(t, root, "Clash.cs", csNewClash)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2, Repo: "shop"}); err != nil {
		t.Fatal(err)
	}
	const adjust = graph.NodeID("method:Model.cs#Update.Adjust(int)")
	const other = graph.NodeID("method:Model.cs#Other.Adjust(int)")
	const parser = graph.NodeID("method:Model.cs#Parser.Adjust(int)")
	const parseIt = graph.NodeID("method:Model.cs#Parser.Parse()")
	const log = graph.NodeID("method:Model.cs#BaseUpdate.Log()")
	for from, want := range map[graph.NodeID][]graph.NodeID{
		"method:Callers.cs#Callers.Plain()":       {adjust},
		"method:Callers.cs#Callers.Initializer()": {adjust},
		"method:Callers.cs#Callers.Parens()":      {adjust},
		"method:Callers.cs#Callers.Inherited()":   {log},
		"method:Callers.cs#Callers.Generic()":     {"method:Model.cs#Batch.Send()"},
		"method:Callers.cs#Callers.Library()":     nil,
		"method:Shadowed.cs#Shadowed.Run()":       {adjust, other},
		"method:Clash.cs#Clash.Param(Other)":      {adjust, other},
		"method:Clash.cs#Clash.Local()":           {adjust, other},
		"method:Clash.cs#Clash.Static()":          {parser, parseIt},
		"method:Clash.cs#Clash.Two()":             {adjust, parser},
		"method:Clash.cs#Clash.Factory()":         {adjust, log},
	} {
		got := edgeTargets(t, store, from, parse.EdgeCalls)
		for to := range got {
			if strings.HasPrefix(string(to), "symbol:") {
				delete(got, to)
			}
		}
		ok := len(got) == len(want)
		for _, w := range want {
			ok = ok && got[w]
		}
		if !ok {
			t.Errorf("%s calls %v, want %v", from, got, want)
		}
	}
}

// The created type is in another workspace member.
func TestLinkWorkspaceCallsOnNewObject(t *testing.T) {
	coreRoot, apiRoot := t.TempDir(), t.TempDir()
	writeFile(t, coreRoot, "Model.cs", csNewModel)
	writeFile(t, apiRoot, "Callers.cs", csNewCallers)
	writeFile(t, apiRoot, "Shadowed.cs", csNewShadowed)
	writeFile(t, apiRoot, "Clash.cs", csNewClash)
	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"core", coreRoot}, {"api", apiRoot}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	overlay := memory.New()
	if _, err := index.LinkWorkspaceTypes(members, overlay); err != nil {
		t.Fatal(err)
	}
	const core = "repo://core/Model.cs#method:"
	for from, want := range map[string][]graph.NodeID{
		"Callers.cs#method:Callers.Plain()":       {core + "Update.Adjust(int)"},
		"Callers.cs#method:Callers.Initializer()": {core + "Update.Adjust(int)"},
		"Callers.cs#method:Callers.Inherited()":   {core + "BaseUpdate.Log()"},
		"Callers.cs#method:Callers.Library()":     nil,
		"Shadowed.cs#method:Shadowed.Run()":       {core + "Update.Adjust(int)", core + "Other.Adjust(int)"},
		"Clash.cs#method:Clash.Param(Other)":      {core + "Update.Adjust(int)", core + "Other.Adjust(int)"},
		"Clash.cs#method:Clash.Local()":           {core + "Update.Adjust(int)", core + "Other.Adjust(int)"},
		"Clash.cs#method:Clash.Static()":          {core + "Parser.Adjust(int)", core + "Parser.Parse()"},
		"Clash.cs#method:Clash.Factory()":         {core + "Update.Adjust(int)", core + "BaseUpdate.Log()"},
	} {
		got := edgeTargets(t, overlay, graph.NodeID("repo://api/"+from), parse.EdgeCalls)
		ok := len(got) == len(want)
		for _, w := range want {
			ok = ok && got[w]
		}
		if !ok {
			t.Errorf("%s calls %v, want %v", from, got, want)
		}
	}
}
