# Impact queries: affected, dependencies, path

Three queries answer "what uses this", "what does this use" and "how does A
reach B". They walk `calls`, `triggers`, `references`, `inherits` and `implements` edges,
and group results by file. A symbol reached over a `triggers` edge names the
message it carries: `event` in JSON and MCP, in brackets in the text output
(`OrderPaymentSucceededIntegrationEventHandler.Handle L8 (SetPaidOrderStatusCommand)`).

```bash
synapse query affected Store --root .            # what uses Store
synapse query dependencies Indexer --root .      # what Indexer uses
synapse query path Run resolveCalls --root .     # how Run reaches resolveCalls
```

The MCP tools `affected`, `dependencies` and `shortest_path` return the same
results ([mcp.md](mcp.md)); `shortest_path` is listed only with
`synapse mcp --all-tools`. In a workspace, the walk crosses repos
([workspace.md](workspace.md), [http-linking.md](http-linking.md)).

## Entry points only

```bash
synapse query affected X --entry-points --root .
```

`synapse query affected X --entry-points` (MCP: `entry_points: true`) lists only
where the chains of callers start: handlers of routes and other API operations,
and functions nothing in the index calls. It follows chains to their end and
leaves test files out. A function that top-level code or a class body only hands
over, such as a Django view in `urls.py`, is where the chain starts; asked about
that function itself, the module or class is listed. A handler whose route Synapse cannot tell is listed
without one. On the command line, `--depth` stops earlier and a note says so.

## What a seed stands for

| Seed | Covers |
|------|--------|
| A function or method | Itself, plus the functions and closures defined inside it |
| A declaration in one file: `app/orders/service.py:get`, also with `#` or `::`, the end of the path, or an absolute path | That file's `get`. A dotted module path (`app.orders.service.get`) is not matched |
| A type | Itself and its members, including members declared in Swift extensions in other files. C# and Java methods count as members of the type their ID names (`IStore.Find` belongs to `IStore`), in the type's own file and, for a C# `partial` type, in the files of its other parts in the same namespace; a nested type's methods belong to the nested type only |
| A file: its repo-relative path (`app/recs/ranker.py`), `file:path` or a basename | Everything the file declares |
| A route: `/api/orders`, `POST /api/orders/{id}`, or a full URL | The code route that serves it |
| A string constant, by name (`ORDERS_TOPIC`) or by value (`"orders.created"`) | The constant and the code that uses it |

A seed is matched in this order: a `repo://` URI or node ID, then a name, then
a repo-relative file path, then a member named by its type, then a name
qualified by its namespace or package, then a route, then a constant's value. A
qualified seed
(`Identity.Tenants.ITenantStore`, `Tenants.ITenantStore.Find`) matches a
declaration whose file declares that namespace or one ending in it (C#, Java,
Kotlin, Go, PHP). A member
seed is written `Type.Method`, `Type::method` or, in Go, `(*T).Method`
(`ITenantStore.Find`, `Indexer.resolveTypeEdges`); `Inner.run` finds
`Outer.Inner.run` when nothing matches exactly, and overloads are listed as
candidates. Routes match by path with parameters by
position (`{id}`, `:id`, `<id>`, `[id]`), a case-insensitive method, and no
trailing slash; a path without a method matches every method on it.

When a name matches several nodes, the first of these that applies is used:

1. A declaration (type, function, method, constant, route) in production code.
2. An external C# type that the code references: one from a package, or one
   whose file is commented out. A type the repository declares wins over it,
   also in test code.
3. A production module, named after its file (`ranker` for
   `app/recs/ranker.py`).
4. Test and mock code.

A module with no code in it (a file that is commented out or did not parse) is
not used when a declaration or an external type has the name.

A file path is relative to the indexed folder, or to the member's folder in a
workspace. Absolute paths and paths that start with the member's folder are not
matched.

If more than one node is left, production code wins over test and mock code (a
controller route over an MSW handler) if that leaves one. Otherwise
the query prints up to 10 candidates, best first (definitions before files
and modules, test and mock code last and flagged), each with the `repo://` ID
to pass back, and exits 0. With `--json` it prints
`{"ambiguous": true, "candidates": [...]}`. `--pick N` on `affected`,
`dependencies` and `neighborhood` answers for candidate N of that list; `path`
has no `--pick`. The order can change after a re-index, so check the `seed=`
line.

