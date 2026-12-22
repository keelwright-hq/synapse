# HTTP route and client linking

Synapse links HTTP client calls to the route handlers that serve them, in
another workspace member or in the caller's own repo (a Next.js page calling
its `app/api` routes), without OpenAPI, GraphQL or protobuf files. The
links feed `synapse query services`, and `affected` / `dependencies` follow
them across repos.

## What is extracted

At parse time, JS/TS, Python, C# and Ruby files record routes, router mounts and client
calls as props on their module and function nodes. At index time Synapse
resolves them into graph facts.

**Routes** become `operation` nodes with `source=code`, at their full path:

| Framework | Recognized |
|-----------|------------|
| Express, Hono, Koa | `x.get/post/put/patch/delete/all(path, …handlers)`, `router.route(path).get(h)`, `app.use(prefix, router)`, `app.route(prefix, sub)`; routers from `express()`, `express.Router()`, `new Hono()` |
| FastAPI, Flask | `@router.get(path)`, `@app.route(path, methods=[…])`, `APIRouter(prefix=…)`, `include_router(r, prefix=…)`, `Blueprint(url_prefix=…)`, `register_blueprint` |
| Next.js | `app/**/route.ts` exporting `GET`/`POST`/…, and `pages/api/**` |
| ASP.NET Core (C#) | Controller attribute routes: `[Route]` on the class and action, `[HttpGet]`/`[HttpPost]`/`[HttpPut]`/`[HttpDelete]`/`[HttpPatch]`/`[HttpHead]`/`[HttpOptions]` with or without a template, `[controller]`/`[action]`/`[area]` tokens, action templates starting with `/` or `~/`, `[NonAction]` skipped. Minimal APIs: `MapGet`/`MapPost`/`MapPut`/`MapDelete`/`MapPatch`/`MapMethods`, under `MapGroup` prefixes built in the same file (a group variable or a chain). Conventional routes: `MapControllerRoute`, `MapAreaControllerRoute`, `MapDefaultControllerRoute` and `MapRoute` patterns (`{controller=Home}`, `{action=Index}`, `{id?}`, `{*slug}`, constraints, `defaults: new { controller, action }`) joined with the public actions of `*Controller` classes that have no attribute route, in any file of the repo, with `[Area]`, `[ActionName]` and verb attributes. Each action gets the full path and the shorter paths its defaults allow (`/`, `/home`, `/home/index`, `/home/index/{}` for `Home/Index`). Literal segments match case-insensitively |
| Sinatra, Padrino, Grape (Ruby) | `get '/x' do` (and other verbs) in an app class or a classic top-level Sinatra file, Sinatra `namespace`. Padrino: `get :name, map: '/x'`, `controllers :name` (also `App.controllers` in another file) with `map:`, `with:` and `:index`. Grape: `prefix`, `version` (path strategy only), `resource`/`resources`/`namespace`/`group`/`segment`, `route_param`. Mounts: `Padrino.mount('Api::App').to('/api')`, `map '/api' do run App end` in `config.ru`, `mount App => '/api'` in a Grape class or Rails `routes.draw` |
| Rails (Ruby) | In `Rails.application.routes.draw`, an engine's `Engine.routes.draw` (served where `mount Engine => '/x'` places it) and `config/routes/*.rb`: `get`/`post`/`put`/`patch`/`delete` with `to: 'c#a'`, `'path' => 'c#a'`, `controller:`/`action:`, `on:`; `match` with `via:`; `root`. Prefixes from `namespace` (`path:`, `module:`), `scope` (a path, `path:`, `module:`, `controller:`), `controller` blocks and `mount`. `resources`/`resource` with `only:`, `except:`, `path:`, `controller:`, `module:`, nesting, `member`, `collection`. The handler is the controller method Rails would call: `api/v1/widgets#suggest` is `suggest` on a class declared as `Api::V1::WidgetsController`, or on a `WidgetsController` nested in those modules in `controllers/api/v1/widgets_controller.rb`; a same-named class in another module is not linked |

- Mount prefixes are composed across files: a mount names an imported router
  (`require('./routes/users')`, `from app.routes import users_router`), which
  is followed to the module that creates it, including through a package
  `__init__.py` that re-exports it.
- A same-file helper that mounts its arguments
  (`function mount(suffix, ...h) { app.use(`/v1${suffix}`, ...h) }`) is
  expanded at its call sites.
- The handler is the named function passed to the route, or the route file's
  module for an inline callback. It `implements` the route.

**Test and mock routes** are kept as nodes but marked `test=1`, with
`test_reason=path`, `test_reason=msw` or `test_reason=handler`, and the binder
does not use them to serve calls:

- Routes in test, mock or fixture code: a directory named `test`, `tests`,
  `__tests__`, `spec`, `specs`, `mock`, `mocks`, `__mocks__`, `fixture(s)`,
  `__fixtures__`, `testdata`, `e2e` or `cypress`; a .NET test project
  (`Orders.Api.Tests/`, `*.IntegrationTests/`); or a test-named file
  (`*.test.ts`, `*.spec.js`, `*.mock.ts`, `*_test.go`, `test_*.py`,
  `*Tests.cs`, `*Test.java`); or a mock-named file, where `mock`, `fake` or
  `stub` (or their plurals) is a part of the name split on `.`, `_` and `-`
  (`mock_server.py`, `fake_api.py`, `orders-mock.ts`) or a camelCase prefix
  (`mockServer.ts`, `FakeOrdersApi.cs`).
- Routes whose handler function is mock-named the same way (`mock_suggest`,
  `fakeOrders`), in any file: `test_reason=handler`.
- Mock Service Worker handlers: `http.get(...)` (or `rest.get(...)` in msw v1)
  on an object imported from `msw`, in any file.

`synapse index --include-test-routes` lets them serve calls again. A real
service that lives under a test-named path is skipped without that flag. Even
with it, a member's own mock routes never count as that member serving a
path, so they don't stop its calls from linking to the real service.

**Client calls** are recorded on the function (or module) that makes them:

- `fetch`, injected fetches (`fetchImpl`), `axios` and `axios.create`
  instances, `got`, `ky`, `httpx` / `requests` and `httpx.Client(base_url=…)`
  instances.
- C#: `HttpClient` `GetAsync`, `GetStringAsync`, `GetFromJsonAsync`,
  `PostAsync`, `PostAsJsonAsync`, `PutAsync`, `PatchAsync`, `DeleteAsync` (and
  the other `*Async` / `*AsJsonAsync` forms) and `SendAsync` with a
  `new HttpRequestMessage(HttpMethod.X, url)`, on a receiver declared
  `HttpClient` or made by `new HttpClient()` / `CreateClient()` in the file.
  The client may also be declared in another file of the same repo: a
  non-private member of a base class (the nearest one that declares the
  name), a member of another part of a `partial` class, or the result of a
  method that returns `HttpClient` or `Task<HttpClient>`
  (`var client = CreateHttpClient()`); see [Limits](#limits) for what is not
  followed. A `BaseAddress` that the base class sets on its member is used
  unless the calling class sets one.
  A `BaseAddress` set in the same file (assignment, object initializer,
  `AddHttpClient("name" | <T>, c => c.BaseAddress = ...)`) is joined as
  HttpClient joins it; `config["A:B"]` and `GetValue<T>("A:B")` give the token
  `A__B`, `Environment.GetEnvironmentVariable("X")` gives `X`. With no known
  base, a relative path is matched by suffix, not as same-origin.
- Ruby: Faraday connections (`Faraday.new(url: base)`; a relative path joins
  the base path, `/x` replaces it), Net::HTTP, and HTTParty classes with
  `base_uri`. Connections are followed within one file only.
- Calls through wrapper functions: a function whose path parameter reaches a
  client (`apiGet(path)`, `request(method, path)`, `BackendClient.get(endpoint)`)
  is a wrapper, and calls to it are client calls. Wrappers of wrappers are
  followed up to five levels.
  In C#, the HTTP method is the one the request is sent with: a verb passed as
  an argument (`Send(HttpMethod.Post, url)`), followed through wrappers of
  wrappers, then the verb of the wrapper's own request, then a wrapper name
  with exactly one verb word (`HttpPostAsync`). A wrapper that sends different
  verbs has an unknown method. A verb held in a field or constant, or passed
  by name (`method: …`), is not read.
- A method named like an HTTP verb on an unresolved receiver
  (`clients.insights.get('/x')`) still counts.

**Strings are evaluated statically**, only as far as literals, templates,
`+`, f-strings, same-file constants, locals and the enclosing function's
parameters go. A URL is read as *base + tail*:

- The leading dynamic part is the base. The identifiers it is built from are
  its *tokens*: env var names (`process.env.X`, `import.meta.env.X`,
  `os.environ["X"]`, `os.getenv("X")`, `ENV["X"]`, `ENV.fetch("X")`, `config.X`), pydantic settings fields
  (`settings.api_url` is `API_URL`, including `validation_alias` names), and
  helper functions, which stand for the env vars they read even from another
  file.
- The rest, from the first literal, is the tail. Parameters become `{}` and the
  query string is dropped.
- A root-relative URL with no base (`fetch('/api/users')`,
  `` fetch(`/api/users/${id}`) ``) is *same-origin*: it goes to whatever served
  the caller. Protocol-relative (`//host/x`) and absolute URLs are not.
- A path with no scheme and no leading `/` (`fetch('api/v1/admin/users')`,
  `` api.get(`api/v1/users/${name}`) ``, `httpx.Client(base_url=...)` then
  `client.get(f"api/v1/users/{n}")`) is read under `/` with no origin, in
  JS/TS, Python and C#. It is matched by suffix only, never as same-origin,
  since a page-relative URL depends on the page. It needs two literal
  segments (`users` and `users/{}` are not read); `./x`, `../x`, `?q`, `#x`,
  `mailto:` and static files (`.html`, `.js`, `.css`, images) are not calls.
  A relative literal passed to a wrapper counts only when the callee looks
  like a request (`get`, `fetch`, `request`, `api`, ...).
- C#: a constant declared in another file (`$"{Routes.ItemsBase}/{t}/items"`,
  `$"{_baseUrl}{Paths.TenantPrefix}{t}/items/count"`, or one in the middle of
  a path) is filled in by the index from the constant the method references,
  picked the same way `query affected <Constant>` finds its users. Only names
  that start with an uppercase letter are tried (`ItemsBase`, `ITEMS_BASE`).
  The value must be a path (`/api/v1` or `api/v1`); the call is then matched
  by suffix. A constant in another workspace member, one whose value has a
  scheme, a query or a space, one that is computed, or one after a leading
  parameter is not filled in, and the call is read as before: the name is
  its base token.
- C#: a URL returned by a helper method (`_paths.Items(t)`, with
  `string Items(string t) => $"{Base(t)}/items"`) is evaluated by the index.
  The helper returns a `string` or `Uri` from one expression or a single
  `return`, and may call other helpers (up to 5 deep). Literal arguments are
  filled in. Through an interface, the implementations must agree. The call
  is matched by suffix.

