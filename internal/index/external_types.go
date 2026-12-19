package index

import (
	"strings"
	"unicode"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// externalTypePath is the path segment of an external type's repo:// URI.
// The node itself has no path: no file declares it.
const externalTypePath = "external"

// ExternalTypeID is the node ID of the external type stub for a C# type
// name that no indexed file declares.
func ExternalTypeID(name string) graph.NodeID {
	return graph.NodeID("type:" + externalTypePath + "#" + name)
}

// externalTypeNode builds the stub node for name in repo.
func externalTypeNode(repo, name string) graph.Node {
	n := graph.Node{
		ID:    ExternalTypeID(name),
		Kind:  parse.KindType,
		Name:  name,
		Props: map[string]string{parse.PropExternal: "1"},
	}
	if repo != "" {
		if u, err := uri.Build(repo, externalTypePath, uri.KindType, name); err == nil {
			n.Props[uri.PropKey] = u
		}
	}
	return n
}

// IsExternalType reports whether n is an external type stub.
func IsExternalType(n graph.Node) bool {
	return n.Kind == parse.KindType && n.Props[parse.PropExternal] == "1"
}

// csFrameworkTypes are .NET base library and ASP.NET Core names so common
// that a stub for them would only add noise to every neighborhood: almost
// every file uses Task, List or ILogger.
var csFrameworkTypes = map[string]bool{}

func init() {
	for _, n := range strings.Fields(`
		Object String Int16 Int32 Int64 UInt16 UInt32 UInt64 Byte SByte Boolean Char
		Double Single Decimal Guid DateTime DateTimeOffset DateOnly TimeOnly TimeSpan
		Uri Type Enum Array Math Convert Console Environment Random Nullable Lazy
		Tuple ValueTuple KeyValuePair Span ReadOnlySpan Memory ReadOnlyMemory
		Task ValueTask CancellationToken CancellationTokenSource IProgress
		Func Action Predicate Comparison EventHandler EventArgs Delegate Attribute
		Exception ArgumentException ArgumentNullException ArgumentOutOfRangeException
		InvalidOperationException NotImplementedException NotSupportedException
		KeyNotFoundException TimeoutException OperationCanceledException
		IDisposable IAsyncDisposable IEquatable IComparable IComparer IEqualityComparer
		IFormattable ICloneable IServiceProvider
		IEnumerable IEnumerator IAsyncEnumerable IAsyncEnumerator ICollection IList
		IReadOnlyCollection IReadOnlyList IDictionary IReadOnlyDictionary ISet
		IReadOnlySet IQueryable IOrderedEnumerable IGrouping ILookup
		List Dictionary HashSet SortedSet SortedDictionary SortedList LinkedList
		Queue Stack ConcurrentDictionary ConcurrentQueue ConcurrentBag
		ImmutableArray ImmutableList ImmutableDictionary ImmutableHashSet
		StringBuilder Encoding Regex Match Stream MemoryStream StreamReader
		StreamWriter TextReader TextWriter File Path Directory FileInfo
		HttpClient HttpRequestMessage HttpResponseMessage HttpContent HttpMethod
		HttpStatusCode StringContent JsonSerializer JsonSerializerOptions
		JsonElement JsonDocument JsonNode JsonObject JsonArray
		ILogger ILoggerFactory LogLevel IConfiguration IConfigurationSection
		IOptions IOptionsMonitor IOptionsSnapshot IServiceCollection IServiceScope
		IServiceScopeFactory IHost IHostBuilder IHostedService BackgroundService
		IHostEnvironment IWebHostEnvironment WebApplication WebApplicationBuilder
		IApplicationBuilder IEndpointRouteBuilder HttpContext HttpRequest HttpResponse
		IActionResult ActionResult IResult Results TypedResults ControllerBase
		Controller ApiController Route HttpGet HttpPost HttpPut HttpPatch HttpDelete
		FromBody FromQuery FromRoute FromServices FromHeader FromForm
		Fact Theory InlineData Test TestCase TestMethod TestClass SetUp
		Obsolete Serializable Flags Required JsonPropertyName JsonIgnore
	`) {
		csFrameworkTypes[n] = true
	}
}

// externalTypeCandidate reports whether a C# type name with no declaration in
// the indexed code gets an external stub: a capitalized name that is not a
// predefined type, a type parameter (T, TKey) or a common framework type.
func externalTypeCandidate(name string) bool {
	if name == "" || strings.ContainsAny(name, ".<>[]?() ") {
		return false
	}
	r := []rune(name)
	if !unicode.IsUpper(r[0]) {
		return false
	}
	return !isCSPredefined(name) && !isGenericParamName(name) && !csFrameworkTypes[name]
}