A `repo://` URI or node ID may leave out the parameter list:
`repo://api/src/IStore.cs#method:IStore.Find` finds `IStore.Find(string)`, and
overloads are listed as candidates.

When a seed matches nothing, the error lists declarations with the same name
in another case, or named by the last part of a qualified seed
(`Wrong.ITenantStore` suggests every `ITenantStore`). A URI that matches
nothing lists the same `Type.Member` elsewhere, else declarations of that name.
In `path`, the error starts with `<from>:` or `<to>:`.

### String constants

A constant bound to a string literal is a `constant` node: a Go `const`, a
Python module-level `UPPER_CASE = "..."`, a JS/TS `const` at the top of a file
(or `export const`), a C# `const string` or `static readonly string` field, a
Java `static final String` field or interface field, or a Kotlin `const val`
(or `val` at file level or in an `object` or companion object). Code that uses
it gets a `references` edge, so `affected ORDERS_TOPIC` lists the files that
use the topic.

- Go: a bare name links to the one constant of that name in the same package,
  and `pkg.Name` to the one in the imported directory whose name or declared
  package is `pkg`. Names a function declares itself (parameters, locals,
  `range` variables) and struct-literal keys are not uses.
- Python and JS/TS: only `UPPER_CASE` names are linked as uses, to the one
  constant of that name in the language.
- C#, Java and Kotlin: `Topics.OrderCreated` links to the one constant of that
  name declared by a type named `Topics` (a Kotlin companion constant is
  reached through its outer class, `Order.KIND`). A bare name links only to a
  constant of the user's own type, one brought in by `using static`,
  `import static` or a Kotlin import, or (Kotlin) one in the same file or a
  top-level one in the same folder. Locals, parameters, lambda, loop and catch
  variables are never constants, and a name a method declares itself is not a
  use. Java and Kotlin share one namespace.
- Not linked in C#, Java and Kotlin: names that start with a lower-case
  letter; bare uses from a nested or derived type, or through Java interface
  inheritance; a constant whose type name and constant name are both declared
  twice.
- Not indexed: constants in Swift, Ruby, PHP and C/C++; non-string constants
  (numbers, `iota`); interpolated strings, concatenations and Java text
  blocks; string literals that are not bound to a constant.

## Nested functions and closures

A function defined inside another belongs to the function that defines it
(Python, JavaScript, TypeScript, Swift).

```python
def make_node():
    def node(state):
        return run(state)
    return node
```

- `dependencies make_node` lists `run`: what the nested function calls is part
  of what `make_node` does.
- `affected run` lists both `node` and `make_node`.
- `path build run` steps from `make_node` into `node` with a `contains` step,
  so a chain through a returned closure is found.

A local helper that the outer function calls is still listed by name in
`dependencies`.

## Swift calls through typed values

A call through a value goes to the method of the type the value is declared
with:

```swift
static func run(store: (any StoreProtocol)? = nil) {
    let cache = Cache()
    store?.save(1)     // StoreProtocol.save
    cache.warm()       // Cache.warm
}
```

- **Where the type comes from:** a parameter's type, a local's annotation or
  its initializer (`let cache = Cache()`), or a stored property of the enclosing
  type (`store.save()` and `self.store.save()`).
- **What is seen through:** optionals, `any`, `some` and parentheses, so
  `(any StoreProtocol)?` is `StoreProtocol`.
- **Protocol types link to the requirement.** A protocol's method
  declarations are method nodes marked `requirement=true`. A call through a
  protocol-typed value links to the requirement, even when several types
  implement it. If exactly one implementation of that name exists, the call
  links to it as well.
- **When nothing is linked:** the name has two different declared types in the
  same function, the type is an array, dictionary, closure or tuple, or the
  type does not declare exactly one method of that name.

Because requirements are nodes, a bare name that a protocol and its
implementations share is ambiguous as a seed. Use the `repo://` ID from the
error.

## C# types from other members and packages

