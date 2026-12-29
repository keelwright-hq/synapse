package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// `return View(model)` in an MVC controller runs the framework's View, not
// the action `View(Guid id)` the controller declares.
func TestCSharpBareCallToLibraryBaseMethod(t *testing.T) {
	root := t.TempDir()
	writeCS(t, root, "src/ProvidersController.cs", `using Microsoft.AspNetCore.Mvc;
namespace Shop;
public class EditModel { }
public class TenantScope { public static implicit operator Guid(TenantScope s) { return s.Id; } public Guid Id; }
public class ProvidersController : Controller
{
    public IActionResult View(Guid id) { return null; }
    public IActionResult Create() { return View(new EditModel()); }
    public IActionResult Post(EditModel model) { return this.View(model); }
    public IActionResult Show(Guid id) { return View(id); }
    public IActionResult Unknown() { return View(Load()); }
    public IActionResult Scoped(TenantScope scope) { return View(scope); }
    public IActionResult Foreign(Elsewhere.Model m) { return View(m); }
    object Load() { return null; }
}
`)
	// No base class outside the repo: nothing else can take the call.
	writeCS(t, root, "src/Plain.cs", `namespace Shop;
public class Plain : IDisposable
{
    public void Find(Guid id) { }
    public void Use(EditModel key) { Find(key); }
}
`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	const c = "method:src/ProvidersController.cs#ProvidersController."
	for id, want := range map[string]string{
		c + "Create()":                             "symbol:View",
		c + "Post(EditModel)":                      "symbol:View",
		c + "Show(Guid)":                           "ProvidersController.View(Guid)",
		c + "Unknown()":                            "ProvidersController.Load() ProvidersController.View(Guid)",
		c + "Scoped(TenantScope)":                  "ProvidersController.View(Guid)",
		c + "Foreign(Elsewhere.Model)":             "ProvidersController.View(Guid)",
		"method:src/Plain.cs#Plain.Use(EditModel)": "Plain.Find(Guid)",
	} {
		if got := linksOf(t, store, graph.NodeID(id), parse.EdgeCalls); got != want {
			t.Errorf("%s calls\n  %q, want\n  %q", id, got, want)
		}
	}
}

// A bare call in a property, a field initializer or a finalizer is recorded on
// the type, and links to the type's own or inherited method, not to another
// type's method of that name.
func TestCSharpBareCallOutsideMethods(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Settings.cs": `namespace Shop;
public class ViewModel { protected void Changed() { } }
public class Settings : ViewModel
{
    private double _latitude;
    private int _limit = ReadLimit();
    public double Latitude { get => _latitude; set { _latitude = value; UpdateLatitude(); Changed(); Reload(); } }
    ~Settings() { Close(); }
    private void UpdateLatitude() { }
    private static int ReadLimit() => 1;
    private void Close() { }
}
`,
		"Other.cs": `namespace Shop;
public class Other { public void Reload() { } }
`,
	})
	const want = "Settings.Close() Settings.ReadLimit() Settings.UpdateLatitude() ViewModel.Changed() symbol:Reload"
	if got := linksOf(t, store, "type:Settings.cs#Settings", parse.EdgeCalls); got != want {
		t.Errorf("Settings calls\n  %q, want\n  %q", got, want)
	}
}
