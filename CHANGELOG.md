# Changelog

## Unreleased

## v0.6.7

### Added

- **`affected` can list only the entry points** (all languages with call
  edges; tried on C# and Python). `synapse query affected Repo.Find --entry-points`, or
  `entry_points: true` in the MCP tool, follows every chain of callers to its
  end and lists only where the chains start: handlers of routes and other API
  operations, and functions nothing in the index calls (a job, a command, a
  handler the framework runs, or unused code). Test files are left out and
  counted. Each entry has its line, its route if known, the number of hops and
  the symbol it goes through. A handler whose route Synapse cannot tell, such
  as an ASP.NET MVC action found by its name, is listed without one. A chain
  is only as complete as the call links: code reached by reflection or by a
  queue Synapse does not follow is not in the list. On the command line,
  `--depth` sets a limit and a note says when it cut chains short; the MCP tool
  always follows them to the end.
- **Functions handed to another call are linked** (Python). With
  `background_tasks.add_task(update_flow, order_id)`, `affected update_flow`
  now lists the route handler that hands it over, as `calls_method_group`, and
  `--entry-points` follows the chain through it. The same goes for
  `Thread(target=mail.send)`, `Depends(get_user)`, `sorted(xs, key=rank)` and
  `add_task(self.run)`. Before, none of these were linked. A name links only
  when the file declares or imports that function; a parameter or variable of
  the same name links to nothing. With `--entry-points`, a function that
  top-level code only registers, such as a Django view in `urls.py`, is still
  listed as the start. Still not linked: a function kept in a list or dict, one
  defined inside another function, an inherited `self.run`, and a method passed
  on an object (`add_task(service.run)`).
- **A symbol can be named with its file.** `affected app/orders/service.py:get`
  answers for that file's `get`; `service.py#get`, `service.py::Orders.get`, the
  end of a path and an absolute path work too. Before, the MCP tools answered
  for another file's `get` and said so in a note. A dotted module path
  (`app.orders.service.get`) is still not matched.
- **The error for a name with too many matches keeps `entry_points`** (MCP).
  `affected` with `symbol: "get"` and `entry_points: true` now answers "Call
  affected again with entry_points=true and symbol set to one of these refs",
  and says that `path/to/file:name` narrows the name. Before, it named only
  `symbol`, and an agent that followed it listed the direct callers instead.

### Changed

- **Every file is parsed again once after you upgrade** (all languages): the
  extractor version changed, so the first `synapse index` can take longer than a
  first index. On bitwarden/server (commit 416c90a, 23 members, 2 cores) it
  took 3 min 13 s over a v0.6.6 index, against 2 min 20 s for a first index.
  Later runs skip unchanged files again. There is no need to delete
  `.synapse/`. Until you re-index, queries answer from the old links.
- **`synapse mcp` lists five tools instead of eleven**: `affected`,
  `dependencies`, `search_graph`, `resolve_api` and, with a workspace,
  `services`. `get_symbol`, `get_neighborhood`, `shortest_path`, `co_changes`,
  `hot_paths` and `docs_for_symbol` still answer when called by name, but an
  agent no longer sees them. To list them again, start the server with
  `synapse mcp --all-tools`.

### Fixed

- **Callers through an interface in another workspace member are found** (C#).
  When `IProviders` is in one member and `Providers : IProviders` in another,
  `affected Providers.Invite` now lists the code that calls
  `_providers.Invite(...)`, as `calls_impl`. Before, it listed none and gave no
  warning. Only classes that implement the interface the caller's value is
  declared as are linked. Still not linked: an interface method with more than 16
  implementations, a test double called from production code, and an override of
  a base class's method in another member.
- **Static calls into another workspace member are linked** (C#). With
  `Access.For(id)` declared in one member and called in another,
  `affected Access.For` now lists the caller. Before, it listed none. The file
  must see the type's namespace. Still not linked: a static method brought in by
  `using static`, or named through an outer type or namespace
  (`Core.Access.For(id)`).
- **`View(model)` no longer links to a controller's own `View(Guid id)`** (C#).
  A bare call goes to a method inherited from a class outside the repo when the
  argument is of a known type that the caller's own method cannot take. This
  covers parameters of type `Guid`, `DateTime`, `DateOnly`, `TimeOnly`,
  `TimeSpan` and `CancellationToken`. An argument whose type is not known, or is
  declared in another member, still links to the own method.
- **Overloads are told apart by more argument types** (C#). With
  `EnabledAsync(IHolder user)` next to `EnabledAsync(IEnumerable<Guid> ids)`, a
  call that passes a `User : IHolder` now links to the first only. Synapse now
  knows the type of `request.User`, of `user!`, of a local filled by a call into
  another workspace member, and that `xs.ToList()` or `[a, b]` is a sequence.
  A call through an interface in another member reaches the implementation of
  that overload, not every method with as many parameters. Still linked to each
  overload: a call whose argument type is not known, and `IEnumerable<Guid>`
  next to `IEnumerable<T>`, since element types are not recorded.
- **Calls on a lambda's parameter are linked when the call names its type**
  (C#). In `Run<IHandler>(kind, h => h.Handle())`, with `Run<T>(int kind,
  Func<T, Task> f)` in the index, `h.Handle()` links to `IHandler.Handle` and its
  implementations. Still not linked: a lambda whose parameter type C# infers
  from another argument (`orders.ForEach(o => o.Ship())`), and a parameter name
  that the same method uses for something else.
- **Two types with one name, one of them named through a namespace alias, no
  longer mix** (C#). After `using Next = Shop.Pam.V2;`, `Next.ICommand` is the
  one in `Shop.Pam.V2` and `ICommand` is the other. Before, calls through either
  had no link when both were in another member. No longer linked: a nested type
  named through such an alias (`Next.Order.Line`).
- **`View()` no longer links to another controller's `View(Guid id)`** (C#). A
  bare call links to an instance method only when the caller's type declares or
  inherits it.
- **Calls made directly on a new object are linked** (C#). In
  `new SeatUpdate(org).Adjust(2)`, `Adjust` now links to `SeatUpdate.Adjust`,
  also when the type is in another workspace member or inherits the method.
  Before, only a call through a variable was linked. Still not linked: the next
  calls in a chain (`new SeatUpdate(org).Adjust(2).Save()` links `Adjust`, not
  `Save`).
- **`Orders.IntegrationTest/` counts as a test project** (.NET). Only
  `.Test`, `.Tests`, `.Specs` and names ending in `Tests` did. Production code
  no longer links to a test double declared in such a project.

## v0.6.6

### Added

- **A method links to the interface method it implements** (C#). `affected
  IOrderStore.Save` now also lists `OrderStore.Save` as `implements`, and
  `dependencies OrderStore.Save` names the interface method, in one repository
  and across workspace members. Overloads are told apart by their parameter
  types, and an interface method that a base class implements links to that base
  class's method. Explicit implementations (`int IStore.Count()`) are linked
  like any other method of that name; properties and events are not linked. A
  query for the type (`affected IOrderStore`) stays as short as before: the
  type is listed, not each of its methods again.
- **Calls to extension methods are linked** (C#). With `static string
  Label(this Order order)` in a namespace the file imports, `order.Label()` now
  links to it, also in another workspace member. The arguments must fit, and
  the receiver must be able to be an `Order`. When the receiver's type is not
  known (`Load().Label()`), the call links only if one class offers the method,
  no type in the indexed code has a method called `Label`, and the name is not a
  common string, collection or LINQ method. When several workspace members
  declare the same extension method, the caller's own member's is taken, and
  without one there none is linked. Not linked: C# 14 `extension`
  blocks, and extension methods in a namespace that only the SDK's implicit
  usings import.

### Changed

- **Every file is parsed again once after you upgrade** (all languages): the
  extractor version changed, so the first `synapse index` takes about as long
  as a first index. Later runs skip unchanged files again. There is no need to
  delete `.synapse/`. Until you re-index, queries answer from the old links.

### Fixed

- **Calls to inherited methods are linked across workspace members** (C#).
  When `IOrderRepository : IRepository<Order, Guid>` and `IRepository` is
  declared in another member, `_orders.GetByIdAsync(id)` had no link. It now
  links to `IRepository.GetByIdAsync`. The same holds for a bare call to a
  method of a base class in another member.
- **A call no longer links to a method that cannot take its arguments** (C#).
  `_orders.CreateAsync(order)` linked to `IOrderRepository.CreateAsync(order,
  lines)`, the only one the interface declares itself. It now goes to the
  inherited `CreateAsync(T)`. Such calls between workspace members also linked
  to every overload.
- **Indexing a large workspace again no longer hangs** (all languages). Links
  between workspace members were deleted one by one before they were written
  again, and each deletion got slower. On bitwarden/server (commit 416c90a, 23
  members), indexing again with no file changed had not finished after 9
  minutes, and now takes about 23 s. Indexing over a v0.6.5 index takes about 3
  min 20 s, about as long as a first index.
- **A lookup that starts with the word `member:` answers for the right symbol**
  (MCP, workspace mode). The tool descriptions show `member:Name`, where
  `member` stands for a workspace member such as `webapp`. Agents typed it as
  written: `member:IOrganizationRepository.GetManyByUserIdAsync` was answered
  for `ICollectionRepository`, with a note that the name was not matched. The
  word is now dropped, and the descriptions show `{member}:Name`. Another
  prefix that is no member (`shipping:Order`) is handled as before.
- **Three or more overloads that fit a call equally are all linked** (C#). The
  call linked to the last one as if it were certain. The links are now marked
  `calls_tied_overload`, also for a static call (`Mapper.From(x)`).

## v0.6.5

### Changed

- **Every file is parsed again once after you upgrade** (all languages): the
  extractor version changed, so the first `synapse index` takes about as long
  as a first index. Later runs skip unchanged files again. There is no need to
  delete `.synapse/`. Until you re-index, queries answer from the old links.

### Fixed

- **Calls on an imported module are linked** (Python). After
  `from app.recs import ranker`, the call `ranker.score(i)` now links to
  `score` in `app/recs/ranker.py`, so `affected score` lists the caller, also
  when another file has a `score`. It works for `import a.b`, `import a.b as
  m`, relative imports, imports inside a function, and names a module
  re-exports. A parameter or variable with the module's name is not taken for
  the module.
- **A call on an imported library no longer links to your code by name**
  (Python). `time.strftime()` after `import time` could link to a method of a
  class called `time` in the repository.
- **A function imported by name is linked when another file has one of the
  same name** (Python). After `from app.ranker import score`, the call
  `score(i)` had no link if a second `score` existed, for example a test fake.
  It now links to the one the file imports, also as `from app.ranker import
  score as s`, through a re-export or a star import, and for an import inside a
  function.
- **A plain call no longer links to a method or to a function the file does
  not import** (Python). `print("x")` could link to a method `Report.print` in
  the same folder, and `score(i)`, where `score` is a parameter, to a function
  `score` in another file. `affected` lists fewer callers where those links
  were wrong. One side effect: a test that calls a pytest fixture it takes as
  a parameter (`def test_a(make_user): make_user()`) no longer links to the
  function `make_user` in `conftest.py`. Code in a class body still links to
  a method of that class defined above it (`name = column(1)`).

  Limits: a function passed as a value (`map(ranker.score, xs)`) is not
  linked, nor is a module chosen at run time (`os.path`) or a module in another
  workspace member. A variable set by `match`/`case` with the imported name is
  still taken for the import, and a parameter with the name of a function in
  the same file for that function.
- **A call to a name set by assignment is linked** (Python). After
  `registry = Registry()` and `register = registry.register` at the top of a
  file, `register(f)` links to `Registry.register`, in that file and in files
  that import `register`. It also works for `score = impl.score`. Limits: the
  name must be set once, at the top level and not inside an `if` or `try`, to
  a plain or dotted name. What it is read from must be a module, a class, or
  an instance made at the top level (`Registry()`). A method that the class
  inherits is not linked.
- **A file in the same folder no longer hides the module you import**
  (Python). `from kinds import make_kind` in `pkg/use.py` links to the
  top-level `kinds.py` when `pkg/kinds.py` has no `make_kind`. The same goes for
  imported classes. Limit: when both files have one, the link still goes to the
  one in the same folder.
- **`query services --calls-from` is fast again on large workspaces** (all
  languages). To count `mock_only_calls`, it compared every call that no route
  is linked to with every route in the workspace. It now looks routes up by
  their path. On a generated 11-member, 42,599-file workspace, the largest
  member (12,600 files, 7,740 unlinked calls) takes about 2.8 s, down from
  51-55 s in v0.6.4. The answer is the same, and this fix needs no re-index.
  Limits: the gain grows with unlinked calls and routes, so a member with few
  of either sees little change.

## v0.6.4

### Changed

- **Every file is parsed again once after you upgrade** (all languages): the
  extractor version changed, so the first `synapse index` takes about as long
  as a first index. Later runs skip unchanged files again. There is no need to
  delete `.synapse/`. Until you re-index, queries answer from the old links.

### Fixed

- **A `POST` through a C# helper no longer links to a `GET` route** (C#). When
  a helper passes the verb on (`HttpPostAsync(url, …) => SendCore(HttpMethod.Post,
  url, …)`), the verb was lost, and a call to `/users/lastactive` linked to
  `GET /users/{userId}`. The verb is now read from the argument
  (`HttpMethod.Post`, `new HttpMethod("POST")`, `"POST"`, or a local set once),
  through helpers that call helpers. The verb of the request a helper sends
  also wins over the verb in the helper's name, and a helper or a set of
  overloads that sends more than one verb has an unknown one. If the helper
  picks the verb at run time, a name with exactly one verb word decides
  (`HttpPostAsync` is `POST`). Limits: the verb and the URL must be passed by
  position, and a verb held in a field or constant is not read.
- **A call with an unknown verb no longer links by a parameter** (all
  languages). `request('/users/active')` with no readable method linked to
  `GET /users/{id}`, although it may be a `POST` to a route that is not
  indexed. It is now listed in `synapse feedback coverage` as
  `any_method_param`. It still links when every segment matches
  (`/users/active` to `/users/active`, `/users/${id}` to `/users/{id}`), or
  when the route serves every verb. This drops some correct links:
  `request('/orders/42')` no longer links to `GET /orders/{id}`.
- **`synapse feedback coverage` no longer says "index again" after a clean
  index** (all languages). When one function called one route twice, only the
  first call counted as linked; the others were reported as `unknown_reindex`,
  and `query services --endpoint` could list the function as an unlinked
  caller. Lists of call sites still print one line per function and route.
- **The number of linked HTTP calls is the same everywhere** (all languages).
  The `synapse index` summary left out calls to a route of the caller's own
  member. The summary, the `http bind` log line (new field `linked`) and the
  coverage report now all count client calls linked to a route.
- **`query services --consumers-of` is fast again on large workspaces** (all
  languages). Since v0.6.2 it looked up message links for every method,
  function and type of the member, and each lookup also read up to 100
  unrelated entries. On bitwarden/server (commit 416c90a, 23 members),
  `synapse query services --workspace . --consumers-of test` took about 9 s on
  v0.6.3 and now takes about 0.8 s, with the same output. This fix needs
  no re-index. `--calls-from` is faster too, but on a member with many files
  it is still slower than in v0.6.0. Both still take longer the more symbols
  the member has.
- **A name no longer resolves to an empty file** (C#). When the file
  `IStockLookup.cs` is commented out and the type comes from a package,
  `affected IStockLookup` lists the code that uses the type. It used to pick
  the empty file and print `files=0`.
- **A production module wins over a test helper of the same name** (all
  languages). With `app/recs/ranker.py` and a pytest fixture called `ranker`,
  `affected ranker` answers for the module. It used to answer for the fixture.
  Pass `TestRecs.ranker` to get the fixture.
- **A type from a package wins over a test helper of the same name** (C#).
  When a test declares a method `StripeError` and the code uses the package's
  `StripeError` type, `affected StripeError` lists the code that uses the
  type. Limit: a capitalized property (`Id.Value`) can be read as a package
  type, so a test helper called `Id` now needs its type: `UserTests.Id`.
- **`from app.recs import ranker` counts as a use of `app/recs/ranker.py`**
  (Python), so `affected ranker` lists the importing files. A name that
  `app/recs/__init__.py` declares or imports from elsewhere is not linked to
  the file. Not linked yet: the call `ranker.score(i)` itself, so `affected
  score` still misses it.

### Added

- **A file path works as a seed** (all languages): `affected
  app/recs/ranker.py`, relative to the indexed folder or, in a workspace, to
  the member's folder. Absolute paths and paths that start with the member's
  folder do not work.

## v0.6.3

### Breaking

- **Two index log counts that shared the name `client_edges` have their own
  names**: `route_client_edges` on the `http bind` line and
  `typed_client_edges` on the `workspace types linked` line. The gRPC line's
  `client_callers` is now `client_type_callers`, since it counts calls on any
  C# `*Client` type, and it says `no .proto service indexed in this repo` when
  that is why nothing linked. Scripts that read these log fields need the new
  names.
- **`query services` no longer prints `calls=0` for a member that uses only a
  client type.** `consumer calls=0 clients=IOrdersClient` is now
  `consumer client_type_sites=1 clients=IOrdersClient`: one file uses the
  client, and which route it calls is not known at that level. `--json` is
  unchanged. A script that reads `calls=` from the text output needs updating.

### Changed

- **Every file is parsed again once after you upgrade** (all languages). The
  extractor version changed, so the first `synapse index` on an index made by
  an older version re-parses every file, changed or not, and takes about as
  long as a first index. Later runs skip unchanged files again. There is no
  need to delete `.synapse/`. Until you re-index, queries answer from the old
  links, without most of the fixes below.
- **`synapse index` logs one line per step, not one per file** (all
  languages). A 4,800-file run printed about 4,800 `index processed` lines.
  They are now debug lines: pass `--verbose` (`-v`) to see them. The run ends
  with a summary of what was linked and left out, totalled over a workspace:
  `http client calls: 8, linked to a route: 4, not linked: 4 (synapse feedback
  coverage lists why)` and `not indexed (not source code): sql (2 .sql files),
  yaml (2 .yaml/.yml files)`. Only SQL, YAML that is not an OpenAPI spec,
  Terraform, HCL, Razor views, shell and PowerShell files are counted there;
  other files that are not read (JSON, HTML, images) are still not mentioned.
- **`affected` prints the line of the use** (all languages).
  `ItemsController.List L11 at L12` is declared on line 11 and names the
  symbol on line 12; `at` is left out when both are the same line. `--json`
  for `affected` and `dependencies` gains `at`, `code` and `in`, as the MCP
  tools have. Limits: it is the first matching line in the declaration, read
  from the file on disk, so it is missing when the use is not written by name
  or `--root` is not the indexed repo; calls across HTTP have none.

### Added

- **`synapse feedback coverage` counts wrapper calls that became no client
  call** (C#, JS/TS, Python, Ruby). A call such as
  `_helper.Get<User>("/api/v1/users")` was in no count when the helper could
  not be followed. Each member now has a "Wrapper call sites" line that adds
  up (became a client call, passes on a path parameter, declares a route,
  other names, `wrapper_unresolved`), a count per reason (`not_declared`,
  `call_unresolved`, `no_request_found`, `other_argument`, `url_unresolved`)
  and redacted items like
  `C#: GET /api/v1/{seg}/{param} passed as argument 1 from a method`.
  The called name is not reported. Limits: a site counts as
  `wrapper_unresolved` only when that name reads like a request (get, post,
  send, fetch), so a wrapper called `LoadUsers` lands in "other names", and
  some counted sites may send no request.
- **`--pick N` answers an ambiguous name in one more command**:
  `synapse query affected Get --pick 2` uses the second candidate the query
  listed. Works on `affected`, `dependencies` and `neighborhood`, not `path`.
  The list can change after a re-index; the `seed=` line shows what was used.
  An ambiguous name still prints its candidates and exits 0.
- **`synapse mcp` counts its tool calls on your machine** (all languages).
  Per tool, `<data-dir>/usage.json` counts calls, answers, empty answers,
  answers for a picked match (several symbols matched, or none and the
  closest declaration was used), errors by kind (`error_not_found`,
  `error_ambiguous`, `error_no_path`, `error_args`, `error_other`), answer
  sizes in characters, and whether the agent's next Synapse call within 5
  minutes after an error was the same tool, another Synapse tool, or none.
  It records no query text, names or paths, and sends nothing.
  `synapse feedback coverage` adds an "Agent tool calls" section from it,
  and `synapse feedback usage` prints it (`--reset` deletes it). A row
  reads like `| affected | 12 | 7 | 1 | 1 | 3 | 0 (0) | 0 | 3 |`: 3 errors,
  none followed by another Synapse call.
  Turn it off with `synapse mcp --no-usage` or `SYNAPSE_USAGE=off`, and
  leave it out of a report with `feedback coverage --no-usage`. Limits: the
  server sees only Synapse calls, so "none" means the agent used another
  tool (such as Grep) or stopped, and it cannot tell which. An answer for a
  picked match counts as picked even when it is empty.
- **`synapse feedback share` sends a coverage report to the maintainers
  through a GitHub issue form.** It prints the path of
  `synapse-feedback.json` to attach (GitHub's upload field does not take
  `.md`) and of `synapse-feedback.md` to read first, then opens the new-issue page of
  keelwright-hq/synapse with the feedback form and a one-line summary
  filled in, for example `Synapse v0.6.3, darwin/arm64; languages: C#, TS;
  3 member(s); 14 of 52 client calls linked to no route`. You attach the
  file yourself, or email it. Synapse uploads nothing, and nothing is sent
  until you submit. It warns when the report was made with `--names` or
  `--snippets`. `--no-open` prints the link instead of opening a browser.
  The summary never holds names, but GitHub issues are public.
- **A C#-first multi-service bench fixture** (`bench/harness/fixture-iam`,
  `tasks.iam.json`, 10 tasks; C#, JS, Python). Six members: a C# API, a C#
  client library, a C# BFF with overloaded and generic HTTP helpers, C#
  code that uses a client through `GetRequiredService<T>()` and a `using`
  alias, a JS UI and a Python client. Each task names the Jira issue that
  should complete it. Baseline at 4d280c5: grep 10/10, Synapse 0/10
  (`results/iam-baseline-4d280c5.json`).
- **Two tasks and two members in the C#-first bench fixture**
  (`fixture-iam`, now 12 tasks; C#): `orders`, an API that ships its own
  client library, and `billing`, which calls it only through that library.
  The fixture's commit changes to 3c4337c; results recorded at 1933eaf have
  10 tasks.
- **A URL-helper task in the C#-first bench fixture** (`fixture-iam`, now 13
  tasks; C#): a shipments API and a client whose URLs come from helper
  methods. The fixture's commit changes to 4c37aa6; results recorded at
  3c4337c have 12 tasks.
- **A Python task in the C#-first bench fixture** (`fixture-iam`, now 14
  tasks): who uses a class when a test fake has the same name. The fixture's
  commit changes to bfbb58c; results recorded at 4c37aa6 have 13 tasks.
- **`bench/harness/report_to_fixture.py`** turns a shared
  `synapse-feedback.json` into a fixture skeleton: one stub file per
  distinct shape card, a README table and a `tasks.<report-id>.json` stub
  for `run.py`. A person still writes the synthetic code and the tasks.
  It never copies `--snippets` lines and refuses a `--names` report unless
  `--allow-names` is passed.
- **A pinned Bitwarden agent bench** (`bench/harness`, C#).
  `tasks.bitwarden.json` has 10 tasks on bitwarden/server at 416c90a, and
  `make_bitwarden_fixture.sh` fetches that commit with one workspace member per
  project. Run it with
  `python3 agent_run.py --model sonnet --tasks tasks.bitwarden.json`. It is not
  in the default task list. Synapse at 5a74ec1 answers 2 of the 10 tasks in full
  from the CLI; the README lists what is missing for the other 8. No agent
  results are recorded yet.

### Fixed

- **A C# method passed as an argument links to that method** (C#).
  `Execute(_client.FindUserAsync, name)` made no edge, so `affected
  UsersClient.FindUserAsync` missed the caller. It now lists it as
  `[calls_method_group] Lookup.ByGroup L8`: the caller hands the method over
  and does not call it by name. Covers a field, property, parameter or typed
  local as receiver (also when its type is in another workspace member), a
  method of the caller's own or base type (`items.Select(ToDto)`,
  `app.MapGet("/items", GetItems)`), and a static method of a type in the same
  repo (`Parser.Parse`). An interface method also reaches its implementations.
  A property or field in the same position links nothing. When the method has
  overloads, each is linked as `calls_tied_overload`.
  Not handled yet: method groups outside an argument list
  (`Changed += OnChanged`, `Func<string, int> f = Parse;`), inside `? :` or
  `??`, through a chain (`a.B.Find`), on `base`, a type's own method in its
  field initializer, a static method of a type in another member, and Moq
  `Setup(x => x.Find())`.
- **C# requests through an `HttpClient` that another file declares are now
  client calls** (C#). With `protected readonly HttpClient _http;` in
  `ApiClientBase`, a derived class's `_http.GetStringAsync("api/items")`
  is matched to `GET /api/items` like any other client call, and shows in
  `query services --endpoint` and `--consumers-of`. Before, only fields
  declared in the calling file counted.
  It also works for a field in another part of a `partial` class, and for
  what a method returns: `var client = CreateHttpClient(v)` when the method
  returns `HttpClient` or `Task<HttpClient>`. A `BaseAddress` that the base
  class sets on the field is used. Not covered: a base class or method in
  another workspace member or a NuGet package, a client held by another
  object (`fixture.Client.GetAsync(...)`), a copy (`var c = _http;`), and a
  `BaseAddress` set inside the method that returns the client.
- **Java calls through a field, parameter or local now link to the method of
  its declared type** (Java). `repo.all()`, with `repo` declared as an
  `ItemRepository`, made no `calls` edge, so
  `synapse query affected ItemRepository.all` listed none of these callers.
  They now link to the interface method, and as `calls_impl` to the methods
  that implement or override it. The type is found through the file's imports
  and package, so an `ItemRepository` in another package is not mixed in, and
  a local or lambda parameter named `repo` hides the field. Also covered:
  class types, `this.repo`, `var x = new T()`, pattern variables, and fields
  of an outer class or a superclass. Overloads are chosen by argument count
  and type; a call that fits several equally links to each, marked
  `match=tied_overload`.
  Limits: no link through a call's result (`a.b().c()`), an array element, a
  type parameter, a method reference (`repo::all`), a method the type inherits
  from a library (Spring Data's `findAll`), or a type in another workspace
  member. A call with more than 16 implementations links to the interface
  method only, and an implementation in a test file counts only for callers in
  tests. Kotlin callers are not covered.
- **A second Python class of the same name no longer hides every use of the
  first** (Python). `affected DbClient` listed nothing once a test fake
  `class DbClient` existed anywhere in the repo. A class name now links to the
  class the file imports: `from libs.db.client import DbClient` followed by
  `DbClient(...)`, a type hint, a base class or
  `mocker.patch.object(client_mod.DbClient, "connect")`. Followed too:
  `import ... as`, relative imports, `from x import *`, and names re-exported
  by an `__init__.py`. A class imported from a library (`from typing import
  Any`) no longer links to a repo class that happens to be called `Any`, so
  `affected` on such a class lists fewer, correct uses. Limits: method calls
  on a parameter or local (`c: DbClient`, then `c.connect()`) are still not
  linked to the method, nor is a class named only in a string
  (`mocker.patch("libs.db.client.DbClient")`, quoted type hints); a file that
  imports two repo classes under one name links that name to neither; classes
  in another workspace member are not linked.
- **A client library in the repo of the service it calls now links to that
  service's routes** (all languages with HTTP route and client extraction).
  Such calls stayed unlinked with reason `own_member`, so
  `query services --endpoint` showed no callers. Now, when no other member
  serves the path, the call links with `match=own_member`, and the endpoint
  also lists the code in other members that uses the library:
  `billing:src/InvoiceJob.cs:10 InvoiceJob.RunAll via OrdersClient.ListAsync
  [client_method]`. `affected` on the handler reaches the library and, with
  `--depth 2`, its users. An index of one repo that holds both a service and
  its callers links these calls too.
  Limits: the path needs two specific literal segments. A call in test code
  stays unlinked, and so does one that the matched route's own handler makes
  (a gateway forwarding to an upstream that is not indexed). A service that
  calls an unindexed upstream at the path of another of its own routes does
  link, wrongly, to its own route. Users in other members are found through
  resolved calls, which cross members in C# only, up to 4 calls deep inside
  the library's repo; a file known only to use the client type is still listed
  by `--consumers-of` alone.
- **`query path` crosses HTTP calls** (all languages with HTTP linking).
  `path InvoiceJob.RunAll OrdersController.List` found nothing, because the
  walk stopped at the route. It now steps from the client call to the route
  and to its handler: `consumes GET /api/v1/tenants/{}/orders`, then
  `handled_by OrdersController.List`. A route whose handler is not linked (an
  inline function) still ends the walk.
- **`path` says which argument was not found, and what to pass instead** (all
  languages). A `repo://` URI that matched nothing printed only
  `graph: not found`. It now starts with `<from>:` or `<to>:` and lists the
  declarations of the same name. A URI or node ID may leave out the parameter
  list: `repo://core/src/IItems.cs#method:IItems.All` finds
  `IItems.All(string)`, and overloads are listed as candidates. When there is
  no path, `path` says whether the other direction has one. The MCP tools
  accept the shorter URIs too.
- **`query services --endpoint` names routes at the same path with another
  method** (all languages with route extraction). `--endpoint 'POST /items'`
  with only a GET route printed `0 provider route(s)`; it now adds
  `1 route at this path with another method:` and the route. `--json` has it
  as `other_methods`. A route declared for every method (`app.all`) now counts
  as a provider for any method.
- **The coverage report labels Markdown and API spec files** (`Markdown docs`,
  `OpenAPI`, `GraphQL`, `Protobuf`) instead of `other`, and lists files that
  are not source code and were not read.
- **C# client URLs returned by a helper method now link to their route**
  (C#). With `string Base(string t) => $"/api/v1/tenants/{t}"` and
  `string Items(string t) => $"{Base(t)}/items"`,
  `SendGetAsync<object[]>(_paths.Items(t))` recorded no client call. It now
  links to `GET /api/v1/tenants/{tenant}/items`. The index evaluates methods
  that return a `string` or `Uri` from one expression or a single `return`:
  helpers calling helpers (up to 5 deep), constants from other files, a
  runtime base (`$"{_config["Catalog:Url"]}/api/..."`), and literal arguments
  (`_paths.Named(t, "archived")` ends in `/archived`). The helper can be an
  instance, static or own method, or an interface method whose
  implementations agree.
  Limits: a helper with several returns or a reassigned variable, a
  property, an extension method, and named, `ref` or `params` arguments are
  not evaluated, and neither is a helper declared in another workspace member
  or one that returns a full `https://` URL. When one method calls two
  helpers of the same name through fields
  of different types and they give different URLs, neither call links. The
  call is matched by path suffix, like one built from a constant.
- **C# wrapper calls are followed through convenience overloads and locals**
  (C#). `Send(string url) => Send(url, CancellationToken.None)` is now a
  wrapper too, and `var url = $"/api/..."; Send(url)` is read like
  `Send($"/api/...")`; both were dropped. A local assigned more than once is
  read from its declaration. `feedback coverage` does not count a C# call
  that only passes a string on unless it proves to be a client call.
- **C# `using` aliases now link across workspace members** (C#). With
  `synapse index --workspace`, `using Items = Lib.Clients.IItemsClient;` in
  one member linked nothing to the `IItemsClient` another member declares:
  `affected IItemsClient` missed the files that use the alias. Now the
  alias's uses and calls through it (`_i.Fetch()`) link to the other
  member's type, also when the file's own member declares a type of the
  same name in another namespace.
- **C# client URLs built from a constant in another file now link to their
  route** (C#). `_http.GetStringAsync($"{Routes.ItemsBase}/{t}/items")`, with
  `Routes.ItemsBase = "/api/v1/tenants"` declared in another file, links to
  `GET /api/v1/tenants/{tenant}/items`; so does a constant after a runtime
  base (`$"{_baseUrl}{Paths.TenantPrefix}{t}/items/count"`) and one in the
  middle of a path. The index fills in the value of the constant the method
  references, picked the same way `query affected <Constant>` finds its
  users.
  Limits: only names that start with an uppercase letter are tried
  (`ItemsBase`, `ITEMS_BASE`; not `_baseUrl`). A constant in another
  workspace member, one whose value has a scheme, a query or a space, one
  that is computed, or one after a leading parameter (`$"{path}{Routes.X}"`)
  is not filled in, and the call is read as before (the name is its base
  token).
  A filled-in call is always matched by path suffix, even when its class is
  a typed client whose `BaseAddress` is set in another file.
- **JS/TS and Python client paths with no leading `/` are read** (JS/TS,
  Python, C# already did). `fetch('api/v1/admin/users')`,
  `` api.get(`api/v1/admin/users/${name}`) `` and
  `httpx.Client(base_url=...).get(f"api/v1/users/{n}")` were dropped before
  binding and the coverage report; they now link by path suffix, never as a
  same-origin exact path, since a page-relative URL depends on the page.
  Limits: a path needs two literal segments (`users` or `users/{}` is not
  read), and a static file (`templates/row.html`, `.js`, `.css`, images)
  is not a call. As with any suffix match, a route needs two specific
  segments to be inferred: `api/v1/users` stays unlinked.
- **`affected <Type>` and `path X <Type>` include the type's methods in C#
  and Java** (C#, Java). The help text said a type covers its members, but
  C# and Java methods were not linked to their type, so a caller of a
  type's method was missing. Now `affected IItemRepository` lists
  `ItemsController.List`, which calls `_repo.All`, and
  `path ItemsController.List IItemRepository` is 1 hop, ending on
  `IItemRepository.All`; `--depth 2` and more reach that method's callers.
  Methods in another file count only for another part of a C# `partial`
  type in the same namespace (`namespace A { partial class Widget }` and
  `namespace B { partial class Widget }` stay separate). Limits: other
  languages without type-to-method links (Go, Kotlin, PHP, Ruby, C++) are
  unchanged. `affected` on a C# or Java type now lists more symbols; a
  `path` from a type's own method to the type is 0 hops.
- **C# `using Alias = Ns.Type;` resolves to the type** (C#). Fields,
  parameters, locals, base types and type arguments written with the alias
  now link to the type, and calls through them link to its methods:
  `IItems _items; _items.GetAsync(...)` with
  `using IItems = Shop.Client.IItemsClient;` is a caller of
  `IItemsClient.GetAsync`, also across workspace members. The alias pins
  the type it names: when the file can also see another `IItemsClient`
  (in its own namespace, say), alias uses still link to
  `Shop.Client.IItemsClient`, and an alias of a type no indexed file
  declares links to no repo type. Works at file and namespace scope, with
  `global::` targets. The module records the aliases as `cs_aliases`
  (`IItems=Shop.Client.IItemsClient`). Limits: a `global using` alias
  declared in another file is not applied; an alias of a generic type
  (`using L = List<int>;`) is skipped. Only the alias itself means the
  target: after `using PremiumPlan = Shop.Premium.Plan;`, a `Plan` in the
  same file is still looked up through the file's own usings, and a second
  alias, `using StaticPlan = Shop.Static.Plan;`, keeps its own target. A
  name qualified in the code (`Shop.Static.Plan`) is still looked up by its
  last part, so it may stay unlinked when two types are called `Plan`.
- **C# calls to generic and overloaded methods link** (C#). A call with type
  arguments (`_http.GetAsync<int>(url, token)`) now links to the generic
  overload; before, the callee name kept `<int>` and matched nothing.
  Overloads that differ only in optional parameters or in generic arity
  resolve by C# applicability rules, and `string` and other built-in locals
  count as known argument types. A call that still fits several overloads
  equally (for example an argument of unknown type) now links to each of
  them, shown as `calls_tied_overload` in `affected` and `path`; it linked
  to none before. `this.M()` resolves like `M()`, including a base type in
  another directory.
- **C# locals from generic lookups get a type** (C#).
  `var c = sp.GetRequiredService<IItems>(); c.List()` now links to
  `IItems.List` and its implementations, as does a repo method like
  `T Get<T>()`. Also across workspace members, including a lookup through a
  member chain such as `ctx.RequestServices.GetRequiredService<IItems>()`. Not handled yet: named
  arguments, and lookups with more than one type argument.

## v0.6.2

### Breaking

- **MCP `search_graph` and `resolve_api` return a new shape** (all
  languages). `search_graph` returns `{"results": [...], "total": N,
  "truncated": true}` instead of an array of full nodes, and both tools
  return short nodes: `ref` (pass it back as a symbol), `kind`, `name`,
  `repo`, `path`, `line`, `end_line`, `test` and a few props, instead of
  `id`, `props.repo_uri` and every index prop. `resolve_api` hits drop
  `repo_uri`, `edge` and `note`; `match` stays. Clients that parsed full nodes should
  call `get_symbol` with the `ref`. MCP paths are now absolute. The CLI
  `--json` output is unchanged.

### Added

- **MCP lookups can name the workspace member** (workspace mode). A
  `symbol`, `from` or `to` argument of `webapp:CheckoutAsync`, or with a
  member or project folder name in front (`WebAppComponents.CatalogService.GetCatalogItems`),
  is looked up in that member, so the answer is not another app's copy of
  the name. On dotnet/eShop at f75cb1d, `dependencies` with `webapp:CheckoutAsync`
  at depth 5 reaches all 6 items of the basket-deletion chain; the bare name
  picks ClientApp's `CheckoutViewModel.CheckoutAsync` and reaches 2. A bare
  name still gets the most connected match. The symbol argument description
  grows by 104 characters over all tools, in workspace mode only.

- **MCP `services` tool** (workspace mode). Agents can now ask which members
  a member calls, or which call it, over HTTP, gRPC, events and MediatR,
  with every call site, event and handler file: the answer of
  `query services --calls-from` / `--consumers-of`. On dotnet/eShop at
  f75cb1d, `services {"member":"ordering-api"}` lists all 12 handler files of
  the events ordering-api publishes, and `direction: "callers"` all 3
  publishers that send it events (7,256 and 9,907 characters). The
  `affected` description and the server instructions now mention handlers.
  This adds 582 characters to the tool definitions in workspace mode and
  67 in single-repo mode. Not yet: `--depth` above 1 and `--endpoint`.

- **`triggers` results name the message** (C#, JavaScript, TypeScript). A
  symbol that `affected` or `dependencies` reaches over a `triggers` edge now
  carries `event`, the event or MediatR request type the edge stands for; the
  text output shows it in brackets. On dotnet/eShop at f75cb1d:

  ```
  synapse --workspace synapse.yaml query affected SetPaidStatus --depth 3
    .../OrderStatusChangedToStockConfirmedIntegrationEventHandler.cs: [triggers] OrderStatusChangedToStockConfirmedIntegrationEventHandler.Handle L9 (OrderPaymentSucceededIntegrationEvent)
  ```

  A symbol reached by two edges shows the first one walked, so it may show a
  `calls` label and no event. `shortest_path` steps do not name the event yet.

- **`affected` and `dependencies` show the line of each use** (MCP, all
  languages). Every symbol now carries `at` and `code`, the line where the
  call, reference or message send is written and its text, and, in
  `dependencies`, `in`, the caller that line is in. On dotnet/eShop at
  f75cb1d, `affected DeleteBasketAsync` lists
  `"at":67,"code":"await repository.DeleteBasketAsync(userId);"` for
  `BasketService.DeleteBasket`. The line is found by name in the using
  declaration's source, so the first of several calls is shown, and a call
  through a delegate or a renamed alias gets no site. API contract hops
  (`calls_api`, `handled_by`) have none. The CLI text output is unchanged.
  Answers grow: on eShop by 16% to 41% in characters.

- **`synapse feedback coverage`: a report of what Synapse could not link in
  your repos, and why** (all languages). It reads the index and writes
  `synapse-feedback.md` and `synapse-feedback.json`. Names are replaced with
  stable placeholders by default, so you can read it and send it to us:

  ```
  synapse --repo myapp index . && synapse feedback coverage
  synapse feedback coverage --workspace synapse.yaml
  synapse feedback coverage ~/code/web ~/code/orders-api   # also writes synapse.suggested.yaml
  ```

  Per repo: files per language, languages with no parser, files that failed
  to parse (the failing step only), routes per language, client call sites,
  edge counts, and C#, Swift and Clojure interface methods with no callers.
  Across repos: the member-to-member service map with how each link matched,
  every client call linked to no route with the reason (`no_route`,
  `dynamic_path`, `tie_members`, `own_member`, `same_origin_suffix`,
  `mock_only`, `base_prefix` and others), routes no call links to, env vars read for base URLs that no
  member declares, spec operations bound and unbound, and precision hints
  (a spec operation bound to more than 3 implementers, a client or test
  code bound as `implements`, a type link made by name where the name is
  declared more than once, a `path_suffix` link where a third member's route
  differs only in the first segment). With sibling folders it also drafts
  `synapse.yaml`, with the evidence for each `base_env` and `gateway_prefix`
  guess; nothing is applied. `--names` keeps real names and `--snippets`
  adds up to 5 lines per item; the report header says which were used. No
  network call. To get the reasons, index again with this version: the
  binder now records why each client call stayed unlinked (prop
  `http_unlinked`), and `index` saves its run stats to `index-stats.json`
  beside the graph.

  Not yet: library and framework names (call sites are counted as direct or
  through a wrapper), unresolved receivers by syntax (lambda parameters,
  `var` from an awaited call), interface methods outside C#, Swift and
  Clojure, and links Synapse made wrongly beyond the four hints.

- **C# calls link through another member's method return type** (C#). In a
  workspace, a local typed by `var` from a method call whose declared return
  type is in another member now types its calls. On dotnet/eShop,
  `var order = await _orderRepository.GetAsync(id); order.SetPaidStatus();`
  in ordering-api now links to `Order.SetPaidStatus` in ordering-domain:

  ```
  synapse --workspace synapse.yaml query affected SetPaidStatus
  ordering-api:
    src/Ordering.API/Application/Commands/SetPaidOrderStatusCommandHandler.cs: [calls] SetPaidOrderStatusCommandHandler.Handle L19
  ```

  It covers `T` and, when awaited, `Task<T>` / `ValueTask<T>` returns; a
  receiver typed in the caller's member or another one; static calls
  (`OrderLine.Create()`); and chains of such locals
  (`var line = order.FirstLine()`). The return type is read where the method
  is declared, so the caller's file need not import its namespace, and a
  same-named type in the caller's member (eShop's `Order` read model) no
  longer blocks it. On eShop this adds 8 call edges (115 to 123 typed-receiver
  edges), all to `Order` and `Buyer` methods. Not yet:
  a call used without a local (`(await repo.GetAsync(id)).Ship()`), an
  awaited call wrapped in `.ConfigureAwait(false)` or in parentheses (the
  local stays untyped), methods inherited from a base interface
  (`IRepository<T>`), and overloads with different return types (left
  unlinked). A static call (`OrderLine.Create()`) binds to the caller's own
  member when that member also declares a type of that name; only the return
  type is read in the declaring member.

- **`query services` follows messages between members** (C#, workspace).
  `--calls-from` and `--consumers-of` now list the members a member reaches
  by message (`triggers` edges: MediatR `Send`/`Publish` and event-bus
  events), next to HTTP and gRPC calls, with the sending method, the handler
  and the event type. On dotnet/eShop at f75cb1d:

  ```
  synapse query services --workspace synapse.yaml --calls-from ordering-api --sites 2
  ordering-api calls 5 member(s)
    basket-api messages=1 events=OrderStartedIntegrationEvent
      Application/Commands/CreateOrderCommandHandler.cs:29 CreateOrderCommandHandler.Handle -> OrderStartedIntegrationEventHandler.Handle (IntegrationEvents/EventHandling/OrderStartedIntegrationEventHandler.cs) event OrderStartedIntegrationEvent [cs_message]
    catalog-api messages=2 events=OrderStatusChangedToAwaitingValidationIntegrationEvent,OrderStatusChangedToPaidIntegrationEvent
    ...
  ```

  JSON adds `messages` and `events` per member and `event`, `handler` and
  `handler_file` per site. Limits: only links the indexer already makes
  (C# MediatR and event bus, matched by class name); messages within one
  member are left out and not counted in `same_member_calls`; the line shown
  is the sending method's first line, not the line that builds or sends the
  message.
- **gRPC client calls link to the server method** (C#). A call on a
  generated gRPC client (`basketClient.DeleteBasketAsync(req)` where
  `basketClient` is a `Basket.BasketClient`, also through a `using` alias)
  now gets a `calls` edge (`match=grpc`, `rpc=Basket.DeleteBasket`) to the
  `override DeleteBasket` in the class deriving `Basket.BasketBase`, in the
  same member or another one. `dependencies` then continues into the server
  code; on dotnet/eShop:

  ```
  synapse --workspace synapse.yaml query dependencies 'repo://webapp/Services/BasketService.cs#method:BasketService.DeleteBasketAsync()' --depth 3
    basket-api:
      src/Basket.API/Grpc/BasketService.cs: [calls] BasketService.DeleteBasket L59, ...
      src/Basket.API/Repositories/RedisBasketRepository.cs: ... [calls_impl] RedisBasketRepository.DeleteBasketAsync L18
  ```

  Limits: C# clients and servers only; a link needs a `.proto` in the
  workspace that declares the service and RPC; services are matched by name
  without the proto package, so two services with the same name in
  different packages both link; the client must be a field, property,
  parameter or local with a declared type (not `var c = new
  Basket.BasketClient(channel)`); a `global using` alias declared in
  another file is not seen (aliases are read per file); a `partial` server
  whose `: BasketBase` and `override` are in different files does not link;
  streaming RPCs link like unary ones.
- **C# typed clients link to the service their base address names** (C#,
  workspace). A typed client whose `BaseAddress` is set in another file of
  the same member (`builder.Services.AddHttpClient<OrderingService>(o =>
  o.BaseAddress = new("https+http://ordering-api"))` in Program.cs or an
  extensions file) now takes that base: when the base URL's host is a
  workspace member's name (Aspire service references), the call links to
  that member's route (`match=host`), even when another member serves the
  same path. URLs held in a `readonly` instance field
  (`private readonly string remoteServiceBaseUrl = "/api/Orders/";`) and
  target-typed `new("...")` base addresses are now read too. On dotnet/eShop:

  ```
  synapse --workspace synapse.yaml query services --endpoint 'POST /api/orders'
    ordering-api POST /api/orders (Apis/OrdersApi.cs:15)
      called from 1 site(s) in 1 member(s)
        webapp:Services/OrderingService.cs:17 OrderingService.CreateOrder [host]
  ```

  Limits: the registration must be in the same member as the client class
  (eShop's WebAppComponents `CatalogService` is registered in WebApp, so it
  still links by path suffix); the base must be a string literal; a host
  that is not a member name (a DNS name, `localhost:5001`) is ignored; a
  `readonly` field that a constructor reassigns is read as its initializer.
- **Event-bus publishes link to handlers in other services** (C#). A
  class that implements `IIntegrationEventHandler<E>` (eShop), MassTransit
  `IConsumer<E>` or NServiceBus/Rebus `IHandleMessages<E>`, or that is
  registered with `AddSubscription<E, H>()` / `Subscribe<E, H>()`, now
  handles `E`; code that constructs an `E` (`new OrderStatusChangedToPaidIntegrationEvent(...)`)
  gets a `triggers` edge to every such handler (its `Handle` method, or
  `Consume` for `IConsumer<E>`), in any workspace member.
  Building the event counts as publishing it, because eShop-style code
  publishes through wrappers (`AddAndSaveEventAsync(evt)`). Each handler in
  another member also gets a `references` edge to the sender's own copy of
  the event type, so on dotnet/eShop

  ```
  synapse --workspace synapse.yaml query affected OrderStatusChangedToPaidIntegrationEvent --repo ordering-api
    catalog-api:  .../OrderStatusChangedToPaidIntegrationEventHandler.cs: [references] OrderStatusChangedToPaidIntegrationEventHandler.Handle L8
    webapp:       .../OrderStatusChangedToPaidIntegrationEventHandler.cs: [references] OrderStatusChangedToPaidIntegrationEventHandler.Handle L10
    webhooks-api: .../OrderStatusChangedToPaidIntegrationEventHandler.cs: [references] OrderStatusChangedToPaidIntegrationEventHandler.Handle L8
  ```

  MediatR domain events built with `new` (`AddDomainEvent(new OrderStartedDomainEvent(...))`)
  link to their `INotificationHandler` the same way. Limits: events are
  matched by type name, not by topic or routing key, so two unrelated
  events with the same class name link to each other's handlers; a test that
  builds an event links to its handlers like production code does; an event
  built by a factory method is not linked; constructing a request
  (`IRequest`) never links, only sending it does. A `new E(...)` passed
  straight to `Send`/`Publish` is that send only. Re-indexing picks this
  up without deleting `.synapse/`.

- **MediatR sends link to their handlers** (C#). `mediator.Send(x)` and
  `mediator.Publish(x)` now get a `triggers` edge to the `Handle` method of
  each class that implements `IRequestHandler<X, ...>`,
  `IStreamRequestHandler<X, ...>` or `INotificationHandler<X>`, so
  `dependencies` and `affected` follow a command from the endpoint to its
  handler. A request wrapped in a generic command
  (`new IdentifiedCommand<CreateOrderCommand, bool>(...)`) reaches the class
  that derives from the generic base handler
  (`CreateOrderIdentifiedCommandHandler : IdentifiedCommandHandler<CreateOrderCommand, bool>`),
  and that class reaches the inner command's handler, so on dotnet/eShop

  ```
  synapse --workspace synapse.yaml query dependencies CreateOrderAsync --repo ordering-api --depth 2
    ...Commands/CreateOrderCommandHandler.cs: [triggers] CreateOrderCommandHandler.Handle L29, CreateOrderIdentifiedCommandHandler L57
  ```

  In a workspace, a notification reaches handlers in every member; a request
  goes to handlers in the sender's own member when it has any. Limits: the
  message type must be visible at the call (`new T(...)`, a parameter or
  local with a declared type, or `var x = new T(...)`); a message built by a
  factory or read from a property is not linked, except in a generic base
  handler whose type parameter is constrained to `IRequest<R>`, where an
  argument of unknown type is taken to be that parameter. Handlers matched
  by type name; same-named message types in one member are not told apart.
  `ISender`/`IPublisher` work because only the method name (`Send`,
  `Publish`, `CreateStream`, with or without `Async`) is checked. `Send`
  and `CreateStream` reach request handlers only and `Publish` notification
  handlers only. The forwarded send of a generic base handler is recorded
  on the derived class: if that class declares its own `Handle`,
  `dependencies` stops at that override and does not follow the inner
  command. Upgrading re-parses every
  file once (extractor version bump).

- **MCP answers an agent can act on without going back to Grep** (MCP;
  qualified names: C#, Java, Kotlin, Go, PHP). In the eShop agent bench
  (`bench/harness/agent_run.py`, q2 transcripts) agents failed 15 Read calls
  on member-relative paths, gave up after bare "ambiguous" errors, and could
  not pass `eShop.WebAppComponents.Services.ICatalogService`. Now:
  - MCP paths are absolute: `/work/eshop/src/WebApp/Services/CatalogService.cs`,
    not `Services/CatalogService.cs` in member `webapp`. (A first version
    printed paths relative to `--root`; agents joined the member name to them
    and read `webapp/src/WebApp/...`.) `query affected|dependencies
    --workspace` text output prints paths from the current directory;
    `--json` keeps member paths.
  - An ambiguous name lists ranked candidates and says which call to repeat
    with which ref, without the CLI-only `--repo` hint. `resolve_api` lists
    the matching operations instead of "ambiguous operation (multiple matches
    found)".
  - A name that matches nothing suggests declarations with the same name in
    another case or the last part of a qualified name, or points to
    `search_graph`:

    ```
    affected symbol="Wrong.ITenantStore"
    → No symbol named "Wrong.ITenantStore". Call affected again with symbol set to one of these refs:
        1. repo://identity/src/ITenantStore.cs#type:ITenantStore L3
    ```
  - Names may carry their namespace or package, or its end:
    `Identity.Tenants.ITenantStore`, `Tenants.ITenantStore.Find`.
  - `search_graph` ranks a qualified or exact name first, then other case,
    prefix and substring matches (name matching is now case-insensitive),
    declarations before external type stubs and tests; it returns
    `{results, total, truncated}`.
  - `search_graph` and `resolve_api` return short nodes (`ref`, `kind`,
    `name`, `repo`, `path`, `line`, a few props) without `git_*`,
    `call_args`, `var_types` and other index props, which were 2,000 to 6,500
    characters per result on eShop. `get_symbol` still returns every prop.
  Not done: `shortest_path` steps keep member-relative paths; a namespace
  split over nested blocks matches by its innermost part only; same-named C#
  types are not yet told apart by `using` scope. No benchmark has been rerun
  on this change.

- **The real-agent bench scores answer quality first, and has 15 tasks on
  dotnet/eShop** (bench only; no Synapse behaviour changes).
  `bench/harness/agent_run.py` now reports per mode the correct runs (every
  expected item and no wrong one), recall, and how many runs named a wrong
  item; and for `on` runs the Synapse-sufficient rate: runs that call Synapse
  and then no Read or Grep. Tokens stay in the table as a guardrail.
  `tasks.eshop.json` asks about dotnet/eShop at f75cb1d (cloned by
  `make_eshop_fixture.sh`, one workspace member per project) where plain
  search is easy to get wrong or the answer is long (up to 12 items, or a
  path across three services), and every task lists wrong items:

  ```
  on: correct C/R runs; recall F/E; named a wrong item in W/K keyed runs (wrong-free P%)
  on: Synapse-sufficient S/R runs (called Synapse in U; sufficient and correct SC; ...)
  ```

  No agent run on the new tasks has been published yet.
  The prompt now asks for service names too, so `retest-calls-from` (keyed
  by the service `suggest-svc`) can be answered. Limits: one real repo, one
  language (C#); questions and keys are ours; a wrong item that is not in a
  task's `unexpected` list is not caught.

- **C# attributes and `nameof(...)` link to the types they name** (C#).
  `query affected SecurityHeadersAttribute` on dotnet/eShop returned no files,
  though seven controllers carry `[SecurityHeaders]`. Now an attribute on a
  class, property, method, parameter, return value or assembly is a
  `references` edge from the declaration it decorates, and `nameof(Order)` or
  `nameof(Order.Total)` is a `references` edge to `Order`:

  ```
  $ synapse query affected SecurityHeadersAttribute
  seed=type:src/Identity.API/Quickstart/SecurityHeadersAttribute.cs#SecurityHeadersAttribute files=7 symbols=7
    src/Identity.API/Quickstart/Account/AccountController.cs: [references] AccountController L6
    src/Identity.API/Quickstart/Home/HomeController.cs: [references] HomeController L6
    ...
  ```

  `[Audited]` links to a repo type `AuditedAttribute` first, then `Audited`,
  and also to such a type in another workspace member. Attributes and
  `nameof` names that no repo type declares (`[HttpGet]`, `[Authorize]`,
  `nameof(GetAll)`) get no external type node. `nameof` is no longer
  recorded as a call to a `nameof` symbol. Generic constraints
  (`where T : IEntity, new()`) were already type uses; the constrained
  parameter (`T`) is no longer recorded as a constant use.
  Not linked yet: `nameof(Shop.Models.Invoice)` (a fully qualified type is
  read as Type.Member and links nothing), and a `nameof` argument that names
  a property or method declared in another file links when a repo type has
  that name. The first `index` after upgrading re-parses every file.

- **A real-agent token check for the benchmark harness.** `run.py` estimates
  tokens from scripted commands at 4 characters per token; no agent is involved.
  `bench/harness/agent_run.py` asks Claude Code itself. For each task in the
  three mesh task files it runs `claude -p` twice with the same model: once
  with only Read, Grep and Glob, once with those plus the Synapse MCP server.
  It records the token counts Claude Code reports (input, output, cache write,
  cache read), its cost estimate, turns, the tools called, and how many
  answer-key items the final answer names:

  ```
  python3 bench/harness/agent_run.py --model sonnet --runs 3
  python3 bench/harness/agent_run.py --model sonnet --dry-run   # print the commands only
  ```

  It runs on your machine with your signed-in Claude Code and spends your
  usage; it needs no API key and does not run in CI. Limits: three small
  synthetic meshes, one author for questions and keys, answers scored by name
  match, and LLM runs vary, so use `--runs` above 1. No recorded run yet.

- **Java and Kotlin record the types they use** (Java, Kotlin). `query affected Store`
  on a Java interface returned no files; Java and Kotlin set no type references.
  Now field, property and parameter types, return types, locals, `new Store()`
  and Kotlin `Store()`, casts, `instanceof` / `is`, `throws`, generic arguments
  (`Map<String, List<Order>>`) and static receivers (`Status.PAID`) become
  `references` edges, and `extends` / `implements` / Kotlin `: Base()` become
  `inherits` edges. Java and Kotlin link to each other:

  ```
  $ synapse query affected Store
  seed=type:javaapp/src/shop/store/Store.java#Store files=4 symbols=5
    javaapp/src/shop/orders/OrderService.java: [references] OrderService L8, .OrderService L13
    javaapp/src/shop/store/MemoryStore.java: [inherits] MemoryStore L3
    ktapp/shop/billing/Billing.kt: [references] bill L6
    ktapp/shop/billing/Invoice.kt: [references] Invoice L6
  ```

  A name links only to a type in scope: the same file, a single-type import,
  the same package (files with no package count as one package per folder),
  or a wildcard import. A nested type needs an import, or a qualified name
  whose outer type is itself in scope (`Parts.Header` where `Parts` is), and
  an import of a library type (`import java.util.List`) hides a repo type of
  that name. The first `index` after upgrading re-parses every file.
  Not linked yet: nested types inherited from a supertype, Kotlin import
  aliases (`import a.Foo as Bar`), annotations, and types across workspace
  members.

- **C# `HttpClient` calls link to the routes they call** (C#). A C# service
  calling another member through `HttpClient` had no `consumes` edge, so
  `query services --calls-from storefront` listed nothing. Now
  `GetAsync`, `GetStringAsync`, `GetFromJsonAsync`, `PostAsync`,
  `PostAsJsonAsync`, `PutAsync`, `PatchAsync`, `DeleteAsync` (and the other
  `*Async`/`*AsJsonAsync` forms) and `SendAsync(new HttpRequestMessage(HttpMethod.Post, url))`
  are client calls, with URLs from literals, `$"..."`, `+`, same-file
  constants and locals. A `BaseAddress` set in the same file (constructor,
  `new HttpClient { BaseAddress = ... }`, or `AddHttpClient("name" | <T>, c => ...)`)
  is joined as HttpClient joins it; `config["Services:Orders"]` gives the
  token `SERVICES__ORDERS`, the environment variable ASP.NET Core reads for
  that key, so `base_env: [SERVICES__ORDERS]` declares the target:

  ```csharp
  _http.BaseAddress = new Uri(config["Services:Orders"]);
  _http.GetStringAsync($"orders/details/{id}");   // -> orders * /orders/details/{}
  ```

  Limits: the receiver must be declared `HttpClient` (field, property,
  parameter, primary constructor) or come from `new HttpClient()` /
  `CreateClient()` in the file, so `IOrdersClient.GetAsync(id)` is never an
  HTTP call. A `BaseAddress` set in another file (a typed client registered
  in `Program.cs`) is not read: those calls link by path only. A wrapper
  method whose URL is its parameter drops a literal `BaseAddress` path:
  `GetJson($"invoices/{id}")` on a client based at
  `https://billing.internal/api/v1/` is recorded as `/invoices/{}`. Refit,
  RestSharp and Flurl are not read.

- **ASP.NET Core conventional routes** (C#). Controllers routed by
  `MapControllerRoute` had no routes. Now `MapControllerRoute`,
  `MapAreaControllerRoute`, `MapDefaultControllerRoute` and `MapRoute`
  patterns (with `{controller=Home}`, `{action=Index}`, `{id?}`, `{*slug}`,
  constraints and `defaults: new { controller = ..., action = ... }`) are
  joined with the public actions of every `*Controller` without an attribute
  route, in any file of the repo, honouring `[Area]`, `[ActionName]`,
  `[NonAction]`, the `Async` suffix and `[HttpPost]`-style verbs. Under the
  default pattern, `HomeController.Index` serves `/`, `/home`, `/home/index`
  and `/home/index/{}`; `query services --endpoint /orders/details/{id}`
  names `OrdersController.Details`. Limits: a controller must be named
  `*Controller`; a pattern built from non-literal strings is skipped. Only
  the action must be `public`: an `internal` or nested private `*Controller`,
  which ASP.NET Core does not discover, still gets routes. A partial class is
  judged per file, so one part with `[Route]` and one without gives both an
  attribute route and conventional routes.

### Changed

- **MCP lookups answer for the best match instead of failing** (MCP only;
  the CLI is unchanged). When a `symbol`, `from`, `to` or `query` argument
  matches several declarations, or none but a close one, the tool now
  answers instead of returning an error, and puts a short note before the
  JSON that names the match it used and lists the others with the call to
  make for them. In the eShop agent bench (q4) agents retried 0 of 9 such
  errors. Rules:
  - Copies of one type in several services (same name and same base types,
    such as `ProductPriceChangedIntegrationEvent : IntegrationEvent` in
    Catalog.API and Webhooks.API) answer `affected` and `dependencies` for
    every copy, merged. Methods are never merged: overloads and same-named
    methods of different types get one pick. On dotnet/eShop, `affected
    ProductPriceChangedIntegrationEvent` now lists
    `ProductPriceChangedIntegrationEventHandler` in Webhooks.API.
  - Otherwise the answer is for one match: production before tests, types
    before their constructors and files, then the match with the most
    calls, references and inherits edges. `affected Order` on eShop answers
    for the Ordering.Domain aggregate and lists the read model and the
    ClientApp model as alternatives.
  - `shortest_path` tries up to 3 matches of each ambiguous end, keeps
    the shortest path and names the matches it used. `shortest_path CheckoutAsync DeleteBasketAsync` on
    eShop now returns the WebApp → Basket.API → Redis chain.
  - A name with no close declaration still fails, but the error lists up to
    5 indexed names that contain it, with refs and paths.

  Limits: a name with more than 10 matches (`Handle`) still returns the
  ranked error, since a pick among unlisted matches is a guess. Types
  without a base type are never merged as copies. "Most connected" is a
  heuristic and can pick the wrong one of two namesakes; the note lists the
  others so the answer can be checked. `resolve_api` answers for one
  operation, not every spec that declares it.

- **MCP tool definitions are shorter and say when to use Synapse instead of
  Grep.** In a local `bench/harness/agent_run.py` pass, Claude Code with the
  Synapse server loaded called it in only half the runs and still paid for
  the tool definitions in every run. The server now sends instructions at
  `initialize` that map questions to tools:

  ```
  - who calls, uses or breaks if X changes: affected
  - what X calls or needs: dependencies
  - how A reaches B: shortest_path
  ```

  Tool and argument descriptions were rewritten to name the question each
  tool answers. What the model loads per run (instructions plus tool names,
  descriptions and schemas, as JSON) went from 6,241 to 4,438 characters,
  about 1,560 to 1,110 tokens at 4 characters per token; a test caps it at
  4,600. All tools are now annotated read-only and not destructive (mcp-go
  defaulted them to destructive). Not measured yet: whether agents call
  Synapse more often or spend fewer tokens; that needs an `agent_run.py`
  rerun.

- **ASP.NET Core routes match paths case-insensitively** (C#). A route
  declared as `[Route("api/Inventory")]` did not match a call to
  `/api/inventory/{sku}`. Literal segments of routes in `.cs` files now
  compare ignoring case, as ASP.NET Core does; routes of every other
  framework still compare exactly. A C# controller with no `[Route]` whose
  action has a verb without a template (`[HttpGet] Index()`) is now read as
  conventionally routed instead of a route at `/`.

### Removed

- **MCP tools `find_references`, `list_providers` and `list_consumers`.**
  Each duplicated a tool that stays: use `affected` (depth 1 returns the same
  callers, plus other uses, grouped by file) and `resolve_api` (returns
  providers and consumers together). The CLI is unchanged.

### Fixed

- **C# calls through `?.` link in chains and after `await`** (C#). A call
  whose receiver chain has `?.` is now named like the same call with `.`, so
  typed-receiver resolution applies: `_repo?.Items?.Find(1)`,
  `_repo?.Items.Find(1)` and `await _repo?.CountAsync()` link to the method.
  A plain `x?.Method()` already linked. Calls that stay unresolved no longer
  leave symbols named after the source text (`Validations\n ?.Where(...)`,
  `await _rabbitMQConnection?.CreateChannelAsync`): on dotnet/eShop at
  f75cb1d, 30 such symbols are gone and the 37 calls now read `_.Select`,
  `_rabbitMQConnection.CreateChannelAsync` and the like. eShop gains no new
  links to its own methods: the receivers are framework types or untyped
  locals (`catalogItem?.RemoveStock()` after `FindAsync`). Not yet: `var x =
  await svc?.GetAsync()` is not typed from `Task<T>`; a `?.` call on a call
  (`items?.Where()?.Select()`) is named `_.Select` and not linked through the
  return type; and MediatR and HTTP client detection skip `?.` calls
  (`_mediator?.Send`, `_http?.GetAsync`).

- **Same-named C# types resolve by namespace and usings** (C#). A type name
  that several types share now links to the one C# name lookup finds from
  the file: its own namespace, then usings written inside it, then enclosing
  namespaces, then usings at the top of the file and global usings (an alias
  beats a namespace using at each level). Before, a member linked
  its own type of that name even when the file meant another member's, and a
  repository with two such types linked neither. On dotnet/eShop at f75cb1d,
  `affected` on the read-model `Order` no longer lists
  `CreateOrderCommandHandler.Handle` and `CreateOrderDraftCommandHandler.Handle`,
  which use the domain `Order`; they now appear under the domain type:

  ```
  synapse --workspace synapse.yaml query affected 'repo://ordering-api/Application/Queries/OrderViewModel.cs#type:Order'
  seed=type:Application/Queries/OrderViewModel.cs#Order files=5 symbols=5
  ```

  On eShop this moves 3 reference edges, all to the domain `Order`. Two
  types at the same rank stay as before. Not yet: names qualified in code
  (`Domain.Order`), nested namespace blocks, and calls through a variable of
  a same-named type, which still bind by name. C# files are parsed again
  once after upgrading.

- **A copied `.proto` no longer links a gRPC server to a client's copy**
  (all languages; checked on C#). When two members hold the same `.proto`
  (dotnet/eShop keeps `basket.proto` in both Basket.API and ClientApp), the
  name binder linked basket-api's `BasketService.GetBasket` as a `consumes`
  of ClientApp's copy, and ClientApp's generated `BasketClient.GetBasket` as
  an `implements` of its own copy. Now a server method implements only the
  copy in its own member; a client method (type named `*Client` or `*Stub`,
  or a C#/Java/Kotlin method with a `CallOptions` parameter) never
  implements and consumes the copy whose member has a server, else its own
  copy. Copies are matched by gRPC path
  (`/{package}.{Service}/{Method}`); gRPC path literals follow the same rule.
  On eShop (f75cb1d) the name binder wrote 26 edges; the 9 wrong ones above
  are gone and the other 17 are unchanged:

  ```
  basket-api  BasketService.GetBasket   implements  basket-api/Proto/basket.proto#Basket.GetBasket
  clientapp   BasketClient.GetBasket    consumes    basket-api/Proto/basket.proto#Basket.GetBasket
  ```

  Limits: a server method on a type named `*Client` or `*Stub` is read as a
  client; a client method with another type name and no `CallOptions`
  parameter (Go ids carry no parameters, so a Go client needs the `*Client`
  receiver) is read as a server and binds to its own copy only; a member
  "has a server" when any non-client method there has the RPC's name, so a
  `GetBasket` helper next to a copied `.proto` makes clients consume that
  copy too; a server whose `.proto` lives only in another member gets no
  edge; copies that differ in `package` are separate RPCs.

- **Kotlin `fun interface` declarations are indexed** (Kotlin). The vendored
  Kotlin grammar did not parse the `fun` modifier, so a `fun interface`
  produced no type, its methods were filed as top-level functions, and
  `query affected` on it found nothing. The grammar now carries the upstream
  fix (fwcd/tree-sitter-kotlin#169) on top of v0.3.2. On android/nowinandroid:

  ```
  $ synapse query affected DemoAssetManager
  seed=type:core/network/.../demo/DemoAssetManager.kt#DemoAssetManager files=3 symbols=3
    core/network/src/main/kotlin/JvmUnitTestDemoAssetManager.kt: [inherits] JvmUnitTestDemoAssetManager L28
    core/network/.../demo/DemoNiaNetworkDataSource.kt: [references] DemoNiaNetworkDataSource L39
    core/network/.../di/NetworkModule.kt: [references] NetworkModule.providesDemoAssetManager L47
  ```

  Before, the same query matched only the file and returned `files=0`. No
  other Kotlin output changes on that repo. The first `index` after upgrading
  re-parses every file, so an existing index picks this up. The grammar is otherwise still v0.3.2: syntax upstream added later,
  such as context parameters, is not in it, and files that use it rely on
  tree-sitter's error recovery.

- **`affected` on a Go type lists the code that uses it** (Go). Go struct and
  other type usages produced no `references` edges, so
  `synapse query affected ServiceSite` on this repo returned `files=0`. Now
  field and embedded types, parameter and result types, composite literals,
  type assertions, generic arguments and conversions (`T(x)`, `pkg.T(x)`)
  link the declaration that uses them to the type. On this repo the same
  query returns 5 files and 9 symbols, the same uses `grep` finds.
  A bare `T` links only to a type in the same directory, and `pkg.T` only to
  the repo directory the file imports by path (the longest directory the
  import path ends in, so `example.com/shop/internal/model` is
  `internal/model`, not a root `model/`). A same-named type in another
  package never matches. Not linked yet: a method's own receiver type (left
  out on purpose), a package-level `var s Service` using a type of its own
  package (cross-package package-level uses do link), dot imports (`import . "pkg"`), type aliases
  (`type A = B`), and packages outside the indexed repo.

## v0.6.1

### Breaking

- **`query co-changes --json` prints an object, not an array** (all
  languages). Plain `--json` printed `[]` for a file with no partners and gave
  no reason, while the text output and `--json --explain` explained it. Now
  `--json` always prints `{"co_changes": [...], "explain": {...}}`, the shape
  `--json --explain` already used, with the window (`max_commits`,
  `commits_scanned`, `window`), `min_support` and the reasons. Scripts that
  read the array must read `.co_changes` instead, e.g.
  `synapse query co-changes a.go --json | jq '.co_changes[].path'`.
  `--explain` still adds the counts to text output. The MCP `co_changes` tool
  is unchanged (it already returned `explain`).

### Added

- **Files that call a service through a generated client link to it** (C#). A service
  reached only through a client package (`edge` injects `IPeopleClient` and
  calls `services.AddPeopleClient()`, both from NuGet) had no link, so
  `query services --calls-from edge` did not list `people`. Now a member can
  list the names other members use to reach it, and every file that uses one
  links to it:

  ```yaml
  - name: people
    path: ./people
    http:
      clients: [IPeopleClient, AddPeopleClient]
  ```

  `synapse query services --calls-from edge --sites 10` lists
  `people clients=AddPeopleClient,IPeopleClient` with each file
  (`match=client_type`). With no config, a C# `*Client` type declared in a
  member that serves HTTP routes (a client built from the service's own repo)
  links the same way. C# calls in top-level statements (`Program.cs` with
  minimal hosting) are now recorded as calls from the file, so
  `builder.Services.AddPeopleClient()` counts. On the v0.6.0 retest mesh, with
  a new task for this question, Synapse answers 8 of 8 tasks (was 7 of 8).
  Limits: the link is to the service, not to a route, so `--endpoint` and
  `affected` from a handler do not reach these files; names are bare and
  written by hand; a different type with the same simple name links too
  unless the file's own member declares it; the no-config rule is C# only and
  skips members with no routes; `http.clients` reads the type and call names
  every extractor records, but only C# is tested. Generated clients are not parsed and no
  OpenAPI spec is read for them.

- **Rails `routes.rb` routes link to their callers and controllers** (Ruby).
  Only `mount` was read in a Rails routes file, so a call to a Rails service
  had no provider. Now `Rails.application.routes.draw`, an engine's
  `Engine.routes.draw` and the `config/routes/*.rb` files `draw(:name)` loads
  declare routes: `get`/`post`/`put`/`patch`/`delete` with `to:`, `=>`,
  `controller:`/`action:` and `on:`, `match ... via:`, `root`; prefixes from
  `namespace` (with `path:`/`module:`), `scope` (a path, `path:`, `module:`,
  `controller:`) and `controller` blocks; and `resources`/`resource` with
  `only:`, `except:`, `path:`, `controller:`, `module:`, nesting, `member` and
  `collection`. Each route's handler is the controller method Rails would
  call: `admin/photos#index` is `index` on `Admin::PhotosController`, or on a
  `PhotosController` nested in `module Admin` in
  `controllers/admin/photos_controller.rb`; a class of the same short name in
  another module is not linked. Example: `namespace :api do namespace :v1 do resources :widgets do
  collection { get :suggest } end end end` serves `GET /api/v1/widgets/suggest`,
  and `query services --endpoint /api/v1/widgets/suggest` prints
  `handled by WidgetsController.suggest (app/controllers/api/v1/widgets_controller.rb:12)`.
  Limits: concerns, `shallow:`, `path_names:` and a `draw` inside a scope are
  not followed; optional segments are dropped (`photos(/:id)` is `/photos`);
  irregular plurals (`resource :person`) get the wrong controller name; an
  engine's routes are taken to use `isolate_namespace` (`Billing::Engine`
  routes go to `Billing::` controllers).

- **Ruby HTTP clients link to the routes they call** (Ruby). Ruby code had
  routes but no client calls, so a Ruby service calling another member showed
  no link. Now Faraday, Net::HTTP and HTTParty calls are client calls, and a
  method whose path parameter reaches one is a wrapper. Faraday: connections
  from `Faraday.new(url: base)` held in a local, an instance variable, a
  constant or a method (`def conn; @conn ||= Faraday.new(...) end`), their
  verb calls, `run_request(:get, path, ...)` and `get { |req| req.url path }`;
  a relative path joins the base path and a path starting with `/` replaces
  it, as Faraday does. Net::HTTP: `Net::HTTP.get/get_response/post/post_form`,
  `Net::HTTP::Get.new(path)` (and the other verbs), and `Net::HTTP.new(host)` /
  `Net::HTTP.start(host) do |http|` instances. HTTParty: `HTTParty.get(url)`
  and classes that `include HTTParty`, with `base_uri` joined to `get '/x'`,
  `self.class.get` and `Client.get`. `ENV["X"]` and `ENV.fetch("X")` are now
  recorded as env reads, so a Ruby member that reads another member's
  `base_env` gets the declared match. Example: in `testdata/fixtures/workspace-ruby`, after
  `synapse index --workspace .`,
  `synapse query services --workspace . --calls-from storefront` lists
  `WidgetsClient.suggest` (`@conn.get("widgets/suggest")` under
  `#{WIDGETS_URL}/api/v1`) calling the Padrino route
  `GET /api/v1/widgets/suggest`, and `OrdersApi.lines` calling the Grape
  route `GET /api/v2/orders/{}/lines` through `ORDERS_URL`. Limits: other
  clients (RestClient, Typhoeus, Excon, HTTPX, Sawyer, generated SDKs) are
  not read; a client created in one file and used in another is not
  followed; a wrapper's calls keep only the base's tokens, not its base path;
  an instance variable or local holding a client is matched by name across
  the whole file; `Net::HTTP::Get.new(path)` takes the host of the instance
  it is sent through (`http.request(req)` in the same method) or of the
  file's only Net::HTTP instance, otherwise the path is same-origin.

- **C# types from another workspace member or a package have users** (C#).
  `affected` used to miss a type declared in another member (`edge` injecting
  `ITenantStore` from `identity`) and answered `not found` for an interface
  from a NuGet package. Now, in a workspace, a C# declaration that uses a type
  its own member does not declare links to the one type of that name in
  another member whose namespace the file imports (a `using`, a
  `global using`, or its own enclosing namespace), and a call through a field
  or parameter of that type (`_store.Find(id)`) links to that type's method and
  its implementations in that member. A type no indexed file declares gets one
  external node (`type:external#IPeopleClient`) shared by every member that
  uses it. Example: `synapse query affected IPeopleClient --workspace ws`
  lists `src/PeopleSync.cs` (constructor injection) and `src/Program.cs`
  (`AddHttpClient<IPeopleClient, PeopleClient>()`). Limits: C# only; a fixed list of
  common .NET and ASP.NET Core names (`Task`, `List`, `ILogger`,
  `HttpClient`...) and type parameters get no external node; a fully
  qualified use (`Identity.Tenants.ITenantStore`) and a `using` alias are not
  resolved across members; a name declared in two other visible members, or in
  two files (partial types), stays unlinked; methods of an external type
  (`_people.ListAsync`) are not nodes; dispatch reaches implementations in the
  interface's own member only. Accessibility is not recorded on C# types, so
  an `internal` or `private` type also links across members when its name is
  unique and its namespace visible (wrong for separate compilations). A file
  that declares two namespaces makes all its types visible to a `using` of
  either. A `global using` applies to every file in the member, so two
  projects in one member share it. A type of the same simple name anywhere in
  the caller's own member blocks the cross-member link, even from a file that
  cannot see that local type. On the v0.6.0 retest mesh, Synapse now answers
  7 of 7 tasks (was 4 of 7).

- **`affected` explains an empty answer for a file name** (all languages).
  When a name resolves to a file's module (`ITenantStore` to `ITenantStore.cs`)
  because no declaration of that name was parsed in the file, and nothing is
  affected, the answer adds a `note:` line (`note` in JSON and in the MCP
  `affected`/`dependencies` tools) saying so and pointing at the
  `index parse failed` log line as the usual cause.

- **Configurable co-change window** (all languages). Co-change used to read
  only the newest 500 multi-file commits, so a pair of files that last changed
  together before that had no co-change edge and no way to get one. Now
  `synapse index . --cochange-commits 2000` widens the window, and
  `cochange.max_commits` in `synapse.yaml` sets it for all members or per
  member (the flag wins). The window used is recorded at index time, and the
  explain reasons name it when it cut history short, for example: `no commit
  in the newest 500 commits scanned touched this file; the window is the
  newest 500 multi-file commits (widen it with ...)`. Limits: the scan still stops after
  max(4 x window, 2,000) commits in total, a larger window makes indexing
  slower, and single-repo indexes take the window from the flag only
  (`synapse.yaml` applies with `--workspace`).

- **Ruby HTTP routes link to their callers** (Ruby). Sinatra, Padrino and
  Grape routes used to be invisible, so a call to a Ruby service had no
  provider, or bound to a mock. Now routes declared with `get '/x' do`,
  Padrino `get :name, map: '/v1/x' do`, `controllers :name` (with `map:` and
  `with:`), and Grape `prefix`, path `version`, `resource`/`namespace` and
  `route_param` are routes, served under the prefix that mounts the app:
  `Padrino.mount('Api::App', ...).to('/api')`, `map '/api' do run Api::App end`
  in `config.ru` (now indexed), or `mount Api::Root => '/api'` in Grape or
  Rails routes. Example: a Python `httpx.get(f"{WIDGETS_URL}/api/v1/widgets/suggest")`
  in one member lists under `query services --calls-from reports` as
  `GET /api/v1/widgets/suggest` in the Padrino controller file. Limits:
  Ruby HTTP clients (Faraday, Net::HTTP, HTTParty) are not extracted; regexp
  routes, a computed path and Padrino `parent:` are skipped; an app class is
  matched by constant name, so two apps with the same unqualified name in
  different modules mount only when referenced by their full name.

- **`query docs` finds Markdown by a constant's value or a route path** (all
  languages). Docs used to link only when they named a symbol, so
  `query docs ASSISTANT_ENDPOINT` and `query docs /api/v1/ai/assistant-service/run`
  were "not found" when the Markdown quoted only the path. Now `synapse index`
  links a Markdown line to a string constant whose value it quotes and to a
  route whose path it quotes (`{id}`, `:id` and `<int:id>` count as the same
  parameter; a full URL counts by its path), and `query docs` (and MCP
  `docs_for_symbol`) accepts a path, `GET /path`, a URL or a value such as
  `orders.created`. A value or path that no route or constant holds is searched
  as text in indexed Markdown (source `text`), which also finds docs in another
  workspace member. Hits now carry a `line`, and the text output prints
  `path:line` (with the member name under `--workspace`) where it used to
  print the node id; `--json` still has `id`, so scrape that instead. Example: with
  `const ASSISTANT_ENDPOINT = "/api/v1/ai/assistant-service/run"` and a doc
  line ``Requests go to `POST /api/v1/ai/assistant-service/run` ``, both
  `query docs ASSISTANT_ENDPOINT` and `query docs /api/v1/ai/assistant-service/run`
  print `[edge] docs/assistant.md:3 ...`. Limits: a value must be 5+ characters,
  without spaces, and contain one of `/ . : @ -`, so plain words (`"enabled"`)
  never link; a value shared by more than 5 constants does not link at index
  time; matching is by whole token, so a prefix (`/api/v1/run` inside
  `/api/v1/run/v2`) does not count; index-time links stay within one member;
  a path built at runtime (`base + "/run"`) is not a value.

- **Benchmark harness: route and C# tasks from the v0.6.0 retest** (Ruby,
  Python, C#). `bench/harness/fixture-mesh-retest` is a synthetic workspace: a
  Padrino-style Ruby `suggest-svc` mounted at `/api`, a Python `service-b`
  whose clients call it with an f-string, a constant and `+` concatenation, a
  generic `/api/v1/{type}/{id}` helper and a `mock_server.py` outside any test
  folder, and two C# members where one injects an interface declared in the
  other and one uses an interface from a NuGet package. `tasks.mesh-retest.json`
  asks 7 questions about it. Build it with
  `./make_mesh_retest_fixture.sh /tmp/bench/retest`. Tasks can now list
  `unexpected` items: a wrong caller in the output makes the answer incomplete
  and is counted under `wrong`. Task files without the key score exactly as
  before. The baseline at `675103c` (Synapse 0 of 7 complete, grep 7 of 7) is
  in `bench/harness/results/mesh-retest-baseline-675103c.json`. Limits: one
  author wrote the questions and keys, the members share one git repo, and the
  Ruby DSL is a guess at the tester's (Padrino `get :name, map:`).

- **`synapse index` takes several paths into one graph** (all languages).
  It used to accept one path, so two folders of one repo needed two indexes
  and calls between them were never linked. Now
  `synapse index services/api services/worker` builds one graph, and
  `synapse query affected ProcessOrder` lists callers in both folders. The
  graph root is the nearest folder above the paths that holds `.git` (else
  their common folder); file paths are stored relative to it and the graph
  goes to `<root>/.synapse`, so run queries from that root. `.gitignore` rules
  from the root down still apply, and a folder you name is indexed even if a
  rule above it ignores it. Folders dropped from the list on a later run are
  removed from the graph. Limits: with one path nothing changes (that folder
  stays the root), so switching between one and several paths on the same
  `--data-dir` re-indexes every file; paths with no common folder below the
  filesystem root are refused; separate repos still need `--workspace`.

- **Clojure is indexed** (Clojure). `.clj`, `.cljc` and `.cljs` files used to
  be skipped without a message, so `query neighborhood post-feature` in a
  Clojure service answered `graph: not found`. Now each `ns` is a module,
  `defn`, `defn-`, `defmacro`, `defmulti`, `def` and other `def*` forms are
  function nodes under their own names (hyphens, `?` and `!` included), and
  `defprotocol`, `defrecord` and `deftype` are types. Calls through an alias
  (`users/find-user`), a `:refer` list or `:refer :all` resolve to the var in
  that namespace, and requires link module to module. Example:
  `synapse query affected find-user` lists the handlers and tests that call it
  from other namespaces. Limits: the files are read by a built-in reader, not
  a tree-sitter grammar; macros other than the `def` forms are not expanded,
  so names bound inside a custom macro may show up as calls; calls into
  libraries stay unresolved; Java interop is not linked; Clojure has no HTTP
  route linking; not benchmarked.

- **Index runs name the languages they skip** (all languages). Source files
  with no parser (Rust, Scala, Elixir, Vue and others) used to be left out
  with no message. `synapse index` now logs a warning per language and prints
  a summary line, e.g. `not indexed (no parser): rust (812 .rs files)`. The
  counts are also in the index stats (`unsupported`). Files that are not
  source code (`.txt`, `.edn`, `.sql`) are not counted.

### Fixed

- **Go method calls through a receiver, parameter or local link** (Go).
  `idx.resolveTypeEdges(...)` inside an `Indexer` method gave no calls edge,
  so `affected resolveTypeEdges` listed 0 files. Now a call `x.M()` links to
  `T.M` when `x` is the method's receiver, a parameter declared `T`, `*T` or
  `T[...]`, or a local made with `var x T`, `x := T{...}` or `x := &T{...}`,
  and `T` is a type of the caller's own package. Indexing this repository at
  e8f14b5 gives 416 more calls edges than before (and 35 references edges
  from the next item); no edge that resolved before changes target. Example:
  `synapse query affected Indexer.resolveTypeEdges` lists
  `Indexer.resolveCalls`. Limits: a value whose type is in another package
  (`s graph.Store`), a field chain (`idx.store.PutNode`), a local from a
  function result (`x := NewT()`) and calls through an interface are still
  resolved by name only, as before. A func literal inside the function that
  reuses one of its variable names with another type leaves calls through
  that name unlinked.
- **A Go function used as a value is a reference** (Go). A function passed
  or stored without being called (`Language{ExtractSource: extractClojure}`,
  `http.HandleFunc("/", handler)`, `run(handlers.Serve)`) had no edge to it.
  Now it gets a `references` edge from the function (or package-level var)
  that uses it, so `synapse query affected extractClojure` lists
  `NewRegistry` in `internal/parse/registry.go`. A bare name links to the one
  function of that name in the same package, `pkg.Func` to the one in a
  package named `pkg`. Limits: method values (`idx.handle`) are not linked.
- **`Type.Method` seeds resolve** (all languages). `query affected
  ITenantStore.Find` answered `not found`; only a bare name (often ambiguous)
  or the full ID worked. Now a seed `Type.Member` matches the declaration it
  names, also written `Type::member`, `(*Type).Method` (Go) or with a
  trailing `()`, and `Inner.run` finds `Outer.Inner.run` when nothing matches
  exactly. Overloads (`Find(string)`, `Find(int)`) are still listed as an
  ambiguous choice. A bare name that matches a declaration still wins over
  this lookup.
- **Index errors name the workspace member** (all languages). In
  `index --workspace`, a failed file used to log `path=api/schema.graphql`
  with no member, and each member logged `msg="index complete"`, which read
  like success. Now every index log line carries `repo=<member>`, file
  failures add `file=<member>:<path>`, the per-member line reads
  `msg="index repo files done"`, and after the summary each failed file is
  printed once, e.g.
  `error: beta:api/schema.graphql: parse: graphql: parse: ...`, so CI can
  `grep '^error: beta:'`. The exit error names the members:
  `workspace index finished with 1 error(s) across 1 repo(s): beta`.
  Single-repo `index` prints the same `error:` lines. Limits: failures that
  belong to no file (call, import, HTTP or event resolution) count in
  `errors=` but get no `error:` line; the slog line text changed, so a log
  filter on `msg="index complete"` must move to the stdout summary
  (`index complete:` / `workspace index complete:`, unchanged). A member
  whose every file fails no longer stops `index --workspace`: the later
  members are still indexed and its files are listed like any other.
  The exit code stays non-zero.

- **A file that fails to parse no longer keeps its earlier graph** (all
  languages and specs). On a re-index, a file that was indexed before and
  now fails to read or parse used to keep its old nodes and edges, so
  queries, HTTP binding, doc links and co-change answered from code that was
  no longer there; a workspace member whose files all failed kept its whole
  previous graph. Now those nodes are removed, as for a deleted file, and the
  error line says so:
  `error: beta:api/schema.graphql: parse: ... (previous index of this file removed)`.
  `Stats` in JSON gains `dropped`, and each such entry in `file_errors` has
  `"dropped": true`. The next run that parses the file indexes it again.
  Limits: until then, callers in other files lose their edges into it, so
  `affected` on a symbol in that file returns nothing; the `index complete:`
  summary lines do not count dropped files.

- **A path parameter in a call no longer matches a literal route segment**
  (all languages). `f"/api/v1/widgets/{widget_id}"` used to be linked to
  `GET /api/v1/widgets/suggest`, and a generic helper calling
  `/api/v1/{entity_type}/{entity_id}` to that same route. A call's
  dynamic segment now matches only a route parameter; a literal still fills a
  parameter (`/orders/42` is `/orders/{id}`). On the vercel/next.js
  `examples/` workspace (202 members) the 27 links are unchanged.
- **Mock servers outside test folders are mocks** (all languages). File names
  split on `_` and `-` as well as `.`, so `mock_server.py`, `fake_api.py` and
  `orders-mock.ts` are mocks, as are `mockServer.ts` and `FakeOrdersApi.cs`,
  and so is a route whose handler is mock-named (`def mock_suggest()`,
  `test_reason=handler`). A member's own mock routes no longer stop its calls
  from being linked to the real service, even with `--include-test-routes`.
  Still not detected: mocks named only in a docstring or comment. A real
  service with a mock-like name (`fake_news_api.py`) is now taken for a mock.
- **`query services` says what a member summary leaves out.**
  `--calls-from` and `--consumers-of` end with `plus N same-member call(s)`
  (those calls were silently left out) and `--calls-from` with
  `N unlinked call(s) match only a mock route`. `--endpoint` lists
  `unlinked callers`: call sites whose path matches but that are linked to no
  route, so `--endpoint '/api/v1/widgets/suggest'` names the callers even when
  the provider is in Ruby, which has no route extraction yet. JSON adds
  `same_member_calls`, `mock_only_calls` and `unlinked_callers`.

- **Co-change works when you index a subdirectory** (all languages). `synapse
  index services/api` inside a monorepo used to print `degraded: co-change
  skipped (no git repository at the index root)` because `.git` sat higher up.
  Synapse now walks up to the enclosing git repository (linked worktrees and
  symlinked paths included) and reads only commits that touch the indexed
  folder, with paths relative to it. Example: in `services/api`,
  `synapse query co-changes handler.go` lists `store.go` if the two change
  together. Workspace members that are folders of one repository get the same.
  Limits: files outside the indexed folder never appear as co-change partners;
  a commit that touches more than 100 files in the whole repository is still
  skipped as bulk even if few of them are in the folder; the commit budget
  (2,000 by default) counts only commits that touch the folder, and at most
  ten times that many other commits are skipped before the scan stops; renames
  are not followed. The not-git message now reads "no git repository at or
  above the index root".

## v0.6.0

### Added

- **String constants in C#, Java and Kotlin are nodes** (C#, Java, Kotlin).
  C# `const string` and `static readonly string` fields, Java
  `static final String` fields and interface fields, and Kotlin `const val`
  (plus `val` at file level or in an `object`) bound to a string literal
  become `constant` nodes, so name and value lookup work as they do for Go,
  Python and JS/TS. Example: `synapse query affected orders.shipped` returns
  the Kotlin `Topics.SHIPPED` constant and the files that use it. Uses link
  when qualified (`Topics.OrderCreated`, `Order.KIND` for a companion
  object), or bare inside the declaring type, through `import static` /
  `using static` / a Kotlin import, or for a Kotlin top-level constant in the
  same folder. Locals (`const` in a C# method), parameters, lambda and loop
  variables are never constants, and a local or parameter with a constant's
  name is not counted as a use of it. Limits: constant names that start with
  a lower-case letter are not linked; a bare use from a nested or derived
  type, or through Java interface inheritance, is not linked; two types with
  the same name declaring the same constant link to neither; interpolated
  strings, concatenations, Java text blocks and non-string constants are not
  nodes.

- **C# calls through an interface or base type reach the implementations**
  (C#). `_orders.PlaceOrder(c)` with `_orders` declared as `IOrderService`
  used to link only to `IOrderService.PlaceOrder`, so
  `query affected OrderService.PlaceOrder` missed every controller that holds
  the interface. The call now also links to `PlaceOrder` on every type that
  implements or inherits `IOrderService` (directly or through a base class)
  with the same parameter list. These edges are `calls` edges with
  `dispatch=implementation` and `via=<the named method>`, and query output
  labels them `calls_impl` instead of `calls`. Fields and properties declared
  in a base class (`protected readonly IOrderService _orders;` in
  `BaseController`) and methods inherited from a base type now resolve too.
  On dotnet/eShop this adds 117 dispatch edges and resolves 19 calls that
  were unresolved before. Limits: a call through an interface with more than
  16 implementations links to none of them; implementations in test files
  are linked only from test code; bare calls (`Send()` inside the base class)
  are not resolved; Java, Kotlin and Swift calls are unchanged. (`new`
  members, factory receivers and overloads: see the next entry.)

- **C# overloads, factory-built locals and `new` members** (C#). Three gaps
  in C# call resolution are closed. Overloads: `_repo.Get(42)` now links to
  `Get(int)` and `_repo.Get("bob")` to `Get(string)`; before, a type with two
  `Get` methods gave no edge. The choice uses the argument count (optional
  and `params` parameters included) and the argument types the index can
  see: literals, `new T()`, casts, and variables with a declared type, where
  a subtype fits a base-typed parameter. Factory locals:
  `var order = OrderFactory.Create(); order.Ship();` and
  `var order = await _repo.LoadAsync(id);` now link `order.Ship()` through
  the factory's return type (`Task<T>` and `ValueTask<T>` when awaited).
  Hidden members: a `calls_impl` edge is no longer added to a method declared
  with `new`, to anything below it, or below a method that is not `virtual`,
  `abstract` or `override`; a type that lists the interface again in its base
  list still counts as an implementation. On dotnet/eShop this resolves 29
  calls that were unresolved before and adds 1 dispatch edge; eShop declares
  no `new` members, so no dispatch edges were removed there. A method with a
  `params` array now has the array in its ID (`CombineUri(string[])`, was
  `CombineUri()`), so it no longer collides with an overload without it.
  Every file is re-parsed once after upgrading, because the index now
  records C# modifiers, return types and call arguments. Limits: when two
  overloads fit equally (`Find(null)` with `Find(Order)` and
  `Find(Customer)`), no edge is made; implicit user-defined conversions,
  generic type inference and extension methods are not considered;
  `Factory().Run()` chains, fields assigned from a factory and generic
  factories (`Create<T>()`) are not typed.

- **Find a route by its path** (all languages with route extraction). Every
  command that takes a symbol (`neighborhood`, `affected`, `dependencies`,
  `path`, and the MCP tools) now accepts `/api/orders`, `post /api/orders/{id}`,
  `GET /api/orders/:id` or a full URL, and returns the code route that serves
  it. Example: `synapse query neighborhood '/api/orders/summary'` used to say
  "symbol not found"; it now starts at `GET /api/orders/summary` in the
  controller. Path parameters match by position (`{id}`, `:id`, `<id>`,
  `[id]`), the method is case-insensitive, and a path without a method matches
  every method on it. Not yet: matching a route whose template is built from a
  constant, or a client call site by its URL.

- **`query services --endpoint 'METHOD /path'`** (workspaces). Lists the code
  route that serves one endpoint in any member, its handler, and every call
  site linked to it, grouped by member. Routes in test or mock code (MSW
  handlers, test servers, `*.Tests` projects) are listed under "mocks", never
  as the provider. Example: `--endpoint 'GET /api/orders/summary'` on the mesh
  fixture prints the `OrdersController.GetSummary` handler, `loadOrderSummary`
  in `web` and `fetchOrderSummary` in `mobile`, and the two mocks. Call sites
  that HTTP linking did not bind (see the HTTP linking limits) are not listed.

- **String constants are nodes** (Go, Python, JavaScript, TypeScript). A
  top-level constant bound to a string literal (Go `const`, a Python
  module-level `UPPER_CASE = "..."`, a JS/TS top-level `const`) becomes a
  `constant` node with its value, and the code that uses it gets a
  `references` edge, so `affected` works on it. You can look one up by name or
  by value: `synapse query affected '"orders.created"'` (quotes optional)
  returns the constant that holds that string and the files using it. On this
  repo, `query affected EdgeReferences` now lists the same 7 files as
  `grep -rlw`. Limits: Swift, Ruby, PHP and C/C++ constants are not
  extracted (C#, Java and Kotlin: see above); non-string constants (numbers, `iota`) are not nodes;
  Python and JS/TS uses are only linked for `UPPER_CASE` names; a use only
  links when exactly one constant has that name (Go: in the same package, or
  in the package named by `pkg.Name`); string literals that are not bound to a
  constant cannot be looked up.

- **C# calls resolve through the receiver's declared type** (C#). A call
  `x.Method()` or `this.x.Method()` now links to `Method` on x's type when x
  is a field, property, method or primary-constructor parameter, an explicitly
  typed local, or `var x = new T(...)` / `var x = (T)y`. Example: in
  `OrdersController`, `_orders.PlaceOrder(...)` with
  `private readonly IOrderService _orders` now calls
  `IOrderService.PlaceOrder`, so `query affected` on that method lists
  `OrdersController.Create`. Before, two methods named `PlaceOrder` left the
  call unresolved. Not yet: receivers declared in a base class,
  `var x = Factory()`, pattern variables, `x?.Method()`, and overloaded
  methods (two `Save` on one type link neither). A call through an interface
  links to the interface method, not to its implementations.

- **Absolute-URL clients link on one specific path segment** (JS/TS, Python).
  A client URL written as an absolute literal, with same-file constants
  inlined (`const BASE = "https://orders.example.com"; fetch(`${BASE}/api/orders/${id}`)`),
  now links to the one other workspace member that serves exactly that path
  (`GET /api/orders/{id}`), with `match=whole_path`. Before, inference needed
  two specific segments (`api` does not count). The whole path must match,
  with nothing before it, and exactly one member may serve it. Not yet: an
  absolute URL whose host comes from an env var or config. Known risk: a
  third-party URL whose path equals one member's route exactly would link.

- **`query co-changes` says why a result is empty** (all languages). An empty
  answer now prints the reasons from the last index, and `--explain` prints the
  commit counts for any result (with `--json`, output becomes
  `{"co_changes": [...], "explain": {...}}`; without `--explain` the JSON array
  is unchanged). The MCP `co_changes` tool always returns an `explain` field.
  Example, a file only ever committed on its own:
  `no co-change neighbors: - 25 commits of 26 changed only this file
  (single-file commits are not counted)`. Reasons covered: single-file commits,
  bulk commits (over 100 files), partners below minimum support (2 shared
  commits), partners that are not graph files (docs, config, deleted paths),
  the scan window, shallow clones and an index root with no git repository. Re-index once to
  record the counts; a graph from an older Synapse says so instead. Renames are
  not detected: a renamed file's history before the rename is not counted.

- **ASP.NET Core routes are extracted** (C#). Attribute routes on controllers
  (`[Route]` on the class and action, `[HttpGet]`/`[HttpPost]`/... with or
  without a template, `[controller]`, `[action]` and `[area]` tokens, and
  `~/` or `/` action templates that replace the controller prefix) and
  minimal APIs (`MapGet`/`MapPost`/`MapPut`/`MapDelete`/`MapPatch`/`MapMethods`,
  under `MapGroup` prefixes built in the same file) become route nodes, so a
  workspace links TS or Python clients to a C# service. Example:
  `[Route("api/[controller]")] class OrdersController` with `[HttpGet("summary")]`
  now serves `GET /api/orders/summary`. Not yet: conventional routes
  (`MapControllerRoute("{controller}/{action}")`), templates built from
  constants or interpolated strings, and C# HTTP clients (`HttpClient.GetAsync`).
  Token values are lower-cased; other route text keeps its case and matching
  is case-sensitive.

- **Benchmark harness: a C# and multi-service fixture** (C#, TypeScript).
  `bench/harness/fixture-mesh` is a synthetic workspace: an ASP.NET Core
  `orders-api` with an interface, DI registrations, a class hierarchy and Moq
  tests, plus `web` and `mobile` TypeScript clients with MSW and Express mocks.
  `tasks.mesh.json` asks 11 questions about it (interface impact, type usages,
  inheritance, an ambiguous class name, callers, file dependencies, and which
  code serves or calls an HTTP route). Build it with
  `./make_mesh_fixture.sh /tmp/bench/mesh` and run it with
  `run.py --workspace … --approaches grep,synapse`. The `--approaches` flag is
  new: it skips Graphify, so `--graph` is no longer required. The baseline at
  `74c707b` is in `bench/harness/results/mesh-baseline-74c707b.json`. Limits:
  one author wrote the questions and keys, the members share one git repo, and
  no co-change questions are asked.

- **Inngest events link senders to the functions they trigger** (JavaScript,
  TypeScript). A new `triggers` edge goes from code that sends an event
  (`inngest.send(...)`, `step.sendEvent(...)`, or an outbox insert such as
  `insertOutboxEvent({ eventName })`) to every `inngest.createFunction` whose
  `triggers` (or v2 `{ event }`) config names that event. `query path`,
  `affected` and `dependencies` walk it, so a route handler that enqueues work
  now reaches the background function that does it. Event names must be
  static strings; a function requeueing its own event gets no self edge. See
  [docs/impact-queries.md](docs/impact-queries.md#events-inngest).
- **Module-level functions wrapped in a call are indexed** (JavaScript,
  TypeScript). `export const publishFn = inngest.createFunction(cfg, async () => …)`,
  `const Button = memo((props) => …)` and `export const POST = withAuth(async (req) => …)`
  are now function nodes, so `query path`, `neighborhood`, `affected` and
  `dependencies` find them by name. The wrapper call and the function body's
  calls belong to the declared name. A value counts as a wrapped function when
  a call (or a nested call, up to 4 deep) takes a function literal as an
  argument; `as`, `satisfies`, `!` and parentheses around the call are looked
  through. Collection and promise methods (`rows.map(fn)`,
  `fetch(url).then(fn)`) produce values and are not indexed as functions, and
  neither is anything inside a function.
- **Root-relative client calls link to their own repo's routes**
  (JavaScript, TypeScript, Python). A call such as `fetch('/api/users')` or
  `` fetch(`/api/users/${id}`) `` now links to the same member's route at
  exactly that path, so a single-repo index (for example a Next.js app and its
  `app/api` routes) links its pages to its handlers. The edge has
  `match=same_origin`. If the member does not serve the path, the call falls
  through to cross-member inference as before. Limits: protocol-relative
  (`//host/x`) and absolute URLs are not treated as same-origin, and a call
  whose method is chosen at runtime against several routes on one path is
  counted as ambiguous and not linked. See
  [docs/http-linking.md](docs/http-linking.md).
- **C# type references and inheritance** (C#). The C# extractor now records the
  types a declaration uses, so `references` and `inherits` edges exist for C#
  and `affected`, `dependencies` and `path` follow them. Covered: parameter,
  return, field, property and local types; generic arguments
  (`services.AddScoped<IOrderService, OrderService>()`, `new Mock<IOrderService>()`);
  `new T()`, `typeof(T)`, casts, `is`/`as`, `catch (T e)`; a PascalCase
  receiver (`Order.Create()`), which is a guess since properties are
  PascalCase too (same-file properties and fields are skipped; an inherited
  property named like a repo type gives a false edge); and the base list of classes, interfaces, structs and
  records. Example: `synapse query affected IOrderService` on a service with
  an implementation, a controller that takes it by constructor, a DI
  registration and a Moq test now lists all 4 files (it listed 0). Not yet:
  attributes (`[Authorize]`), generic constraints (`where T : IFoo`),
  `nameof(T)`, and two types with the same simple name in different
  namespaces (no edge is made, as in the other languages).

### Fixed

- **Go calls and constants resolve when a package is not named after its
  folder** (Go). `client.Do()` with `go-client/` declaring `package client`,
  or `store.Save()` with `store/v2/` declaring `package store`, stayed an
  unresolved symbol, and `client.Endpoint` linked to no constant. The index
  now matches the qualifier against the package names declared in the
  imported folder as well as the folder name. Limit: a constant read as
  `pkg.Name` is matched by package name without checking the file's imports,
  so two packages of the same name that both declare it link to neither.

- **Go calls through an aliased import and inside package-level func
  literals** (Go). A call written `synapsegit.AnalyzeReport()` after
  `import synapsegit ".../internal/git"` now resolves to `AnalyzeReport`, the
  same as `git.AnalyzeReport()`; constants read through an alias link too. A
  package-level var whose value holds a func literal, such as a cobra command
  with a `RunE`, is now a function node named after the var, and the calls in
  it belong to it. Example: `synapse query affected runWorkspaceIndex` on this
  repo used to list nothing; it now lists `indexCmd`. Calls in func literals
  inside named functions already belonged to the enclosing function and still
  do. Not yet: package-level vars whose initializer calls code without a func
  literal (`var re = regexp.MustCompile(...)`), and a local variable that
  shadows an import alias is read as the alias.

- **Shallow clones get co-change from the history they have** (all
  languages). `index` used to log `WARN git co-change analyze err="object not
  found"` and skip co-change entirely in any `git clone --depth N` checkout,
  then print `index complete ... errors=0`. The walk now stops at the shallow
  boundary, so a depth-10 clone still links files changed together in its
  last 9 commits. `index` and `index --workspace` print a `degraded:` line
  after the summary when a feature is partial or skipped, for example
  `degraded: co-change skipped (shallow clone: 1 commit of history, none
  usable)` (followed by a `git fetch --unshallow` hint), or `co-change skipped
  (no git repository at the index root)`. The exit code does not change. `--report` output
  does not show degraded features yet.

- **A class name no longer resolves as ambiguous because of its constructor**
  (C#, Java). `synapse query affected OrdersController` failed with
  "ambiguous symbol (3 matches)" because the constructor is a method with the
  same name in the same file. The type declaration now wins over its own
  constructors. A same-named method on another type still makes the name
  ambiguous.

### Changed

- **The vendored tree-sitter-swift grammar now ships its upstream MIT
  `LICENSE`** in `third_party/tree-sitter-swift`. No code change.
- **Shorter `neighborhood`, `affected`, `services` and ambiguity text, second
  pass** (all languages). On the mesh bench (`bench/harness/tasks.mesh.json`,
  tasks unchanged) Synapse's estimated tokens fall from 2,483 to 2,056 with
  the same 28 of 28 items found; grep still uses fewer, 1,903. What changed:
  - `neighborhood` drops the score column (`  d1 func:src/api/orders.ts#submitOrder L13 (in:consumes)`);
    hits stay best first, and `--explain` prints the scores again.
  - Only the seed and its direct (d1) neighbors get a snippet line. `--snippets`
    prints one for every hit. A snippet is also left out when the id already
    says it: route operations (`POST /api/orders`), methods whose id holds the
    parameter types (C#, Java, Kotlin), and declarations such as
    `public class Order…` that add no word to the id.
  - `affected` and `dependencies` write an owner once per edge group:
    `[references] IOrderRepository.Find L9, .All L10, .Save L11`.
  - `services`: a section whose route sites are all declared in one file
    names it once (`web calls=2 env=ORDERS_API_URL routes in src/Controllers/OrdersController.cs`),
    `(depth 1)` is no longer printed (deeper links show `depth=2`), and
    `--calls-from` sites drop the caller's own member prefix.
  - An ambiguous name lists each `repo://` candidate with its line only
    (`... #method:IOrderService.PlaceOrder(string,IList<OrderLine>) L10`); the
    kind and path were already in the ref.
  `--json` and MCP output are unchanged. Not changed: ranking, depth and
  max-nodes defaults. Where grep still wins on the mesh: questions answered
  by one file list (`grep -rlw IOrderService`), since Synapse also names the
  symbol, edge and line in each file, and tasks that run two Synapse queries
  for one answer.

- **Smaller `neighborhood`, `affected`, `dependencies` and `services` output**
  (all languages). On the mesh bench (`bench/harness/tasks.mesh.json`, tasks
  unchanged) Synapse's estimated tokens fall from 3,648 to 2,483 with the same
  28 of 28 items found; grep uses 1,903 on the same tasks. What changed:
  - `neighborhood` no longer walks through unresolved calls. A call to `len`,
    `append` or `fetch` is one `symbol:` node shared by every caller in the
    repo, so the walk used to list unrelated callers of `len` at depth 2. The
    seed's own unresolved calls are now named on one `external: len, append`
    line (`external` in `--json` and MCP); `--external` (MCP
    `include_external`) lists them as hits again.
  - `neighborhood` walks up to the seed's file but not back down, so the
    rest of a large file no longer fills the result. File, module and package
    hits whose file another hit already names are left out.
  - Text lines print the id once: `func:src/api/orders.ts#submitOrder L13 (in:consumes)`.
    The kind and path columns are gone (the id holds both), the seed's line
    number and snippet move to the `seed=` header, C# `[Attribute]` and
    `@decorator` lines are skipped so the snippet shows the signature, and
    `truncated=` is printed only when true.
  - `affected` and `dependencies` write each edge once per file and a
    workspace member once as a heading:
    `  src/Data/IOrderRepository.cs: [references] IOrderRepository.Find L9, IOrderRepository.All L10`.
  - `services` call sites drop member names the section heading already gives.
  - MCP tool results are compact JSON (no indentation).

  Scripts that parsed the text columns need updating; `--json` field names are
  unchanged. Not changed: ranking weights, depth and max-nodes defaults, and
  calls the resolver misses (those also land in `external:`).

- **Breaking: an ambiguous name returns a ranked list and exits 0.** Scripts
  that checked for exit code 1 should check `"ambiguous": true` in `--json`
  output instead. When a
  symbol matches more than one node, Synapse first prefers production code
  over test and mock code (so `POST /api/orders` picks the controller over an
  MSW handler). If it still cannot pick one, the CLI prints up to 10
  candidates, best first (definitions before files and modules, test and mock
  code last and flagged), each with the `repo://` URI to pass back, and exits
  0; `--json` prints `{"ambiguous": true, "candidates": [...]}`. MCP tools
  return the same list in the error text. Example: `query affected
  OrderSummary` in the mesh fixture lists the C# record, the TypeScript
  interface and the C# file module. The choice is still yours: two production
  definitions of one name are never picked silently.

- **HTTP route ties prefer matching parameters** (all languages with HTTP
  linking). When a call's path ties between routes on literal segments,
  the route whose parameters line up with the call's dynamic segments wins:
  `/api/orders/${id}` picks `/api/orders/{id}` over `/api/orders/summary`
  instead of being left unlinked as ambiguous.

- **Mocks and test servers no longer serve client calls** in a workspace
  (all languages). Routes in test, mock or fixture code (directories such as
  `test/`, `__mocks__/`, `mocks/`, `fixtures/`, .NET `*.Tests/` projects, and
  files such as `*.test.ts`, `*_test.go`, `*Tests.cs`) and Mock Service Worker
  handlers (`http.get(...)` or `rest.get(...)` imported from `msw`) are marked
  `test=1` and left out of HTTP binding. Before, `fetch('/api/orders')` in a web
  app bound to its own MSW handler, and a mobile client's call could bind to
  another client's mock instead of the real service. The route nodes are kept
  and stay queryable; `index --include-test-routes` restores the old binding
  (single-repo and workspace).
  The `http bind` log line reports `test_routes_skipped`. A real service that
  lives under a test-named path is now ignored unless that flag is set.

## v0.5.2

### Added

- **Swift calls through typed values resolve by type.** A call such as
  `store.save()` or `self.store.save()` now links to the method of the type
  `store` is declared with: a parameter, a local (`let cache = Cache()` or an
  annotated one), or a stored property of the enclosing type.
  - A protocol type links to the protocol's requirement, so
    `dependencies` lists what a function calls through its injected
    dependencies even when several types implement the method.
  - **Protocol requirements are now method nodes** (`requirement=true`).
    A bare name that a protocol and its one implementation share is now
    ambiguous in `query`; the error lists both `repo://` IDs.
- **Nested functions belong to the function that defines them** (Python,
  JavaScript, TypeScript, Swift):
  - `dependencies` on a function includes what its nested functions and
    returned closures call.
  - `affected` on a function lists the enclosing function of a nested caller
    as well as the nested function.
  - `path` steps from a function into a closure it builds (a `contains` step).

- **New page:** [docs/impact-queries.md](docs/impact-queries.md) describes the
  `affected`, `dependencies` and `path` queries.

### Changed

- **`query affected` and `query dependencies` list every symbol.** The text
  output used to stop at eight symbols per file with a `+N more` tail, which
  could hide part of the answer. Output for files with many symbols is longer.

### Fixed

- **Release binaries.** The darwin-arm64 build now runs on `macos-15`;
  GitHub no longer supports the `macos-14` runner, which stopped the release
  job. v0.5.1 was tagged but shipped no binaries; v0.5.2 is the same code
  with binaries.

## v0.5.0 — Public beta

### Added

- **HTTP route and client linking across workspace members**
  ([docs/http-linking.md](docs/http-linking.md)):
  - **Routes found in code become `operation` nodes** (`source=code`) at their
    full path, and their handler `implements` them.
    - Covers Express, Hono, FastAPI, Flask and Next.js.
    - Router prefixes and mounts are composed across files, including through
      package re-exports and same-file mount helpers.
  - **Client calls are recorded on their function:**
    - `fetch`, axios, got, ky, httpx and requests calls, and calls through
      wrapper functions, up to five levels deep.
    - Each call is read as base URL + path.
  - **Calls link to routes when a member's declared base-URL variable picks
    the target.**
    - The variable is declared in `synapse.yaml` as `http.base_env`, with an
      optional `http.gateway_prefix` that is stripped.
    - Otherwise a call links only when exactly one other member has a unique
      match. Those links are marked `INFERRED`.
    - Ambiguous matches are left unlinked.
  - **`synapse query services`** (`--consumers-of`, `--calls-from`, `--depth`,
    `--sites`) lists HTTP dependencies between members, with call sites.
  - **`affected` and `dependencies` cross API contracts:**
    - `affected` goes from a handler to its clients; `dependencies` goes from
      a client to the handler.
    - In workspace mode they open every member, use `--repo` only to place the
      seed, and print results as `repo:path`.
    - **Behavior change for workspace users:** `affected` / `dependencies`
      with `--workspace --repo X` used to open only member X and skip the
      overlay. They now walk every member, so existing OpenAPI, GraphQL and
      protobuf links in the overlay also show up in a `--repo` query.

- **Impact, dependency and path queries:**
  - `synapse query affected <symbol>` lists code that calls, references,
    inherits from or implements a symbol, grouped by file. Every type on the
    walk includes its members, also those declared in Swift extensions in other
    files, so callers of its methods count.
  - `synapse query dependencies <symbol>` lists what a symbol uses, grouped by
    file.
  - `synapse query path <from> <to>` returns the fewest-hop chain between two
    symbols. A type target is reached at any of its members, and the search
    never climbs from a member up to its owner type. A `contains` step from a
    type into its method counts as a hop.
  - MCP equivalents: `affected`, `dependencies`, `shortest_path`.
- **Swift type relationships:**
  - Conformance and inheritance clauses become `inherits` edges.
  - Types used in signatures, properties, generic arguments, casts and static
    member access (`Error.offline`, `Foo.shared`) become `references` edges.
  - Names resolve only to a unique repo type declaration, so `String` or
    `Codable` create no nodes.
  - Types now `contain` their methods, and code in type bodies (property
    initializers, SwiftUI `body`) is attributed to the type.
- **Bare type names in docs:** Markdown now links unquoted multi-word
  CamelCase names, including acronym-led ones (`NotificationService`,
  `URLSession`, `NOAAProvider`), when they name exactly one type declaration.
  Single words, all-caps words and Swift extensions are never linked.

### Fixed & Improved

- **JS/TS and Python type relationships:**
  - Class heritage (`extends`, `implements`, Python base classes) becomes
    `inherits` edges.
  - TS type annotations and capitalized names used in code (`new Store()`,
    `Athlete.findAll`, `isinstance(x, Foo)`, type hints) become `references`
    edges.
  - Names resolve within their language family (Swift; JS/TS; Python) to a
    unique type declaration only.
  - Classes now `contain` their methods, and class bodies are attributed to
    the class.
  - Python decorators (`@cached(...)`) are attributed to the function or class
    they decorate.
  - `.mts` and `.cts` files are parsed as TypeScript and take part in type
    edges and import resolution.
  - Known limitation: a type name declared by two classes in the same language
    family (two `User`s in one repo) stays unlinked, as in Swift. Resolving
    through the import path is a possible follow-up.
- **Calls in anonymous callbacks are kept:** in JS, TS and Python, calls outside
  any named function (Express route handlers, module-level code) are attributed
  to the file's module instead of being dropped.
- **File imports resolve into the graph:**
  - Relative JS/TS imports (including `./x.js` for `x.ts`, directory `index`
    files and `export … from` re-exports) become module → module `imports`
    edges.
  - So do Python relative and repo-local imports, including nested and `src/`
    layouts.
  - `affected` and `dependencies` follow these edges, and a `file:` seed covers
    everything the file declares. A file reached through an import at
    `--depth` 2 or more counts only its imports and top-level code, so deep
    queries stay bounded.
- **Faster git co-change walk:** commits are diffed by tree entries instead of
  line stats, so commits touching thousands of files no longer cost seconds
  each. On two benchmark repos indexing went from 17.4s to 4.5s and from 13.1s
  to 2.7s.

- **Swift extensions don't make a type name ambiguous:** Name lookups prefer
  a type's single declaration over its Swift extensions and over the module
  named after its file (`Foo.swift`).
- **Swift cross-file call resolution:** Calls now link across files in a Swift
  module. Type-qualified calls (`Type.method`, `Type.shared.method`,
  `self.method`) resolve by receiver type in every language. Swift calls whose
  name is unique among the repo's Swift declarations resolve as `INFERRED`,
  and bare `Type(...)` initializers link to the type. Qualifiers rooted at an
  unknown capitalized name are treated as external types and stay unresolved.
  Swift `extension` declarations are marked (`props.extension`) and never
  count as the type's definition.
- **Bare calls in methods respect language semantics:** A bare call inside a
  method prefers the caller's own type only in languages with implicit `self`
  (Swift, Kotlin, Java, C#, C++, Ruby). In Go, Python, JavaScript, TypeScript
  and PHP, `validate()` now links to the function `validate`, not a same-named
  method on the caller's type.
- **Co-change ignores merge commits:** `git.Walk` skips commits with more than
  one parent. Merges replayed changes already counted on the merged branch, which
  inflated `co_committed` support (about 2× on branch-heavy histories).
- **Swift `defer` is not a call:** `defer { ... }` no longer creates a
  `symbol:defer` call target. Calls inside the block are still recorded.
- **`// MARK:` is not a doc comment:** Section markers no longer become
  `props.doc`, and comments above a marker are not attached to the declaration
  below it.

## v0.4.1 — P2 Stabilization & Quality

### Fixed & Improved

- **Ignore `third_party/` and respect `.gitignore` (SYN-121):** `synapse index`,
  Markdown doc indexing, and contract discovery now respect root and nested
  `.gitignore` files (including `!` negation, with git's rule that files under an
  excluded directory cannot be re-included) and skip `third_party/` by default
  via shared `parse.WalkFiles`.
- **Consistent relative file node names (SYN-122):** Normalized AST `file` node
  `Name` to the relative file basename rather than leaking host-absolute OS
  paths during indexing.
- **Indexing, storage & git walk bounds (SYN-123):** Pre-grouped symbol lookup in
  `docs.Link`; batched Badger `ReplaceFileGraph` and `DeleteFileGraph` with
  automatic `ErrTxnTooBig` transaction splitting; `bind.Bind` short-circuits
  when no contract operations or endpoints exist; `git.Walk` handles empty/unborn
  repositories cleanly, skips bulk commits exceeding `MaxFilesPerCommit`
  (default 100) without consuming `MaxCommits`, bounds total scanned commits via
  `MaxScanCommits` (default 2000), and stops early when reaching `Since`.
- **Neighborhood ranking, store layout & inline doc comments (SYN-124):** Lowered
  `contains` weight (`0.65`) so 1-hop semantic edges (`calls`, `implements`,
  `documents`, `imports`) outrank 2-hop `contains` siblings; widened the
  log-scaled edge `weight` / `count` / `support` multiplier (`[0.80, 1.40]`);
  unified repo-aware single-repo vs. workspace shard resolution across
  `graph export`, `graph import`, `query`, `otel ingest`, and `mcp`; extended
  inline doc comment extraction (`props.doc`) to Python, Swift, Java, Kotlin,
  Ruby, PHP, C, C++, and C#.

## v0.4.0 — Phase 3: Advanced Semantic Extraction (SYN-3)

### Added

- **Git co-change (SYN-14):** `internal/git` walks history via go-git, aggregates
  weighted `co_committed` edges (provenance `HISTORICAL`), and recomputes after
  every `synapse index` into the member shard.
- **OpenTelemetry ingest (SYN-19):** `synapse otel ingest <trace.json>` upserts
  `observed_calls` edges (provenance `OBSERVED`). See [docs/otel.md](docs/otel.md).
- **Documentation tying (SYN-20):** Markdown/ADR files are indexed as `doc` /
  `heading` nodes; `docs.Link` creates `documents` edges. Godoc/TSDoc attach as
  `props.doc` during AST extraction (SYN-84).
- **Rank fusion (SYN-18):** Configurable family weights (`static` / `git` /
  `runtime` / `doc`) and `--explain` / MCP `explain` score breakdowns.
- **Semantic MCP tools (SYN-91):** `co_changes`, `hot_paths`, `docs_for_symbol`
  serve compact cited-URI output to IDE chat for PR review and incident triage.
- **Semantic CLI commands (SYN-90):** `synapse query co-changes|hot-paths|docs`
  mirror MCP tool outputs for offline usage.
- **Reviewer workflow docs (SYN-92):**
  [docs/reviewer-workflows.md](docs/reviewer-workflows.md) — step-by-step
  workflows for blast-radius review, runtime tracing, and doc lookup.
- **End-to-end demo (SYN-93):** `scripts/phase3-demo.sh` indexes a sample tree,
  ingests a trace, and runs all three semantic queries.
- **Ranking benchmarks (SYN-89):** `internal/rank/bench_test.go` compares Phase-1
  static baseline (~118 µs) against fused semantic ranking (~373 µs) and explain
  (~402 µs). Reference results in [docs/benchmarks.md](docs/benchmarks.md).

### Notes

- Phase 3 edges are never stored in the contract overlay (`bind.Bind` clears it).
- Re-run `synapse otel ingest` after re-indexing so runtime edges target fresh nodes.
- Language Priority 3 from SYN-95 remains deferred (see [docs/tree-sitter.md](docs/tree-sitter.md)).