In a workspace, a C# declaration that uses a type its own member does not
declare links to that type in another member when exactly one other member
declares it in a namespace the file can see: a `using` in the file, a
`global using` in the member, or the file's own or an enclosing namespace.
A call through a field, property or parameter of that type (`_store.Find(id)`
with `ITenantStore _store`) links to the type's method, and for an interface,
abstract or virtual method also to the implementations in that member, and for
an interface to those in any other member (`calls_impl`). A static call
`Access.For(id)` links to the method when the type is in another member and the
file can see its namespace. Not linked: `using static`, and a name with its
outer type or namespace (`Core.Access.For(id)`). A call on a new object
(`new Update(id).Adjust(2)`) links like a call through a variable of that type;
the next call in the chain (`.Save()`) is not linked. A local typed by `var` from a call
(`var order = await _orders.GetAsync(id)`) takes the declared return type of
the called method (`T`, or `Task<T>` and `ValueTask<T>` when awaited), also
when the method or its return type is in another member;
`order.SetPaidStatus()` then links like a call through a field.
A local from a generic lookup takes the type argument:
`var c = _ctx.Get<IItems>()` when `Get<T>` returns `T`, and
`GetRequiredService<T>`, `GetService<T>`, the keyed variants and `Resolve<T>`
from a library.

A method the type inherits counts too. With `IOrderRepository :
IRepository<Order, Guid>` and `IRepository` declared in another member,
`_orders.GetByIdAsync(id)` links to `IRepository.GetByIdAsync`. The nearest
type with a method that takes the call's number of arguments is used. A bare
call to a method of a base class in another member links the same way.

## C# overloads and generic calls

A C# call picks among overloads of one method on one type in this order:

1. Type arguments. `Get<int>(url)` calls only a method with one type
   parameter. `Get(url)` with none does not call a generic method whose type
   parameter appears in no parameter (`T Get<T>(string url)`), since C# cannot
   infer it. The callee name never keeps its type arguments.
2. Argument count, counting optional and `params` parameters.
3. Argument types: literals, `new T()`, casts, and the declared type of a
   parameter, field, property or local, including built-in types
   (`string id`, and `var id = Lookup()` when `Lookup` returns `string`).
   The overload with the most exact matches wins.

Overloads are told apart by argument types when Synapse knows them: locals,
parameters, properties, lambda parameters and sequences. When the types do not
decide, the call links to every overload that could fit.

When two or more overloads still fit equally (an argument of unknown type,
`null`, or a call that leaves out optional parameters both overloads have),
the call links to each of them, and `affected` and `path` show those edges as
`calls_tied_overload`: the overload is not resolved. In v0.6.2 and earlier such a
call linked to none. `this.M()` resolves like `M()`, including a method
declared on a base type in another directory.

A method passed as an argument (`Execute(_client.FindAsync, id)`,
`items.Select(ToDto)`) links to that method when the receiver's type is known
and declares it, or a base type does. A property or field in the same position
links nothing. With overloads, each is linked as `calls_tied_overload`. Not
linked yet: method groups outside an argument list (`Changed += OnChanged`),
inside `? :` or `??`, through a longer chain (`a.B.Find`), a type's own method
in its field initializer, on `base`, and static methods of a type in another
member.

Not handled yet: named arguments (read as unknown), and generic type inference
from argument types beyond "appears in a parameter".

When several types share a name, the order of C# name lookup picks one:
the file's own namespace, then the `using` directives written inside that
namespace (after `namespace X;` or in its block), then each enclosing
namespace, then the global namespace, then the `using` directives at the top
of the file together with the project's `global using` directives. At each
using level an alias (`using Order = Ns.Order;`) beats a using of the
namespace. This holds inside one repository and across members: in
dotnet/eShop, a handler with `using eShop.Ordering.Domain.AggregatesModel.OrderAggregate;`
links to the domain `Order`, not to the `Order` read model its own member
declares and sees only through a global using. Two types at the same rank
stay unlinked. Type names that are qualified in code (`Domain.Order`) and
nested namespaces (`namespace A { namespace B { } }`, where only the inner
name is recorded) are not used to pick yet; calls through a variable of a
same-named type still bind by name alone.

