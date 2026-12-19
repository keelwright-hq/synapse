package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A C# interface from a package (no file declares it) gets one external node,
// so `affected IPeopleClient` lists the files that inject or register it.
// Framework types (Task, ILogger) and type parameters get none, and the node
// goes away when nothing uses the name any more.
func TestIndexerCSharpExternalTypes(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("PeopleSync.cs", `using Acme.People.Client;
namespace App;
public sealed class PeopleSync<TItem>
{
    private readonly IPeopleClient _people;
    public PeopleSync(IPeopleClient people, ILogger<PeopleSync<TItem>> log) { _people = people; }
    public Task<int> Run(TItem item) => Task.FromResult(0);
}
`)
	write("Program.cs", `using Acme.People.Client;
var builder = WebApplication.CreateBuilder(args);
builder.Services.AddHttpClient<IPeopleClient, PeopleClient>();
`)
	store := memory.New()
	run := func() {
		t.Helper()
		if _, err := index.New(store).Run(root, index.Options{Workers: 1, Repo: "app"}); err != nil {
			t.Fatal(err)
		}
	}
	run()

	seed, err := rank.ResolveSeed(store, "IPeopleClient")
	if err != nil {
		t.Fatal(err)
	}
	if seed != index.ExternalTypeID("IPeopleClient") {
		t.Fatalf("seed = %s", seed)
	}
	n, err := store.GetNode(seed)
	if err != nil || !index.IsExternalType(n) || n.Props["repo_uri"] != "repo://app/external#type:IPeopleClient" {
		t.Fatalf("node = %+v, %v", n, err)
	}
	res, err := rank.Affected(store, seed, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range res.Files {
		files = append(files, f.Path)
	}
	if len(files) != 2 || files[0] != "PeopleSync.cs" && files[1] != "PeopleSync.cs" {
		t.Fatalf("affected files = %v", files)
	}
	for _, name := range []string{"Task", "ILogger", "TItem", "WebApplication", "string"} {
		if _, err := store.GetNode(index.ExternalTypeID(name)); err != graph.ErrNotFound {
			t.Fatalf("%s: want no external node, got err=%v", name, err)
		}
	}

	// The last user of IPeopleClient goes: so does its node.
	write("PeopleSync.cs", "namespace App;\npublic sealed class PeopleSync { }\n")
	write("Program.cs", "var builder = WebApplication.CreateBuilder(args);\n")
	run()
	if _, err := store.GetNode(index.ExternalTypeID("IPeopleClient")); err != graph.ErrNotFound {
		t.Fatalf("stale IPeopleClient node: err=%v", err)
	}
}
