package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// Bitwarden: IOrganizationRepository inherits GetByIdAsync from an
// IRepository<T, TId> declared in another workspace member, the class that
// implements it is in a third, and extension methods live anywhere.
func TestWorkspaceCSharpInheritedMembersAndExtensions(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-inherited")
	data := t.TempDir()
	const (
		repo   = "repo://shared/src/Repository.cs#method:"
		sinks  = "repo://shared/src/Sinks.cs#method:"
		orders = "repo://shared/src/Orders.cs#method:"
	)
	want := map[string][]string{
		// Inherited by the receiver's interface; implemented by a base class
		// of the type that lists it.
		repo + "IRepository.GetByIdAsync(TId)": {"api OrdersController.Remove", "data Repository.GetByIdAsync"},
		repo + "IRepository.DeleteAsync(T)":    {"data Repository.DeleteAsync"},
		// One argument: not IOrderRepository.CreateAsync(order, lines).
		repo + "IRepository.CreateAsync(T)":                                  {"api OrdersController.Add", "data Repository.CreateAsync"},
		orders + "IOrderRepository.CreateAsync(Order,IEnumerable%3CGuid%3E)": {"api OrdersController.AddLines", "data OrderRepository.CreateAsync"},
		orders + "IOrderRepository.GetManyByUserIdAsync(Guid)":               {"data OrderRepository.GetManyByUserIdAsync"},
		// A bare call to a method of a base class in another member.
		repo + "BaseStore.OpenContext()": {"data Repository.GetByIdAsync"},
		// Extension methods: by receiver type, never over a method the type
		// has, and only where the namespace is imported.
		orders + "OrderExtensions.Label(Order)":                                       {"api OrdersController.Print"},
		orders + "Invoice.Label()":                                                    {"api OrdersController.Bill"},
		orders + "OrderExtensions.Barcode(Order,int)":                                 {"api OrdersController.Scan"},
		"repo://api/src/OrdersController.cs#method:ApiExtensions.Shorten(string,int)": {"api OrdersController.Scan"},
		// Equally good overloads tie; one that fits less well is left out.
		sinks + "ISink.Put(string,int,bool)":      {"api SinkUser.Tie"},
		sinks + "ISink.Put(string,int,string)":    {"api SinkUser.Tie"},
		sinks + "ISink.Put(object,object,object)": nil,
		sinks + "IExact.Send(string)":             {"api SinkUser.Pick"},
		sinks + "ILoose.Send(object)":             nil,
		// Two members declare the same extension: the caller's own.
		"repo://api/src/Setup.cs#method:Setup.AddServices(IHostApplicationBuilder)":  {"api Startup.Configure"},
		"repo://data/src/Setup.cs#method:Setup.AddServices(IHostApplicationBuilder)": nil,
	}
	// Twice: the second run has no changed files and must give the same graph.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)
		for sym, callers := range want {
			if got := affectedSymbols(t, ws, data, sym); strings.Join(got, "\n") != strings.Join(callers, "\n") {
				t.Errorf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, strings.Join(got, "\n"), strings.Join(callers, "\n"))
			}
		}
	}
}
