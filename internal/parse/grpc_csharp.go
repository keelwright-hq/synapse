package parse

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// PropGRPCCalls (method, function or module): service|rpc|line records, one
// per call on a generated C# gRPC client (`basketClient.DeleteBasketAsync(req)`
// on a `Basket.BasketClient`). The index links each to the server method
// that overrides the RPC (`override DeleteBasket` in a class deriving
// `Basket.BasketBase`).
const PropGRPCCalls = "grpc_calls"

// csNotGRPCClients are BCL *Client types that are never generated gRPC clients.
var csNotGRPCClients = map[string]bool{"HttpClient": true, "WebClient": true, "SmtpClient": true, "TcpClient": true, "UdpClient": true}

var csUsingAliasRe = regexp.MustCompile(`^\s*(?:global\s+)?using\s+(\w+)\s*=\s*([\w.:]+)\s*;`)

// extractCSharpGRPC records calls on generated gRPC clients: a receiver
// whose declared type is `{Service}Client` (`Basket.BasketClient`, or a
// using alias of it) called with `{Rpc}` or `{Rpc}Async`. The service and
// RPC names are checked against .proto services at index time, so a
// HttpClient or an unrelated *Client type links nothing.
func extractCSharpGRPC(b *builder, root *tree_sitter.Node, module graph.NodeID) {
	aliases := map[string]string{}
	for i := uint(0); i < root.NamedChildCount(); i++ {
		c := root.NamedChild(i)
		if c == nil {
			continue
		}
		var directives []*tree_sitter.Node
		if c.Kind() == "using_directive" {
			directives = append(directives, c)
		} else if c.Kind() == "file_scoped_namespace_declaration" || c.Kind() == "namespace_declaration" {
			walkNamed(c, func(n *tree_sitter.Node) {
				if n.Kind() == "using_directive" {
					directives = append(directives, n)
				}
			})
		}
		for _, d := range directives {
			if m := csUsingAliasRe.FindStringSubmatch(b.text(d)); m != nil {
				aliases[m[1]] = lastDotted(m[2])
			}
		}
	}
	service := func(typ *tree_sitter.Node) string {
		if typ == nil {
			return ""
		}
		text := strings.Join(strings.Fields(b.text(typ)), "")
		if strings.ContainsAny(text, "<[(") {
			return ""
		}
		name := lastDotted(strings.TrimSuffix(text, "?"))
		if a, ok := aliases[name]; ok {
			name = a
		}
		if !strings.HasSuffix(name, "Client") || len(name) <= len("Client") || csNotGRPCClients[name] {
			return ""
		}
		return strings.TrimSuffix(name, "Client")
	}
	addVars := func(vars map[string]string, n *tree_sitter.Node) {
		// parameters, fields, properties and locals of a client type
		switch n.Kind() {
		case "parameter", "property_declaration":
			if nm, t := field(n, "name"), field(n, "type"); nm != nil {
				if s := service(t); s != "" {
					vars[b.text(nm)] = s
				} else {
					delete(vars, b.text(nm)) // shadows an outer client
				}
			}
		case "variable_declaration":
			t := field(n, "type")
			s := service(t)
			for i := uint(0); i < n.NamedChildCount(); i++ {
				d := n.NamedChild(i)
				if d == nil || d.Kind() != "variable_declarator" {
					continue
				}
				nm := field(d, "name")
				if nm == nil {
					continue
				}
				if s != "" {
					vars[b.text(nm)] = s
				} else {
					delete(vars, b.text(nm)) // shadows an outer client
				}
			}
		}
	}
	scoped := func(vars map[string]string) map[string]string {
		out := make(map[string]string, len(vars))
		for k, v := range vars {
			out[k] = v
		}
		return out
	}
	// addParams adds a method's, local function's or lambda's own
	// parameters; an implicitly typed lambda parameter shadows an outer client.
	addParams := func(vars map[string]string, n *tree_sitter.Node) {
		ps := field(n, "parameters")
		if ps == nil {
			return
		}
		if ps.Kind() == "identifier" || ps.Kind() == "implicit_parameter" {
			delete(vars, b.text(ps))
			return
		}
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			if p == nil {
				continue
			}
			if p.Kind() == "identifier" {
				delete(vars, b.text(p))
				continue
			}
			if p.Kind() == "parameter" && field(p, "type") == nil {
				if nm := field(p, "name"); nm != nil {
					delete(vars, b.text(nm))
				}
				continue
			}
			addVars(vars, p)
		}
	}

	var walk func(n *tree_sitter.Node, owner graph.NodeID, vars map[string]string)
	walk = func(n *tree_sitter.Node, owner graph.NodeID, vars map[string]string) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "class_declaration", "record_declaration", "struct_declaration":
			// Members of the class: primary-constructor parameters, fields
			// and properties.
			cv := map[string]string{}
			for k, v := range vars {
				cv[k] = v
			}
			for i := uint(0); i < n.NamedChildCount(); i++ {
				c := n.NamedChild(i)
				if c == nil {
					continue
				}
				if c.Kind() == "parameter_list" {
					for j := uint(0); j < c.NamedChildCount(); j++ {
						if p := c.NamedChild(j); p != nil {
							addVars(cv, p)
						}
					}
				}
				if c.Kind() == "declaration_list" {
					for j := uint(0); j < c.NamedChildCount(); j++ {
						m := c.NamedChild(j)
						if m == nil {
							continue
						}
						switch m.Kind() {
						case "field_declaration":
							walkNamed(m, func(v *tree_sitter.Node) {
								if v.Kind() == "variable_declaration" {
									addVars(cv, v)
								}
							})
						case "property_declaration":
							addVars(cv, m)
						}
					}
				}
			}
			vars = cv
		case "method_declaration", "constructor_declaration", "local_function_statement":
			if n.Kind() != "local_function_statement" {
				if id := grpcMemberID(b, n); id != "" {
					owner = id
				}
			}
			// Only the member's own parameters here; locals are added as
			// the walk reaches them, so a call sees only clients declared
			// before it in an enclosing block.
			vars = scoped(vars)
			addParams(vars, n)
		case "lambda_expression", "anonymous_method_expression":
			vars = scoped(vars)
			addParams(vars, n)
		case "block", "for_statement", "foreach_statement", "using_statement", "switch_section", "catch_clause":
			vars = scoped(vars)
		case "variable_declaration":
			// The initializer runs before the name is in scope.
			for i := uint(0); i < n.NamedChildCount(); i++ {
				walk(n.NamedChild(i), owner, vars)
			}
			addVars(vars, n)
			return
		case "invocation_expression":
			fn := field(n, "function")
			if fn != nil && fn.Kind() == "member_access_expression" {
				recv, name := field(fn, "expression"), field(fn, "name")
				if recv != nil && name != nil && name.Kind() == "identifier" {
					r := b.text(recv)
					r = strings.TrimPrefix(r, "this.")
					if svc := vars[r]; svc != "" {
						rpc := strings.TrimSuffix(b.text(name), "Async")
						o := owner
						if o == "" {
							o = module
						}
						if rpc != "" {
							b.addListProp(o, PropGRPCCalls, EncodeRecord(svc, rpc, strconv.Itoa(int(n.StartPosition().Row)+1)))
						}
					}
				}
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), owner, vars)
		}
	}
	walk(root, "", map[string]string{})
}

// grpcMemberID returns the node ID walkCSharp gives a method or constructor.
func grpcMemberID(b *builder, n *tree_sitter.Node) graph.NodeID {
	name := ""
	if nameNode := field(n, "name"); nameNode != nil {
		name = b.text(nameNode)
	}
	recv := containingCSharpType(b, n)
	if name == "" && n.Kind() == "constructor_declaration" {
		name = recv
	}
	if name == "" {
		return ""
	}
	sig := csharpParamSig(b, n)
	if recv != "" {
		return methodIDWithParams(b.path, recv, name, sig)
	}
	return funcIDWithParams(b.path, name, sig)
}

func lastDotted(s string) string {
	s = s[strings.LastIndexAny(s, ".:")+1:]
	return s
}
