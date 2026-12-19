# Mesh retest fixture

A synthetic workspace for the benchmark harness, shaped like the questions an
outside tester asked about v0.6.0. No code here comes from the tester's repos.

- `suggest-svc`: a Ruby service in the Padrino style (`get :name, map: '/x'`),
  mounted at `/api` in `config/apps.rb`. It serves
  `GET /api/v1/widgets/suggest` and `GET /api/v1/widgets/:id`.
- `service-b`: a Python service whose clients call suggest-svc with an
  f-string, a module constant and `+` concatenation, all from a base read from
  `SUGGEST_SERVICE_URL`. It also has a generic `/api/v1/{type}/{id}` helper, a
  root-relative widget-content call, and `mock_server.py`, a FastAPI mock of
  suggest-svc that is not under a test directory.
- `identity`: a C# service that declares `ITenantStore` and implements it.
- `edge`: a C# service that injects `ITenantStore` from `identity` and uses
  `IPeopleClient`, which comes from a NuGet package and is declared nowhere in
  the workspace.
- `people`: a C# service with an ASP.NET controller. `edge` reaches it only
  through the `IPeopleClient` package, so `synapse.yaml` lists
  `http.clients: [IPeopleClient, AddPeopleClient]` on `people`.