A C# type that no indexed file declares, such as an interface from a NuGet
package, gets one external node, `type:external#IPeopleClient`, with no file.
`affected IPeopleClient` then lists the files that inject, register or
implement it. In a workspace, the first member that uses the name keeps the
node and the others link to it. When a declared type and an external node
share a name, the declared type is the seed.

Limits:

- A fixed list of common .NET and ASP.NET Core names (`Task`, `List`,
  `ILogger`, `HttpClient`, ...), predefined types and type parameters get no
  external node.
- Fully qualified uses (`Identity.Tenants.ITenantStore`) are not followed
  across members. A `using` alias with another name
  (`using IStore = Identity.Tenants.ITenantStore;`) is read as the type it
  names in that file, also across members, and only that type: another
  `ITenantStore` the file can see is not used for it. A `global using` alias
  declared in another file is not applied yet.
- A name declared in two visible members, or in two files (partial types),
  stays unlinked.
- Methods of an external type (`_people.ListAsync`) are not nodes.
- Calls through an interface reach implementations in any member, up to 16.
  Overrides of a base class's method in another member are not reached.
- Accessibility is not recorded on C# types: an `internal` or `private` type
  links across members too when its name is unique and its namespace visible.
  Members are separate compilations, so those edges are wrong.
- A file that declares two namespaces makes every type in it visible to a
  `using` of either namespace.
- A `global using` applies to every file in the member; two projects in one
  member share it.
- A type of the same simple name declared anywhere in the caller's own member
  blocks the cross-member link, even from a file that cannot see that local
  type.

When a name only matches a file's module (`ITenantStore` matching
`ITenantStore.cs`) and nothing is affected because no declaration of that name
was parsed in the file, the answer adds a `note:` line (`note` in JSON). The
usual cause is an `index parse failed` line for that file.

## C# interface methods and extension methods

A method links to the interface method it implements (`implements`), in one
repository and across workspace members. `affected IOrderStore.Save` lists
`OrderStore.Save`; `dependencies OrderStore.Save` names the interface method.
The parameter types tell overloads apart, and a type parameter (`T`) matches
any type. An interface method implemented by a base class links to the base
class's method, and an override of it links too. A query for a type lists the
types that implement it, not each of their methods again. Properties and events
are not linked.

`order.Label()` links to the extension method `Label(this Order order)` when
the file can see its namespace, the arguments fit and the receiver can be an
`Order`. When the receiver's type is not known (`Load().Label()`), it links
only if one class offers the method, no type in the indexed code has a method
of that name, and the name is not a common string, collection or LINQ method.
When several workspace members declare the same extension method, the caller's
own member's is taken; without one there, none is linked.

Not linked: C# 14 `extension` blocks, and extension methods in a namespace that
only the SDK's implicit usings import.

## Events (Inngest)

Code that sends an event is linked to the functions that run on it by a
`triggers` edge, so `path` from a route handler finds the background function
it starts, and `affected` on that function lists its senders (JavaScript,
TypeScript).

```ts
// route.ts
export async function POST(req: Request) {
  await inngest.send({ name: "campaign/publish-post", data });   // send
}

// approve.ts
await insertOutboxEvent({ eventName: "campaign/publish-post", payload, tx }); // outbox

// functions.ts
export const publishPostFn = inngest.createFunction(
  { id: "publish-post", triggers: [{ event: "campaign/publish-post" }] },
  async ({ step }) => { … },
);
```

```text
path func:src/app/api/approve/route.ts#POST -> func:src/inngest/functions.ts#publishPostFn (2 hops, edge type per step)
  start      POST src/app/api/approve/route.ts:4
  calls      decideApproval src/lib/approve.ts:3
  triggers   publishPostFn src/inngest/functions.ts:3
```

- **Senders:** `<client>.send(payload)` where the receiver's name contains
  `inngest` (`inngest.send`, `this.inngestClient.send`); `step.sendEvent(id,
  payload)`; and any call whose name mentions `outbox`
  (`insertOutboxEvent(...)`, `outbox.insert(...)`) with an `eventName` property.
  The edge starts at the function the call is in.
- **Payloads:** an object, an array of objects, or the object a callback
  returns (`ids.map((id) => ({ name: "x/y", data }))`). Only top-level `name`
  keys count, so `data: { name }` is not an event, and neither is an object a
  callback builds without returning it.