Normalizers such as `BASE.replace(/\/api$/, '')` are never evaluated, because
only the tail is matched.

## Matching

Calls are matched by the binder, in `synapse index` (one repo) and
`synapse index --workspace`.

1. **Same-origin:** a root-relative call is matched against its own repo's
   routes at exactly that path (no prefix skipped; `/api/health` counts). The
   edge has `provenance=EXTRACTED`, `match=same_origin`. A same-origin call
   its own repo doesn't serve (a frontend whose `/api/*` is proxied to a
   backend member) falls through to inference below. One its own repo serves
   ambiguously (an unknown method against `GET` and `POST` at that path) is
   counted ambiguous and not inferred. Through a wrapper with
   its own base (`apiGet(path)` reading `API_URL`), the call takes the
   wrapper's base and is not same-origin.
2. **Declared:** if the call's tokens name a `base_env` variable of exactly one
   member, the call targets that member. Its `gateway_prefix` is stripped from
   the tail. The edge has `provenance=EXTRACTED`, `match=declared_env`.
3. **Host:** a C# call whose base URL's host is a workspace member's name
   (Aspire `https+http://ordering-api`, set on a typed client through
   `AddHttpClient<T>` in any file of the same member) targets that member,
   even when another member serves the same path. The edge has
   `provenance=EXTRACTED`, `match=host`. A declared `base_env` (step 2) wins.
   A host that is not a member name (a DNS name, `localhost:5001`) is
   ignored.
