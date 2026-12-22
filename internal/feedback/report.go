// Package feedback builds the coverage report behind `synapse feedback
// coverage`: what Synapse could not link in a user's repos, why, and the
// shape of the code at each gap, with names hidden by default. It reads an
// existing graph and makes no network call.
package feedback

import (
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/usage"
)

// Store is a federated view of one or more members (internal/store/federated).
type Store interface {
	graph.Store
	ForEachNodeInRepo(repo string, fn func(graph.Node) bool) error
	MemberNames() []string
	GetNodeInRepo(repo string, id graph.NodeID) (graph.Node, error)
	OutEdgesInRepo(repo string, from graph.NodeID, edgeType graph.EdgeType) ([]graph.Edge, error)
	InEdgesInRepo(repo string, to graph.NodeID, edgeType graph.EdgeType) ([]graph.Edge, error)
}

// Member is one indexed repo.
type Member struct {
	Name string
	Root string // absolute source root, for snippets
	// BaseEnv and GatewayPrefix are the member's declared synapse.yaml http
	// settings, if any.
	BaseEnv       []string
	GatewayPrefix string
	// Stats is the member's last index run, nil when it was not saved.
	Stats *index.Stats
}

// Options configure Build.
type Options struct {
	Store   Store
	Members []Member
	// Mode is "repo" (one repo), "workspace" (a synapse.yaml) or "folders"
	// (sibling folders indexed by the command).
	Mode string
	// Names keeps real identifiers; Snippets adds up to 5 source lines per
	// card. Both are off by default.
	Names, Snippets bool
	// MaxCards caps the cards listed per section (0: 25).
	MaxCards int
	Version  string
	Commit   string
	OS, Arch string
	// Date is the report day (YYYY-MM-DD).
	Date string
	// Usage is the MCP server's local call counts (usage.json files added
	// up), nil when there are none; UsageFiles is how many files were read.
	Usage      *usage.File
	UsageFiles int
	// UsageOmitted is set when the user left the counts out (--no-usage).
	UsageOmitted bool
}

// Report is the whole coverage report (synapse-feedback.json).
type Report struct {
	Header  Header         `json:"header"`
	Members []MemberReport `json:"members"`
	// HTTP covers client calls in every member: the service map and the
	// calls that linked to nothing.
	HTTP HTTPReport `json:"http"`
	// Contracts covers OpenAPI, Protobuf and GraphQL specs and the types
	// shared between members.
	Contracts ContractReport `json:"contracts"`
	// Hints are links that are probably wrong. They are for triage, not
	// verdicts.
	Hints []Card `json:"precision_hints"`
	// HintCounts counts every hint by kind; Hints lists at most MaxCards
	// of each kind.
	HintCounts []Count `json:"precision_hint_counts,omitempty"`
	// ServiceMap lists member to member links (several members only).
	ServiceMap []ServiceLink `json:"service_map,omitempty"`
	// Suggested is a draft synapse.yaml (several members only).
	Suggested *Suggestion `json:"suggested_config,omitempty"`
	// Usage is the agent's tool calls counted by synapse mcp (usage.json),
	// nil when none were counted.
	Usage *UsageReport `json:"agent_usage,omitempty"`
	// UsageOmitted is true when the counts were left out on purpose
	// (--no-usage), so a missing Usage does not read as "no calls".
	UsageOmitted bool `json:"agent_usage_omitted,omitempty"`
}

// Header says what produced the report and how it was redacted.
type Header struct {
	Format   string `json:"format"` // synapse.feedback.coverage/1
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Date     string `json:"date"`
	Mode     string `json:"mode"`
	Members  int    `json:"members"`
	Names    bool   `json:"names"`
	Snippets bool   `json:"snippets"`
}

// Count is a named number.
type Count struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// MemberReport is the per-repo part of the report.
type MemberReport struct {
	Name   string  `json:"name"`
	Corpus Corpus  `json:"corpus"`
	Routes []Count `json:"routes_by_language"`
	// MockRoutes are routes in test or mock code, never providers.
	MockRoutes int `json:"mock_routes"`
	// ClientCalls counts HTTP client call sites the extractors found:
	// "direct" (a call to an HTTP client) or "wrapper" (a call to a function
	// that sends a request for its caller). Library and framework names are
	// not recorded yet.
	ClientCalls []Count `json:"client_calls"`
	// WrapperCalls says what became of the "wrapper" call sites.
	WrapperCalls WrapperReport `json:"wrapper_calls"`
	Edges        []Count       `json:"edges"`
	// Abstract covers interface and abstract methods.
	Abstract AbstractReport `json:"abstract_methods"`
}

// WrapperReport follows the call sites that pass a URL path to a function
// that may send a request. Sites is the sum of the
// other counts.
type WrapperReport struct {
	Sites int `json:"sites"`
	// Resolved became a client call (HTTPReport.ClientCalls).
	Resolved int `json:"resolved"`
	// PassedOn hand on the caller's own path parameter: a link between two
	// wrappers, not a request of their own.
	PassedOn int `json:"passed_on"`
	// Routes declare a route (app.MapGet("/items", ...)).
	Routes int `json:"route_declarations"`
	// OtherNames became no client call, and the called name does not read
	// like a request (page.goto): any call given a path-like string is
	// recorded.
	OtherNames int `json:"other_names"`
	// Unresolved became no client call although the called name reads like a
	// request (get, post, send, fetch, ...; see parse.RequestLikeName).
	// HTTPReport.ClientCalls does not count them.
	Unresolved int `json:"wrapper_unresolved"`
	// Reasons counts the unresolved sites by reason.
	Reasons []Count `json:"wrapper_unresolved_by_reason,omitempty"`
	Cards   []Card  `json:"wrapper_unresolved_cards,omitempty"`
}

