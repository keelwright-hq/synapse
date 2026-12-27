package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// csCallsOf indexes files and returns the calls a method makes, sorted, with
// the file part of each target dropped.
func csCallsOf(t *testing.T, files map[string]string) func(caller string) string {
	t.Helper()
	root := t.TempDir()
	for rel, src := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	return func(caller string) string {
		t.Helper()
		if _, err := store.GetNode(graph.NodeID("method:" + caller)); err != nil {
			t.Fatalf("node %s: %v", caller, err)
		}
		edges, err := store.OutEdges(graph.NodeID("method:"+caller), "calls")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range edges {
			to := string(e.To)
			if i := strings.IndexByte(to, '#'); i >= 0 {
				to = to[i+1:]
			}
			out = append(out, to)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
}

// Bitwarden's SavePolicyCommand: `Run<IPre>(kind, h => h.Before())`. The type
// argument types the lambda parameter when Run takes a delegate of it there.
func TestCSharpLambdaParameterTypedByTypeArgument(t *testing.T) {
	calls := csCallsOf(t, map[string]string{"Save.cs": `namespace Shop;
public interface IPre { Task Before(int id); }
public interface IPost { Task After(int id); }
public class Audit : IPre, IPost { public Task Before(int id) => null; public Task After(int id) => null; }
public class Other { public void Before(int id) { } }
public class Save
{
    public Task One() => Run<IPre>(1, h => h.Before(1));
    public async Task Block() { await Run<IPost>(2, async h => { await h.After(1); }); }
    public Task Library() => Outside.Run<IPre>(1, h => h.Before(1));
    public Task Returns() => Make<IPre>(1, h => h.Before(1));
    public void Twice(Other o)
    {
        Run<IPre>(1, h => h.Before(1));
        Each(o, h => h.Before(1));
    }
    private Task Run<T>(int kind, Func<T, Task> func) => null;
    private Task Make<T>(int kind, Func<object, T> func) => null;
    private void Each(Other o, Action<Other> f) { }
}
`})
	for caller, want := range map[string]string{
		"One()":     "Audit.Before(int) IPre.Before(int) Save.Run(int,Func<T,Task>)",
		"Block()":   "Audit.After(int) IPost.After(int) Save.Run(int,Func<T,Task>)",
		"Library()": "symbol:Outside.Run symbol:h.Before", // its signature is unknown
		"Returns()": "Save.Make(int,Func<object,T>) symbol:h.Before",
		// h means two things in one method, so it has no type.
		"Twice(Other)": "Save.Each(Other,Action<Other>) Save.Run(int,Func<T,Task>) symbol:h.Before",
	} {
		if got := calls("Save.cs#Save." + caller); got != want {
			t.Errorf("%s calls\n got: %s\nwant: %s", caller, got, want)
		}
	}
}

// Overloads told apart by argument types the index can work out.
func TestCSharpOverloadsByArgumentType(t *testing.T) {
	calls := csCallsOf(t, map[string]string{"Query.cs": `namespace Shop;
public interface IHolder { }
public class User : IHolder { public Guid Id { get; set; } }
public class Listing : Vendor.Rows, IHolder { }
public class Request { public User User { get; set; } }
public class Query
{
    public void Enabled(IEnumerable<Guid> ids) { }
    public void Enabled<T>(IEnumerable<T> users) where T : IHolder { }
    public void Enabled(IHolder user) { }
    public void Write(IEnumerable<User> users) { }
    public void Write(Request r) { }
}
public class Caller
{
    private readonly Query _q;
    public void Variable(User user) { _q.Enabled(user); }
    public void Suppressed(User? user) { _q.Enabled(user!); }
    public void Member(Request request) { _q.Enabled(request.User); }
    public void Sequence(IEnumerable<User> users) { _q.Write(users.ToList()); }
    public void Ids(IEnumerable<User> users) { _q.Enabled(users.Select(u => u.Id)); }
    public void Unknown() { _q.Enabled(Load()); }
}
`,
		"First.cs": `namespace Shop;
public class FirstController : Controller { public object View(Guid id) => null; }
`,
		"Second.cs": `namespace Shop;
public class SecondController : Controller { public object Index() => View(new User()); }
`})
	all := "Query.Enabled(IEnumerable<Guid>) Query.Enabled(IEnumerable<T>)"
	for caller, want := range map[string]string{
		"Query.cs#Caller.Variable(User)":              "Query.Enabled(IHolder)",
		"Query.cs#Caller.Suppressed(User?)":           "Query.Enabled(IHolder)",
		"Query.cs#Caller.Member(Request)":             "Query.Enabled(IHolder)",
		"Query.cs#Caller.Sequence(IEnumerable<User>)": "Query.Write(IEnumerable<User>) symbol:users.ToList",
		// The element type is not known, so both sequence overloads stay.
		"Query.cs#Caller.Ids(IEnumerable<User>)": all + " symbol:users.Select",
		"Query.cs#Caller.Unknown()":              all + " Query.Enabled(IHolder) symbol:Load",
		// View is the library base's, not another controller's.
		"Second.cs#SecondController.Index()": "symbol:View",
	} {
		if got := calls(caller); got != want {
			t.Errorf("%s calls\n got: %s\nwant: %s", caller, got, want)
		}
	}
}
