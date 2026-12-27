package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

const (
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
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2, Repo: "shop"}); err != nil {
		t.Fatal(err)
	}
	const adjust = graph.NodeID("method:Model.cs#Update.Adjust(int)")
	const other = graph.NodeID("method:Model.cs#Other.Adjust(int)")
	const library, shadowed = graph.NodeID("method:Callers.cs#Callers.Library()"), graph.NodeID("method:Shadowed.cs#Shadowed.Run()")
	for from, want := range map[graph.NodeID]graph.NodeID{
		"method:Callers.cs#Callers.Plain()":       adjust,
		"method:Callers.cs#Callers.Initializer()": adjust,
		"method:Callers.cs#Callers.Parens()":      adjust,
		"method:Callers.cs#Callers.Inherited()":   "method:Model.cs#BaseUpdate.Log()",
		"method:Callers.cs#Callers.Generic()":     "method:Model.cs#Batch.Send()",
		shadowed:                                  other, // the property, not the type
	} {
		if got := edgeTargets(t, store, from, parse.EdgeCalls); !got[want] {
			t.Errorf("%s calls %v, want %s", from, got, want)
		}
	}
	for _, from := range []graph.NodeID{library, shadowed} {
		if got := edgeTargets(t, store, from, parse.EdgeCalls); got[adjust] {
			t.Errorf("%s must not link to Update.Adjust: %v", from, got)
		}
	}
}

// The created type is in another workspace member.
func TestLinkWorkspaceCallsOnNewObject(t *testing.T) {
	coreRoot, apiRoot := t.TempDir(), t.TempDir()
	writeFile(t, coreRoot, "Model.cs", csNewModel)
	writeFile(t, apiRoot, "Callers.cs", csNewCallers)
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
	for from, want := range map[string]graph.NodeID{
		"Callers.Plain()":       "repo://core/Model.cs#method:Update.Adjust(int)",
		"Callers.Initializer()": "repo://core/Model.cs#method:Update.Adjust(int)",
		"Callers.Inherited()":   "repo://core/Model.cs#method:BaseUpdate.Log()",
	} {
		got := edgeTargets(t, overlay, graph.NodeID("repo://api/Callers.cs#method:"+from), parse.EdgeCalls)
		if !got[want] {
			t.Errorf("%s calls %v, want %s", from, got, want)
		}
	}
}