// Corpus is what the index saw.
type Corpus struct {
	Files []Count `json:"files_by_language"`
	// NoParser lists languages Synapse has no parser for.
	NoParser []Count `json:"no_parser,omitempty"`
	// NotCode lists files that are not source code and were not read (SQL,
	// YAML, Terraform, Razor views, scripts).
	NotCode []Count `json:"not_code,omitempty"`
	// ParseErrors lists files that failed, with the failing step only.
	ParseErrors []Card `json:"parse_errors,omitempty"`
	// StatsSaved is false when the last index run was made by a Synapse
	// that did not save its stats: NoParser, NotCode and
	// ParseErrors are then unknown.
	StatsSaved bool `json:"stats_saved"`
}

// AbstractReport counts interface and abstract methods nothing reaches.
type AbstractReport struct {
	// Checked lists the languages whose interfaces are recorded.
	Checked []string `json:"checked_languages"`
	Total   int      `json:"total"`
	// NoCallers have no calls edge in.
	NoCallers int `json:"no_callers"`
	// NoCallersNoImpl also sit on a type nothing inherits from.
	NoCallersNoImpl int    `json:"no_callers_no_implementations"`
	Cards           []Card `json:"cards,omitempty"`
}

// HTTPReport covers client calls and routes.
type HTTPReport struct {
	ClientCalls int `json:"client_calls"`
	Linked      int `json:"linked"`
	// WrapperUnresolved sums WrapperReport.Unresolved over the members. They
	// are not in ClientCalls.
	WrapperUnresolved int `json:"wrapper_unresolved"`
	// Unlinked counts calls that linked to no route, by reason.
	Unlinked      []Count `json:"unlinked_by_reason"`
	UnlinkedCards []Card  `json:"unlinked_cards,omitempty"`
	// IndexedBefore is true when the graph predates the unlinked reasons:
	// re-index to get them.
	IndexedBefore bool `json:"reindex_needed,omitempty"`
	// Uncalled lists per member the routes no call in the set reaches.
	Uncalled []UncalledRoutes `json:"routes_not_linked"`
	// Envs are env vars client calls read for their base URL that no
	// member declares in http.base_env.
	Envs []EnvUse `json:"undeclared_envs,omitempty"`
	// AbsoluteCalls use a literal absolute URL; UnknownHosts are base hosts
	// that name no member.
	AbsoluteCalls int     `json:"absolute_url_calls"`
	UnknownHosts  []Count `json:"unknown_hosts,omitempty"`
}

// ServiceLink is one member calling another.
type ServiceLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Sites are HTTP and gRPC call sites (and env reads, client types),
	// with how each matched.
	Sites int     `json:"call_sites"`
	Match []Count `json:"match,omitempty"`
	// Messages are sites that send a message handled in the other member
	// (MediatR Send/Publish, event-bus events).
	Messages int `json:"message_sites,omitempty"`
}

// UncalledRoutes are a member's routes no call links to.
type UncalledRoutes struct {
	Member   string `json:"member"`
	Routes   int    `json:"routes"`
	Uncalled int    `json:"not_linked"`
	Cards    []Card `json:"cards,omitempty"`
}

// EnvUse is an env var read to build client URLs.
type EnvUse struct {
	Env     string   `json:"env"`
	Calls   int      `json:"calls"`
	Members []string `json:"read_by"`
}

// ContractReport covers specs and shared types.
type ContractReport struct {
	Specs []SpecUse `json:"specs,omitempty"`
	// CrossTypeEdges are type references and inherits between members;
	// ExternalTypes are type stubs for types no indexed file declares.
	CrossTypeEdges int     `json:"cross_member_type_edges"`
	ExternalTypes  []Count `json:"external_type_stubs,omitempty"`
}

// SpecUse is one contract kind in one member.
type SpecUse struct {
	Member     string `json:"member"`
	Kind       string `json:"kind"` // openapi | protobuf | graphql
	Files      int    `json:"files"`
	Operations int    `json:"operations"`
	Bound      int    `json:"bound"`
	// CrossBound operations have an implements or consumes edge from
	// another member.
	CrossBound int `json:"bound_from_other_members"`
}

// Card is one gap or hint, with the shape of the code around it.
type Card struct {
	Kind    string   `json:"kind"`
	Member  string   `json:"member"`
	Lang    string   `json:"lang,omitempty"`
	Where   string   `json:"where,omitempty"`
	Reason  string   `json:"reason,omitempty"`
	Shape   string   `json:"shape"`
	Snippet []string `json:"snippet,omitempty"`
}

// Suggestion is a draft synapse.yaml with the evidence for each guess.
type Suggestion struct {
	YAML string `json:"yaml"`
	// File is the same draft with real names and paths, for
	// synapse.suggested.yaml on the user's machine. It is never in the
	// report.
	File    string   `json:"-"`
	Guesses []Guess  `json:"guesses"`
	Notes   []string `json:"notes,omitempty"`
}

// Guess is one suggested setting.
type Guess struct {
	Member   string `json:"member"`
	Key      string `json:"key"` // http.base_env | http.gateway_prefix
	Value    string `json:"value"`
	Evidence string `json:"evidence"`
}
