package index

import (
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

func TestCSConventionalRoutes(t *testing.T) {
	modules := map[string]graph.Node{
		"Program.cs": {Props: map[string]string{parse.PropHTTPCSPatterns: strings.Join([]string{
			parse.EncodeRecord(parse.CSDefaultPattern, "", "", ""),
			parse.EncodeRecord("blog/{*slug}", "", "Blog", "Article"),
			parse.EncodeRecord("{area:exists}/{controller=Home}/{action=Index}", "", "", ""),
			parse.EncodeRecord("v{version}/{controller}/{id:int}", "", "", "Show"),
		}, ",")}},
		"HomeController.cs": {Props: map[string]string{parse.PropHTTPCSActions: strings.Join([]string{
			parse.EncodeRecord("Home", "Index", "*", "", "Index", "3"),
			parse.EncodeRecord("Blog", "Article", "GET", "", "Article", "9"),
			parse.EncodeRecord("Items", "Show", "*", "", "Show", "12"),
			parse.EncodeRecord("Reports", "Index", "*", "admin", "Index", "20"),
		}, ",")}},
	}
	var got []string
	for _, r := range csConventionalRoutes(modules, []string{"HomeController.cs", "Program.cs"}) {
		got = append(got, r.method+" "+r.path+" "+r.handler)
	}
	sort.Strings(got)
	want := []string{
		"* / Index",
		"* /admin/reports Index",
		"* /admin/reports/index Index",
		"* /home Index",
		"* /home/index Index",
		"* /home/index/{} Index",
		"* /items/show Show",
		"* /items/show/{} Show",
		"* /{}/items/{} Show", // v{version} is a parameter segment
		"GET /blog Article",
		"GET /blog/article Article",
		"GET /blog/article/{} Article",
		"GET /blog/{} Article",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
