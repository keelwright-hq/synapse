package parse_test

import (
	"path/filepath"
	"strings"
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
			// Rails verbs: to:, =>, controller:/action:, the action named by
			// the path, match via:, root, a redirect, optional segments.
			file: "config/routes.rb",
			src: `Rails.application.routes.draw do
  root "pages#home"
  get "photos/search"
  get "photos/:id/preview" => "photos#preview", as: :preview
  post "/uploads", to: "media/uploads#create"
  patch "profile(/:section)", controller: :profiles, action: :update
  match "ping", to: "health#show", via: [:get, :head]
  get "/old", to: redirect("/new")
  get "help" => :help
  delete "sessions" => "sessions#destroy"
end
`,
			routes: "GET|/||pages#home|2,GET|/photos/search||photos#search|3,GET|/photos/:id/preview||photos#preview|4," +
				"POST|/uploads||media/uploads#create|5,PATCH|/profile||profiles#update|6," +
				"GET|/ping||health#show|7,HEAD|/ping||health#show|7,GET|/old|||8,GET|/help|||9," +
				"DELETE|/sessions||sessions#destroy|10",
		},
		{
			// Prefixes: namespace (path and module), scope with a path,
			// path:, module: and an optional locale, controller blocks, and
			// a mount inside a namespace.
			file: "config/routes.rb",
			src: `Rails.application.routes.draw do
  namespace :admin do
    get "stats", to: "dashboard#stats"
    namespace :v2, path: "version-2" do
      get "audit", to: "audit#index"
    end
    mount Sidekiq::Web => "/jobs"
  end
  scope "(:locale)" do
    scope "/api", module: "api" do
      get "widgets/suggest", to: "widgets#suggest"
    end
  end
  scope path: "/billing", controller: :invoices do
    get "due", action: :due
  end
  controller :sessions do
    post "login" => :create
  end
end
`,
			routes: "GET|/admin/stats||admin/dashboard#stats|3,GET|/admin/version-2/audit||admin/v2/audit#index|5," +
				"GET|/api/widgets/suggest||api/widgets#suggest|11,GET|/billing/due||invoices#due|15," +
				"POST|/login||sessions#create|18",
			mounts: "/admin/jobs||::Sidekiq::Web|",
		},
		{
			// resources and resource: the default actions, only:/except:,
			// path:, controller:, nesting, member and collection, on:.
			file: "config/routes/api.rb",
			src: `namespace :api do
  resources :widgets, only: [:index, :show] do
    resources :parts, except: [:new, :edit, :update, :destroy]
    member do
      post :archive
    end
    collection do
      get :suggest
    end
    get :preview, on: :member
    get :stats
  end
  resource :profile, only: [:show, :update]
  resources :images, path: "pics", controller: "media", only: :show
end
`,
			routes: "GET|/api/widgets||api/widgets#index|2,GET|/api/widgets/:id||api/widgets#show|2," +
				"GET|/api/widgets/:widget_id/parts||api/parts#index|3,POST|/api/widgets/:widget_id/parts||api/parts#create|3," +
				"GET|/api/widgets/:widget_id/parts/:id||api/parts#show|3," +
				"POST|/api/widgets/:id/archive||api/widgets#archive|5,GET|/api/widgets/suggest||api/widgets#suggest|8," +
				"GET|/api/widgets/:id/preview||api/widgets#preview|10,GET|/api/widgets/:widget_id/stats||api/widgets#stats|11," +
				"GET|/api/profile||api/profiles#show|13,PATCH|/api/profile||api/profiles#update|13,PUT|/api/profile||api/profiles#update|13," +
				"GET|/api/pics/:id||api/media#show|14",
		},
		{
			// An engine's routes are served where the app mounts it.
			file: "engines/admin/config/routes.rb",
			src: `Admin::Engine.routes.draw do
  resources :users, only: :index
end
`,
			routes:  "GET|/users|::Admin::Engine|admin/users#index|2",
			routers: "::Admin::Engine|||app",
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

// Ruby clients: Faraday connections (relative paths join the base path, '/x'
// replaces it), HTTParty classes with base_uri, Net::HTTP class methods,
// request objects and instances, and a wrapper method.
func TestRubyHTTPClientRecords(t *testing.T) {
	src := `module Shop
  class WidgetsClient
    BASE = ENV.fetch("WIDGETS_URL")

    def initialize(base = ENV["WIDGETS_URL"])
      @conn = Faraday.new(url: "#{base}/api/v1") do |f|
        f.request :json
      end
    end

    def suggest(q)
      @conn.get("widgets/suggest", q: q)
    end

    def show(id)
      @conn.get("/health/#{id}")
    end

    def create(body)
      connection.post("widgets/new", body.to_json)
    end

    def fetch_path(path)
      @conn.get(path)
    end

    def stats
      fetch_path("/api/v1/widgets/stats")
    end

    def raw(kind)
      @conn.run_request(:delete, "widgets/#{kind}", nil, nil)
    end

    def blocky
      @conn.get { |req| req.url "widgets/blocky" }
    end

    private

    def connection
      @connection ||= Faraday.new(url: BASE + "/internal")
    end
  end
end

class OrdersApi
  include HTTParty
  base_uri ENV.fetch("ORDERS_URL") + "/api"

  def self.list
    get("/orders")
  end

  def line(id)
    self.class.get("/orders/#{id}/lines")
  end
end

def ping
  OrdersApi.post("/orders/ping")
  HTTParty.get("https://billing.example.com/api/invoices/latest")
end

def net
  uri = URI("#{ENV['PAY_URL']}/api/payments/recent")
  Net::HTTP.get(uri)
  Net::HTTP.post_form(URI.parse(ENV["PAY_URL"] + "/api/payments"), {})
  http = Net::HTTP.new("ledger.internal", 443)
  http.get("/api/ledger/entries")
  req = Net::HTTP::Post.new("/api/ledger/entries")
  http.request(req)
  Net::HTTP.start(URI(ENV["AUDIT_URL"]).host) do |h|
    h.request_get("/api/audit/events")
  end
end

describe "x" do
  it "y" do
    get "/api/v1/widgets/suggest"
  end
end
`
	path := filepath.Join(t.TempDir(), "lib", "clients.rb")
	mustWrite(t, path, src)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, n := range res.Nodes {
		for _, k := range []string{parse.PropHTTPCalls, parse.PropHTTPWrapper, parse.PropEnvReads} {
			if v := n.Props[k]; v != "" {
				name := string(n.ID)
				if i := strings.Index(name, "#"); i >= 0 {
					name = name[i+1:]
				} else {
					name = "module"
				}
				got[name+" "+k] = v
			}
		}
	}
	want := map[string]string{
		"net http_calls": "direct|||GET|PAY_URL|/api/payments/recent||67,direct|||POST|PAY_URL|/api/payments||68," +
			"direct|||GET|//|/api/ledger/entries||70,direct|||POST|//|/api/ledger/entries||71,direct|||GET|AUDIT_URL|/api/audit/events||74",
		"net env_reads":                         "PAY_URL,AUDIT_URL",
		"ping http_calls":                       "direct|||POST|ORDERS_URL|/api/orders/ping||61,direct|||GET|//|/api/invoices/latest||62",
		"OrdersApi.line http_calls":             "direct|||GET|ORDERS_URL|/api/orders/{}/lines||56",
		"OrdersApi.list http_calls":             "direct|||GET|ORDERS_URL|/api/orders||52",
		"WidgetsClient.blocky http_calls":       "direct|||GET|WIDGETS_URL|/api/v1/widgets/blocky||36",
		"WidgetsClient.create http_calls":       "direct|||POST|WIDGETS_URL|/internal/widgets/new||20",
		"WidgetsClient.fetch_path http_wrapper": "0|GET|WIDGETS_URL",
		"WidgetsClient.initialize env_reads":    "WIDGETS_URL",
		"WidgetsClient.raw http_calls":          "direct|||DELETE|WIDGETS_URL|/api/v1/widgets/{}||32",
		"WidgetsClient.show http_calls":         "direct|||GET|WIDGETS_URL|/health/{}||16",
		"WidgetsClient.stats http_calls":        "wrapper|fetch_path|0|*|/|/api/v1/widgets/stats||28",
		"WidgetsClient.suggest http_calls":      "direct|||GET|WIDGETS_URL|/api/v1/widgets/suggest||12",
		"module env_reads":                      "WIDGETS_URL,ORDERS_URL,PAY_URL,AUDIT_URL",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %q\nwant %q", k, got[k], w)
		}
	}
	for k, v := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected %s = %q", k, v)
		}
	}
}
