package parse

import "github.com/keelwright-hq/synapse/internal/graph"

// Node kinds emitted by extractors and contract parsers.
const (
	KindFile      = "file"
	KindPackage   = "package"
	KindModule    = "module"
	KindFunction  = "function"
	KindMethod    = "method"
	KindType      = "type"
	KindImport    = "import"
	KindSymbol    = "symbol"
	KindOperation = "operation"
	KindSchema    = "schema"
	KindField     = "field"
	KindService   = "service"
	KindDoc       = "doc"     // Markdown / ADR document node (Phase 3)
	KindHeading   = "heading" // Doc section heading (Phase 3)
	// KindConstant is a constant bound to a string literal: top-level in Go,
	// Python and JS/TS; a type member in C# and Java; top-level or an object
	// member in Kotlin (Go const, Python module-level UPPER_CASE, JS/TS
	// top-level const, C# const or static readonly, Java static final or
	// interface field, Kotlin const val or object/top-level val).
	KindConstant = "constant"
)

// Edge types emitted by extractors and contract binders.
const (
	EdgeContains   graph.EdgeType = "contains"
	EdgeImports    graph.EdgeType = "imports"
	EdgeCalls      graph.EdgeType = "calls"
	EdgeImplements graph.EdgeType = "implements"
	EdgeConsumes   graph.EdgeType = "consumes"
	// Phase 3 semantic edge families (SYN-3).
	EdgeCoCommitted   graph.EdgeType = "co_committed"   // git history co-change (HISTORICAL)
	EdgeObservedCalls graph.EdgeType = "observed_calls" // OpenTelemetry runtime calls (OBSERVED)
	EdgeDocuments     graph.EdgeType = "documents"      // doc → symbol / path reference
	// Type relationships resolved at index time (Swift today).
	EdgeInherits   graph.EdgeType = "inherits"   // type → supertype or conformed protocol
	EdgeReferences graph.EdgeType = "references" // declaration → type or constant it uses in a signature or body
	// EdgeTriggers links code that sends an event to a function that runs on
	// it (Inngest today), resolved at index time by event name.
	EdgeTriggers graph.EdgeType = "triggers"
)