- **Receivers:** `createFunction({ triggers: [{ event }] }, handler)`,
  `createFunction({ trigger: { event } }, handler)` and the v2 form
  `createFunction(config, { event }, handler)`. Cron triggers have no sender.
- **Names must be static:** a string literal, a template without substitutions,
  or a `const` bound to one in an enclosing block or at the top of the file
  (`const name = "x/y" as const`, then `{ name }` or `{ name: name }`), with
  `as const` looked through. `let` and `var` are not followed. A name built
  at runtime (`` `campaign/${kind}` ``) or passed in from elsewhere
  (`inngest.send(decision.events)`) is not linked; the code that builds the
  event with a static name is, when it is in a function.
- A function that sends its own trigger event (a requeue) has no edge to
  itself. Edge props: `event` (the event names), `via` (`send`, `step`,
  `outbox`), provenance `INFERRED`.

## Messages (MediatR, C#)

C# (MediatR): `Send`/`Publish` link to the `Handle` method of the
`IRequestHandler`/`INotificationHandler` for the message type, through
generic wrapper handlers such as `IdentifiedCommand<T, R>`.

- **Kind:** `Send` and `CreateStream` reach request handlers
  (`IRequestHandler`, `IStreamRequestHandler`), preferring those in the
  sender's own workspace member; `Publish` reaches every notification handler
  (`INotificationHandler`). A `Send` never reaches a notification handler.
- **Message type:** known at the call only: `new T(...)`, a parameter or local
  with a declared type, or `var x = new T(...)`. In a generic base handler with
  `where T : IRequest<R>`, an argument of unknown type is taken to be `T`, and
  each class deriving from it (`CreateOrderIdentifiedCommandHandler :
  IdentifiedCommandHandler<CreateOrderCommand, bool>`) is the target of the
  wrapped send and sends `CreateOrderCommand` on.
- Edge props: `event` (the message type), `via` (`send`, `publish`,
  `send:inherited`), `match=cs_message`, provenance `INFERRED`.

## Event bus (C#)

C#: a class that handles event `E` gets a `triggers` edge from code that
constructs an `E`, in any workspace member. A class handles `E` when it
implements `IIntegrationEventHandler<E>` (eShop), `INotificationHandler<E>`,
MassTransit `IConsumer<E>` or NServiceBus/Rebus `IHandleMessages<E>`, or when
it is registered with `AddSubscription<E, H>()` / `Subscribe<E, H>()`.

- **Target:** the handler's `Handle` method, `Consume` for `IConsumer<E>`, or
  the class when it has neither.
- **Why construction:** eShop-style code publishes through wrappers
  (`AddAndSaveEventAsync(evt)`), so building the event counts as publishing
  it. A `new E(...)` passed straight to `Send`/`Publish` is that send only.
  Constructing a request (`IRequest`) never links; only sending it does.
- **Across members:** each handler in another member also gets a
  `references` edge to the sender's copy of the event type, so `affected E
  --repo <sender>` lists the remote handlers.
- **Limits:** events are matched by class name, not by topic or routing key,
  so two unrelated events with the same class name link to each other's
  handlers. A test that builds an event links to its handlers like production
  code does. An event built by a factory method is not linked.
- Edge props: `event`, `via=new`, `match=cs_message`, provenance `INFERRED`.

## gRPC (C#)

C#: a call on a generated gRPC client (`Basket.BasketClient` held in a
field, property, parameter or local with a declared type, also through a
`using` alias) gets a `calls` edge to the `override` of that RPC in the class
deriving `Basket.BasketBase`, in any workspace member. A link needs a
`.proto` in the workspace that declares the service and RPC.

- Edge props: `match=grpc`, `rpc=Basket.DeleteBasket`.
- **Limits:** services are matched by name without the proto package;
  `var c = new Basket.BasketClient(channel)` is not tracked; a `global using`
  alias in another file is not seen; a `partial` server whose `: BasketBase`
  and `override` are in different files does not link; streaming RPCs link
  like unary ones.

## Output

```text
seed=func:shop/pricing.py#round_money files=4 symbols=4
  shop/pricing.py: [calls] line_total L17 at L19
  shop/receipt.py: [calls] format_receipt L6 at L10
  shop/tax.py: [calls] tax_for L8 at L9
  tests/test_pricing.py: [calls] test_round_money L6 at L7
