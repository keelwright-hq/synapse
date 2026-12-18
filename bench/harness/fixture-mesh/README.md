# Mesh fixture

A synthetic service mesh for the benchmark harness: `orders-api` is an
ASP.NET Core service in C#; `web` and `mobile` are TypeScript clients that
call it over HTTP. `web` has MSW mock handlers and `mobile` has an Express
mock server in `test/`, the shapes that confuse HTTP linking.
