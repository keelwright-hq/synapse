# fixture-iam

A synthetic C#-first workspace for the benchmark harness, shaped like the
questions in two v0.6.2 agent runs on a multi-service workspace. All names and
code are invented; nothing comes from the testers' repos.

- `catalog`: a C# ASP.NET Core API. `ItemsController` serves
  `/api/v1/tenants/{tenant}/items` (list, `{id}`, `count`) and calls
  `IItemRepository`; `UsersController` serves `/api/v1/users` with its sessions
  and invites, and
  `ShipmentsController` serves `/api/v1/tenants/{tenant}/shipments`.
- `clients`: a C# client library. `DirectClient` builds the items path from a
  same-file constant, from `Routes.ItemsBase` in another file, and from a path
  with no leading `/`. `ItemsClient` implements `IItemsClient`.
  `ShipmentsClient` passes URLs returned by `ShipmentPaths`, whose methods
  call each other.
- `gateway`: a C# BFF. `ApiHttp` has a generic and a plain `GetJsonAsync`
  overload and two `PostJsonAsync` overloads that differ after optional
  parameters. `CatalogGateway` calls them with
  `$"{_baseUrl}{Paths.TenantPrefix}{tenant}/items/count"`-style URLs, where
  `Paths` is in another file. `VerbHttp` passes the HTTP verb to a private
  helper as an argument, or picks it at run time; `SessionGateway` calls it,
  three times for a path that no route serves. It serves `/api/v1/admin/users`.
- `admin-ui`: a plain JS UI that calls the gateway's `/api/v1/admin/users`
  with paths that have no leading `/`, and loads a page-relative HTML template.
- `worker`: C# code that uses `IItemsClient` through
  `GetRequiredService<IItemsClient>()` locals and through
  `using Items = Brightwater.Clients.IItemsClient;`.
- `reports`: a Python `httpx.Client(base_url=...)` that calls relative paths.
  `reports/store.py` declares `ReportStore`, used through an import, an alias
  and `mocker.patch.object`; `tests/fakes/store.py` declares a fake of the
  same name.
- `orders`: a C# API at `/api/v1/tenants/{tenant}/orders` that ships its own
  client library (`client/OrdersClient.cs`).
- `billing`: C# code that calls the orders API only through `IOrdersClient`.

No member declares `base_env`, so every client call can only be linked by path
inference.