```

- In `affected`, `line_total L17 at L19` is declared on line 17, and line 19 is
  the first line in it that names the symbol it uses. `at` is left out when
  both are the same line, when the use is not written by name, for calls across
  HTTP, and when the file cannot be read (pass `--root` when you query from
  outside the repo). `dependencies` prints declaration lines only.
- One line per file. Every symbol is listed with its line, grouped under the
  edge it was reached by (`[references] A L3, B L5; [calls] C L9`); nothing
  is cut to "+N more". In a workspace, each member's files follow a
  `member:` heading line.
- `--limit` caps the number of files (default 100); `truncated=true` on the
  header line means the cap was hit.
- `--depth` follows more hops (default 1). A file reached through an import at
  depth 2 or more counts only its imports and top-level code.
- `--json` gives the same data with node IDs and depths, and the use as `at`
  (line), `code` (its text) and, for `dependencies`, `in` (the caller, when it
  is not the seed).
- `calls_tied_overload`: a C# call fits this overload and at least one other
  of the same method equally well; it is linked to each (see "C# overloads
  and generic calls").
- `calls_method_group`: the C# method or Python function is passed as an
  argument, not called by name; whether it runs depends on the code that receives it.
- `calls_impl`: a C# call through an interface or base type reaches this
  override or implementation. Not linked when the type has more than 16
  implementations, or from production code to test doubles. Not linked to a
  member declared with `new`, to members below it, or below a method that is
  not `virtual`, `abstract` or `override`.

`path` prints one step per line with the edge type. Hops count every edge on
the chain, including `contains` steps from a type into a method or from a
function into a nested function, so "3 hops" is not always three calls. When
there is no path, the error says whether the other direction has one.

## Limits

- **No general type inference.** Outside Swift's declared types, a call through
  a variable links only when the name is unique or the qualifier names the
  type. Chained receivers (`a.b.c()`) are not typed.
  Java calls through a field, parameter or local link to the method of its
  declared type and its implementations; chained receivers, Kotlin callers and
  types in another workspace member do not.
- **Callers through a protocol are not folded into an implementation.**
  `affected DiskStore.save` does not list a caller that only reaches
  `StoreProtocol.save`. Query the requirement for those.
- **Nested functions with the same name in one file share a node,** so two
  outer functions that each define `inner` both contain it.
- **Events link by name within one repo.** A sender in one workspace member
  does not reach a function in another.
- **Type edges** (`references`, `inherits`) exist for Swift, JavaScript,
  TypeScript, Python, C#, Java and Kotlin, plus `references` for Go (same
  directory or an imported repo directory; not a method's receiver type, dot
  imports or type aliases). In Java and Kotlin a name links only to a type in
  scope (same file, import, same package, wildcard import); Kotlin import
  aliases, nested types inherited from a supertype, annotations and types in
  another workspace member are not linked. In Python a name links to the
  class the file declares or imports; a class imported from a library is not
  linked, and a name the imports don't settle links only when the repo has one
  class of that name.
- In Python, a call on an imported module (`ranker.score()`) links to that
  module's function. A function passed as an argument (`add_task(send, id)`,
  `Thread(target=mail.send)`) links as `calls_method_group` when the file
  declares or imports it, or when it is a method of the caller's own class
  (`self.run`). Functions kept in a list or dict, methods passed on an object
  (`service.run`), modules chosen at run time (`os.path`) and modules in
  another workspace member are not linked. The link does not say which call
  took the function: `Depends(get_user)` and `add_task(send)` look the same, so
  a question that leaves out dependencies needs a look at the code.
- In Python, a name set once at the top of a file
  (`register = registry.register`) links to the function or method it was set
  to. Names set inside an `if` or `try`, or to a function's result, are not
  linked.
- In Python, a plain call (`score()`) links to the function the file declares
  or imports under that name, never to a function the file does not import. It
  links to a method only from the body of its own class. A called pytest
  fixture is not linked to its definition.
