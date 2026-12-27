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
