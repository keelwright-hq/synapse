package parse_test

import (
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/parse"
)

func TestRubyHTTPRecords(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		file, src       string
		routes, routers string
		mounts          string
	}{
		{
			// Padrino: `map:` replaces the controller path, a map starting
			// with '/' also skips the controller's own map; :index is the
			// controller root; `with:` appends parameters.
			file: "app/controllers/widgets.rb",
			src: `Widgets::App.controllers :widgets do
  get :suggest, map: "/v1/widgets/suggest" do
  end
  get(:index) { }
  post :show, :with => [:id, :slug] do
  end
end
Widgets::App.controllers :admin, map: "/v1/admin" do
  get :stats, map: "stats" do
  end
  delete :purge, map: "/purge" do
  end
end
`,
			routes: "GET|/v1/widgets/suggest|::Widgets::App||2,GET|/widgets|::Widgets::App||4," +
				"POST|/widgets/show/:id/:slug|::Widgets::App||5,GET|/v1/admin/stats|::Widgets::App||9," +
				"DELETE|/purge|::Widgets::App||11",
		},
		{
			// Grape: prefix and path version on the class, nested resources,
			// route_param, a bare `get`, and a mount of another API.
			file: "api/root.rb",
			src: `module Api
  class Root < Grape::API
    prefix :api
    version "v2", using: :path
    resource :orders do
      get do
      end
      route_param :id do
        get "lines/#{x}" do
        end
      end
    end
    mount V3::Things => "/things"
  end
  class Header < Grape::API
    version "v1", using: :header
    get :ping do
    end
  end
end
`,
			routes:  "GET|/orders|::Api::Root||6,GET|/orders/:id/lines/{}|::Api::Root||9,GET|/ping|::Api::Header||17",
			routers: "::Api::Header|||app,::Api::Root|/api/v2||app",
			mounts:  "/things|::Api::Root|::V3::Things|",
		},
		{
			// Classic Sinatra at the top level, and config.ru mounting it.
			file: "config.ru",
			src: `require "sinatra"
get "/hi/:name" do
end
map "/legacy" do
  map "/v1" do
    run Sinatra::Application
  end
end
`,
			routes: "GET|/hi/:name|::Sinatra::Application||2",
			mounts: "/legacy/v1||::Sinatra::Application|",
		},
		{
			file:   "config/apps.rb",
			src:    `Padrino.mount("admin_panel", app_file: "x").to("/admin")` + "\n" + `Padrino.mount("Api", app_class: "Api::App").to("/api")` + "\n",
			mounts: "/admin||::AdminPanel|,/api||::Api::App|",
		},
		{
			// A request spec's `get` and a client's `conn.get` are not routes.
			file: "spec/widgets_spec.rb",
			src: `describe "widgets" do
  it "works" do
    get "/api/v1/widgets/suggest"
  end
end
class Client
  def fetch
    conn.get("/x") { |r| r }
  end
end
`,
		},
	}
	for _, c := range cases {
		path := filepath.Join(root, filepath.FromSlash(c.file))
		mustWrite(t, path, c.src)
		res, err := parse.ParseFile(parse.NewRegistry(), path)
		if err != nil {
			t.Fatal(err)
		}
		var mod map[string]string
		for _, n := range res.Nodes {
			if n.Kind == parse.KindModule {
				mod = n.Props
			}
		}
		for prop, want := range map[string]string{parse.PropHTTPRoutes: c.routes, parse.PropHTTPRouters: c.routers, parse.PropHTTPMounts: c.mounts} {
			if got := mod[prop]; got != want {
				t.Errorf("%s: %s = %q\nwant %q", c.file, prop, got, want)
			}
		}
	}
}