// Edge property keys and provenance values for Phase 3 edges.
const (
	PropProvenance = "provenance"
	PropWeight     = "weight"
	PropSupport    = "support"
	PropCount      = "count"
	PropLastSeen   = "last_seen"
	PropDoc        = "doc" // godoc / TSDoc / JSDoc text on a symbol node
	// PropExtension marks a type node that only extends a type declared
	// elsewhere (Swift `extension Foo`), so it is not that type's definition.
	PropExtension = "extension"
	// PropTypeRefs and PropSupertypes hold comma-separated type names a
	// declaration uses or inherits from; the index resolves them to type nodes.
	PropTypeRefs   = "type_refs"
	PropSupertypes = "supertypes"
	// PropPyImports holds the names a Python file imports, on its module
	// node, as comma-separated local=module:name entries: `from a.b import C
	// as D` is D=a.b:C, `import a.b as m` is m=a.b:, `import a.b` is a=a:,
	// `from a import *` is *=a:*.
	PropPyImports = "py_imports"
	// PropPyAssigned holds, on a Python module node, the names its top level
	// sets once and binds in no other way, as comma-separated name=value
	// entries. The value is a dotted name (`register = registry.register`) or
	// a call of a class (`registry = Registry()` is registry=Registry()).
	PropPyAssigned = "py_assigned"
	// PropPyLocals holds, on a Python function or method, the names its file
	// imports or assigns (PropPyAssigned) that are something else inside it: a parameter or a variable of
	// it or of a function around it (`def view(ranker): ranker.score()`).
	PropPyLocals = "py_locals"
	// PropPyInnerImports holds, on a Python function or method, the names of
	// functions its file declares or assigns that it, or a function around it, imports in
	// its own body (`def main(): from app.cli import main; main()`). There the
	// import is meant and not the file's function.
	PropPyInnerImports = "py_inner_imports"
	// PropPyClassCalls holds, on a Python class or method, the plain names it
	// calls in class scope (a class attribute, a decorator, a default value)
	// after the class defined a method of that name.
	PropPyClassCalls = "py_class_calls"
	// PropAttrRefs holds the C# attribute names a declaration carries, as
	// written (`Audited` for [Audited]). The index links `Audited` to a repo
	// type AuditedAttribute first, then Audited; never to an external stub.
	PropAttrRefs = "attr_refs"
	// PropNameofRefs holds the C# type names a declaration names in
	// `nameof(Order)` or `nameof(Order.Total)` (Order). The index links them
	// only to a repo type, never to an external stub: the argument may as
	// well be a method, property or namespace.
	PropNameofRefs = "nameof_refs"
	// PropConstValue holds a constant node's string value, unquoted.
	PropConstValue = "value"
	// PropConstRefs holds comma-separated constant names a declaration uses;
	// the index resolves them to constant nodes as references edges.
	PropConstRefs = "const_refs"
	// PropConstContainer names the type that declares a C#, Java or Kotlin
	// constant (Topics for Topics.OrderCreated; the outer class for a Kotlin
	// companion object). Empty for a Kotlin top-level constant.
	PropConstContainer = "container"
	// PropOuterType names the type a Java or Kotlin nested type is declared
	// in (Outer for Outer.Inner). A nested type is not visible by its bare
	// name from the rest of its package.
	PropOuterType = "outer"
	// PropVarTypes holds "name:Type" pairs for the parameters, locals and
	// stored properties a declaration gives a type, so a call through one
	// (`store.save()`) can be resolved against that type's methods.
	PropVarTypes = "var_types"
	// PropTypedCalls holds "callee=Type(a;b)" entries for the calls a Java
	// method makes through a variable: the callee as in the calls edge
	// (`repo.all`), the variable's declared type as written, and one type per
	// argument (? when unknown). "$repo" in place of the type is a name the
	// file does not declare: possibly a field inherited from a supertype.
	PropTypedCalls = "typed_calls"
	// PropRequirement marks a method a protocol declares without a body.
	PropRequirement = "requirement"
	// PropDeclaredAs is "var" on a Go function node made from a package-level
	// var whose value holds a func literal (a cobra command, a handler var).
	PropDeclaredAs = "declared_as"
	// PropDispatch on a calls edge says the call names another method and
	// reaches this one by dispatch; PropVia holds the named method's ID.
	PropDispatch = "dispatch"
	PropVia      = "via"
	// C# members: PropModifiers lists the modifiers of a method that
	// call resolution reads (abstract, new, override, sealed, static,
	// virtual), and "partial" on a partial type and
	// "implicit" on a type with an implicit conversion operator. A Java method lists final, private and static, which
	// keep it from being overridden. PropTypeKind is
	// "interface" on an interface type. PropReturns names the repo type a
	// method returns ("await:T" for Task<T> and ValueTask<T>). PropArity is
	// "min-max" or "min+" when a method has optional or params parameters.
	PropModifiers = "modifiers"
	// PropExtends on a C# extension method names the type its `this`
	// parameter extends, without type arguments: IEnumerable for
	// `this IEnumerable<Order> orders`.
	PropExtends = "extends"
	// PropCSharpAliases on a C# module lists its `using Alias = Ns.Type;`
	// directives as Alias=Ns.Type pairs. A use of the alias is recorded as
	// Type@Ns.Type (see AliasedType), apart from other uses of the name Type.
	PropCSharpAliases = "cs_aliases"
	PropTypeKind      = "type_kind"
	PropReturns       = "returns"
	PropArity         = "arity"
	// PropTypeParamCount is a C# generic method's type-parameter count, "N", or
	// "N!" when some type parameter appears in no parameter type, so a call
	// must give the type arguments (`T Get<T>(string key)`).
	PropTypeParamCount = "type_param_count"
	// PropCallArgs holds "Callee(a;b)" entries, one per distinct argument
	// list a C# caller passes: a literal kind (int, string, null...), $name
	// for a variable, a type name for `new T()` or a cast, or ? when unknown.
	// A call with N explicit type arguments is "Callee<N>(a;b)"; the callee
	// name itself never keeps its type arguments.
	// PropVarCalls holds "x=Callee" ("x=await:Callee") for `var x = Callee(...)`,
	// and "x=Callee<T>" when the call passes the one type argument T.
	PropCallArgs = "call_args"
	PropVarCalls = "var_calls"
	// ArgSequence is the kind of a call_args argument that is a sequence of
	// some element type: `xs.ToList()`, `xs.Select(...)`, `[a, b]`.
	ArgSequence = "[]"
	// PropLambdaVars holds "h=Callee<T>@1" for the lambda parameter h in
	// `Callee<T>(x, h => ...)`, where 1 is the argument's position.
	PropLambdaVars = "lambda_vars"
	// PropMatch on a calls edge says how the target was picked.
	// MatchTiedOverload: the C# or Java call fits several overloads of one method
	// equally well, and is linked to each of them.
	// MatchMethodGroup: the C# method or Python function is passed as an
	// argument (`Execute(_client.FindAsync, id)`, `add_task(send, id)`), not
	// called by name.
	// MatchExtension: the C# call `x.M()` runs a static extension method.
	// On an implements edge, MatchInterfaceMember says that a C# method
	// implements an interface's method, apart from the edges that bind a
	// handler to an API operation.
	PropMatch         = "match"
	MatchTiedOverload = "tied_overload"
	MatchMethodGroup  = "method_group"
	MatchExtension    = "cs_extension"

	MatchInterfaceMember = "interface_member"
	// PropMethodGroups lists the arguments of a C# caller that may name a
	// method: `_client.FindAsync`, `this.Load`, `Parser.Parse`, `Load`. Most
	// are properties or fields; the index links only those that name a
	// method on the receiver's type. For a Python caller they are the plain or
	// dotted names it passes (`send`, `mail.send`, `self.send`), without the
	// variables of the functions around the call.
	PropMethodGroups = "method_groups"
	// PropExternal is "1" on a type node made for a C# type the code uses but
	// no indexed file declares (an interface from a NuGet package), so
	// `affected IPeopleClient` lists its users. It has no path.
	PropExternal = "external"
	// PropGlobal is "1" on a C# `global using` import: it applies to every
	// file of the project.
	PropGlobal = "global"
	// PropInNamespace is "1" on a C# using directive written inside a
	// namespace (after `namespace X;` or in its block). C# searches those
	// before the usings at the top of the file and global usings.
	PropInNamespace = "in_namespace"
	// PropRenamed is "1" on a C# import from `using Alias = Ns.Type;` when
	// Alias is not Type: it does not make the bare name Type visible.
	PropRenamed = "renamed"

	// DispatchImplementation: the target overrides or implements the method
	// the call names on the receiver's declared type.
	DispatchImplementation = "implementation"

	ProvenanceExtracted  = "EXTRACTED"
	ProvenanceInferred   = "INFERRED"
	ProvenanceHistorical = "HISTORICAL"
	ProvenanceObserved   = "OBSERVED"
)