4. **Inferred:** if no member is declared for the tokens, the tail is matched
   against every member's routes.
   - It needs at least two specific path segments (`api`, `v1`, `health` and the
     like don't count), or one when the client wrote an absolute URL
     (`https://host/…`, with same-file constants inlined) and exactly one
     member has a route at that whole path. That edge has `match=whole_path`.
     A third-party URL whose whole path equals one member's route exactly
     would link too.
   - Exactly one member must have a match.
   - If the caller's own member and another member both match, the call is not
     linked.
   - If only the caller's own member matches, the call links to it with
     `match=own_member`: a client library in the repo of the service it calls.
     A call in test code does not link, nor does one that the matched route's
     own handler makes (a gateway forwarding to an upstream that is not
     indexed). It always needs two specific segments, also for an absolute
     URL.
   - The edge has `provenance=INFERRED` and, for another member's route,
     `match=path_suffix`.

A route matches when its path ends with the tail, segment by segment. A
literal in the call matches the same literal or a route parameter
(`/orders/42` matches `/orders/{id}`). A call's dynamic segment (`{}`) matches
only a route parameter: `/widgets/${id}` does not match `/widgets/suggest`,
and a generic helper calling `/api/v1/${type}/${id}` links nowhere. The part of the route before the tail must be a prefix
that many of the member's routes share (`/api/v1`): that is the part a base URL
supplies. So `/athletes` matches `/api/v1/athletes` but not
`/api/v1/teams/{}/athletes`.

A call whose method is unknown does not link through a parameter that stands
for one of its literals: `* /users/active` does not match `GET /users/{id}`,
unless the route serves every method. All languages.

The best match wins: most literal segments in common, then the shortest
prefix before the tail. A remaining tie is linked only
when it is one declared route mounted at several prefixes; any other tie
leaves the call unlinked.

Members that read another member's declared variable also get an
`env_read` edge from the reading file to that member's service node. That way
`query services` lists the dependency even where no call site matched a route.

## Generated clients

A service that other services call through a generated client package
(NSwag, Kiota, Refit, AutoRest or hand-written) leaves no URL in the calling
code: `edge` injects `IPeopleClient` and calls `services.AddPeopleClient()`,
both from a NuGet package. Two rules link such a file to the service, as a
member-level dependency:

1. **Listed:** a member lists the names other members use to reach it under
   `http.clients` (see Configuration). A file in another member that uses one
   of them as a type (parameter, field, base type, generic argument) or calls a
   method of that name gets an edge to that member's service node,
   `provenance=EXTRACTED`, `match=client_type`, with the names in `client`.
   A name the file's own member declares as a type is its own, not the
   client: `billing`'s own `IPeopleClient` does not link to `people`.
2. **Declared in the service (C# only, no config):** a C# type named
   `*Client` (`IOrdersClient`, not `Client` or `IClient`) that one member
   declares and that member serves HTTP routes, used from another member that
   imports its namespace, links the same way with `provenance=INFERRED`. This
   covers a client package built from the service's own repo. A member that
   serves no routes (a shared contracts library) is not a service and gets no
   link.

`query services --calls-from edge` then lists `people` with
`clients=AddPeopleClient,IPeopleClient` and one site per file:

```
edge calls 1 member(s)
  people client_type_sites=2 clients=AddPeopleClient,IPeopleClient
    src/PeopleRepository.cs:6 PeopleRepository -> via IPeopleClient [client_type]
    src/Program.cs Program -> via AddPeopleClient [client_type]
```

## Configuration

```yaml
version: 1
repos:
  - name: api
    path: ./api
    http:
      base_env: [API_URL, API_BASE_URL]  # env vars other members read to reach api
      gateway_prefix: /api-svc           # stripped from client paths (a gateway in front of api)
      clients: [IApiClient, AddApiClient] # client types or methods other members use to reach api
  - name: web
    path: ./web
```

`http` is optional. Without it, only inferred links are made.

## Queries

```bash
synapse query services --workspace synapse.yaml --consumers-of api --sites 5
synapse query services --workspace synapse.yaml --consumers-of api --depth 3   # callers of callers
synapse query services --workspace synapse.yaml --calls-from web
synapse query affected listUsers --workspace synapse.yaml --repo api           # reaches web's clients
synapse query dependencies loadUsers --workspace synapse.yaml --repo web       # reaches api's handler
```

`--consumers-of` and `--calls-from` list links between members: HTTP and
gRPC calls, and messages sent to a handler in another member (C# MediatR and
event bus, see [impact-queries.md](impact-queries.md)), printed as
`messages=N events=...` with the handler on each site. They end
with `plus N same-member call(s)` when the member also calls its own routes,
and `--calls-from` with `N unlinked call(s) match only a mock route` when
some of its calls reach a path that only a mock serves. `--endpoint
'GET /path'` lists every route at that path, the calls linked to it (same
member included), and, as unlinked callers, call sites whose path matches but
that are linked to no route: the provider is not indexed (Ruby, for one, has
no route extraction yet), only a mock serves it, or the call was ambiguous.
When no provider serves the method asked for, routes at the same path with
another method are listed (`other_methods` in `--json`). A route declared for
every method (Express `app.all`) serves any method.
`--endpoint` also lists code in other members that calls the route through a
client method in the route's own member (`match=client_method`,
`via OrdersClient.ListAsync`). This needs resolved calls between members,
which exist for C# only.

`path` steps from a client call to the route and its handler (`handled_by`).

In workspace mode, `affected` and `dependencies` open every member. `--repo`
only says which member the seed is in. Results print as `repo:path`.

## Limits

These are not linked:

- A call whose path segment is only known at run time to a route with a
  literal there (`/widgets/${id}` to `/widgets/suggest`), even when the value
  would match at run time.
- A real service whose file or handler is mock-named (`fake_news_api.py`):
  it is taken for a mock. `--include-test-routes` links it again.

- Base URLs or paths built in another file: a constant imported from another
  module (C# constants are filled in, see
  [What is extracted](#what-is-extracted)), or a `base` key looked up in a
  map of base URLs.
- C# URL helpers with several returns or a reassigned variable, helper
  properties and extension methods, calls with named, `ref` or `params`
  arguments, helpers in another workspace member, and helpers that return a
  full `https://` URL. When one method calls two same-named helpers through
  fields of different types and they give different URLs, neither call links.
- Base URLs taken from request headers or other runtime input.
- Pub/Sub push subscriptions and scheduler jobs that call routes.
- gRPC and GraphQL clients without spec files ([openapi.md](openapi.md),
  [graphql.md](graphql.md), [protobuf.md](protobuf.md) cover specs).

ASP.NET Core routes have their own limits:

- Route templates and conventional patterns built from constants or
  interpolated strings are not read.
- Conventional routes need a class named `*Controller` and a `public`
  action. Class visibility is not checked, so an `internal` or nested private
  controller, which ASP.NET Core does not discover, still gets routes. A
  partial class is judged per file: one part with `[Route]` and one without
  gives both an attribute route and conventional routes.
- Literal segments of routes in `.cs` files match case-insensitively; routes
  of every other framework match exactly.
- An `HttpClient` declared in another file is not followed when the base
  class or method is in another workspace member or a NuGet package, when
  another object holds it (`fixture.Client.GetAsync(...)`), or through a
  copy (`var c = _http;`).
- A `BaseAddress` set in another file is read from the base class that
  declares the client, and from `AddHttpClient<T>` when it is a literal.
  Set anywhere else, including inside the method that returns the client, it
  is not read, and those calls link by path only: one with a short path
  (`/api/items`) is recorded but not linked. A wrapper whose
  URL is its parameter drops a literal `BaseAddress` path:
  `GetJson($"invoices/{id}")` on a client based at
  `https://billing.internal/api/v1/` is recorded as `/invoices/{}`.
- Refit, RestSharp and Flurl calls are not recorded. A generated client
  links only at member and file level (see Generated clients).

Ruby routes have their own limits:

- Rails: concerns, `shallow:`, `path_names:` and a `draw` inside a scope
  are not followed. Optional segments are dropped (`photos(/:id)` is
  `/photos`). Irregular plurals (`resource :person`) get the wrong controller,
  and an engine's routes are taken to use `isolate_namespace` (handlers of
  `Billing::Engine` routes are `Billing::` controllers).
- Regexp routes, computed paths and Padrino `parent:` are skipped.
- App classes are matched by constant name across the repo. A short name
  (`App`) that fits two classes (`Api::App`, `Admin::App`) is not resolved;
  write the full name in the mount.

Generated clients have their own limits:

- The link is to the service, not to a route: `query services --endpoint`
  does not list these files, and `affected` from a route handler does not
  reach them, unless the client's source is indexed in the service's member
  and its call links to the route.
- `http.clients` names are written by hand, so a renamed client needs the
  list updated. A name listed by two members is a config error.
- Names are matched as bare names (`Acme.People.IPeopleClient` and
  `IPeopleClient` are the same), so a different type with the same simple
  name in another package links too, unless the file's own member declares
  it.
- A method name such as `AddPeopleClient` matches any call of that name.
- Top-level C# statements (`Program.cs` with minimal hosting) have no line
  number on the site.
- The no-config rule is C# only and needs the type to be declared in an
  indexed member.

Two other limits apply:

- Ambiguous matches are dropped, never guessed, so recall is below 100% by
  design.
- A route mounted with a prefix built from an unresolved import keeps that
  prefix as a `{}` segment.
