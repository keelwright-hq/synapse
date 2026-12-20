package parse

import (
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// In-process message dispatch in C# (MediatR today): a call such as
// `mediator.Send(new CreateOrderCommand(...))` runs the Handle method of the
// class that implements IRequestHandler<CreateOrderCommand, ...>. The
// extractor records both ends by message type; the index links them with
// triggers edges (see internal/index/resolve_messages.go).
const (
	// PropMsgHandles (type): kind|message[|method] records, one per message type the
	// class handles through a handler interface it lists as a base
	// (`IRequestHandler<CreateOrderCommand, bool>` -> request|CreateOrderCommand).
	// The message is a type key (see csharpTypeKey) and may name the class's
	// own type parameters (`IdentifiedCommand<T,R>`).
	PropMsgHandles = "msg_handles"
	// PropMsgSends (method, function or module): message|via|line records,
	// one per `Send(x)` / `Publish(x)` whose argument type is known.
	PropMsgSends = "msg_sends"
	// PropTypeParams (type): the generic class's type parameters, "T,R".
	PropTypeParams = "type_params"
	// PropGenericBases (type): type keys of the generic classes it derives
	// from (`IdentifiedCommandHandler<CreateOrderCommand,bool>`), so the
	// index can carry the base's handles and sends to the derived class.
	PropGenericBases = "generic_bases"

	// Message kinds in a PropMsgHandles record.
	MsgKindRequest = "request" // one handler per message (MediatR IRequest)
	MsgKindEvent   = "event"   // any number of handlers (MediatR INotification)

	// Send kinds in a PropMsgSends record.
	MsgViaSend    = "send"
	MsgViaPublish = "publish"
	// MsgViaNew: the declaration constructs the message (`new
	// OrderPaidIntegrationEvent(...)`). Code builds an event to publish it,
	// often through a wrapper (`AddAndSaveEventAsync(evt)`), so the index
	// links a construction to event handlers only, never to request handlers.
	MsgViaNew = "new"

	// PropMsgSubscribes (method, function or module): message|handler
	// records from `AddSubscription<TEvent, THandler>()` and
	// `Subscribe<TEvent, THandler>()`: THandler handles TEvent.
	PropMsgSubscribes = "msg_subscribes"
)

// csharpSubscribeMethods register a handler type for an event type.
var csharpSubscribeMethods = map[string]bool{"AddSubscription": true, "Subscribe": true}

// csharpHandlerMethods names the method that receives the message, for
// handler interfaces whose method is not `Handle`. The name is the third
// field of a PropMsgHandles record.
var csharpHandlerMethods = map[string]string{"IConsumer": "Consume"}

// csharpHandlerInterfaces maps a handler interface name to the kind of
// message its first type argument is.
var csharpHandlerInterfaces = map[string]string{
	"IRequestHandler":       MsgKindRequest,
	"IStreamRequestHandler": MsgKindRequest,
	"INotificationHandler":  MsgKindEvent,
	// Event buses: eShop's IIntegrationEventHandler, MassTransit IConsumer,
	// NServiceBus and Rebus IHandleMessages.
	"IIntegrationEventHandler": MsgKindEvent,
	"IConsumer":                MsgKindEvent,
	"IHandleMessages":          MsgKindEvent,
}

// csharpSendMethods maps the dispatch methods of a mediator to their send kind.
var csharpSendMethods = map[string]string{
	"Send":         MsgViaSend,
	"CreateStream": MsgViaSend,
	"Publish":      MsgViaPublish,
}

// extractCSharpMessaging records the handlers and the sends of one file.
func extractCSharpMessaging(b *builder, root *tree_sitter.Node, module graph.NodeID) {
	sentNew := map[uint]bool{} // start bytes of `new T()` passed straight to Send/Publish
	var walk func(n *tree_sitter.Node, owner graph.NodeID, vars map[string]string, reqParam string)
	walk = func(n *tree_sitter.Node, owner graph.NodeID, vars map[string]string, reqParam string) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "class_declaration", "record_declaration", "struct_declaration":
			name := field(n, "name")
			if name == nil {
				break
			}
			id := typeID(b.path, b.text(name))
			reqParam = csharpRecordTypeShape(b, n, id)
			vars = nil
		case "method_declaration", "constructor_declaration", "local_function_statement":
			if n.Kind() != "local_function_statement" {
				if id := csharpMemberID(b, n); id != "" {
					owner = id
				}
			}
			vars = csharpParamTypes(b, n, vars)
		case "variable_declaration":
			if vars != nil {
				t := field(n, "type")
				for i := uint(0); i < n.NamedChildCount(); i++ {
					d := n.NamedChild(i)
					if d == nil || d.Kind() != "variable_declarator" {
						continue
					}
					nameNode := field(d, "name")
					if nameNode == nil {
						continue
					}
					key := ""
					if t != nil && t.Kind() != "implicit_type" {
						key = csharpTypeKey(b, t)
					} else if v := csharpDeclaratorValue(d); v != nil && v.Kind() == "object_creation_expression" {
						key = csharpTypeKey(b, field(v, "type"))
					}
					vars[b.text(nameNode)] = key
				}
			}
		case "invocation_expression":
			o := owner
			if o == "" {
				o = module
			}
			if arg := csharpRecordSend(b, n, o, vars, reqParam); arg != nil {
				sentNew[arg.StartByte()] = true
			}
			csharpRecordSubscribe(b, n, o)
		case "object_creation_expression":
			o := owner
			if o == "" {
				o = module
			}
			// `Send(new Ping())` is that send, not also a construction
			// for the bus. Other constructions of the same type in the
			// method still count.
			if sentNew[n.StartByte()] {
				break
			}
			if key := csharpTypeKey(b, field(n, "type")); key != "" && looksLikeTypeName(strings.SplitN(key, "<", 2)[0]) {
				line := int(n.StartPosition().Row) + 1
				b.addListProp(o, PropMsgSends, EncodeRecord(key, MsgViaNew, strconv.Itoa(line)))
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i), owner, vars, reqParam)
		}
	}
	walk(root, "", nil, "")
}

// csharpRecordTypeShape records a class's type parameters, handled messages
// and generic bases. It returns the type parameter constrained to a request
// or notification (`where T : IRequest<R>`), or "".
func csharpRecordTypeShape(b *builder, n *tree_sitter.Node, id graph.NodeID) string {
	if _, ok := b.nodes[id]; !ok {
		return ""
	}
	var params []string
	reqParam := ""
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "type_parameter_list":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				if p := c.NamedChild(j); p != nil && p.Kind() == "type_parameter" {
					if nm := field(p, "name"); nm != nil {
						params = append(params, b.text(nm))
					}
				}
			}
		case "type_parameter_constraints_clause":
			var param string
			for j := uint(0); j < c.NamedChildCount(); j++ {
				k := c.NamedChild(j)
				if k == nil {
					continue
				}
				if k.Kind() == "identifier" && param == "" {
					param = b.text(k)
					continue
				}
				if k.Kind() == "type_parameter_constraint" {
					if t := field(k, "type"); t != nil {
						base := csharpTypeKey(b, t)
						if i := strings.IndexByte(base, '<'); i >= 0 {
							base = base[:i]
						}
						if base == "IRequest" || base == "INotification" || base == "IBaseRequest" {
							reqParam = param
						}
					}
				}
			}
		case "base_list":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				entry := c.NamedChild(j)
				if entry != nil && entry.Kind() == "primary_constructor_base_type" {
					entry = field(entry, "type")
				}
				if entry == nil {
					continue
				}
				if entry.Kind() == "qualified_name" {
					entry = field(entry, "name")
				}
				if entry == nil || entry.Kind() != "generic_name" {
					continue
				}
				outer, args := csharpGenericParts(b, entry)
				if kind, ok := csharpHandlerInterfaces[outer]; ok {
					if len(args) > 0 && args[0] != "" {
						if m := csharpHandlerMethods[outer]; m != "" {
							b.addListProp(id, PropMsgHandles, EncodeRecord(kind, args[0], m))
						} else {
							b.addListProp(id, PropMsgHandles, EncodeRecord(kind, args[0]))
						}
					}
					continue
				}
				b.addListProp(id, PropGenericBases, EncodeRecord(csharpTypeKey(b, entry)))
			}
		}
	}
	if len(params) > 0 {
		b.setProp(id, PropTypeParams, strings.Join(params, ","))
	}
	return reqParam
}

// csharpRecordSend records `x.Send(arg)` / `x.Publish(arg)` when the
// argument's type is known: `new T(...)`, a local or parameter with a
// declared type, or `var v = new T(...)`. In a generic class whose type
// parameter is constrained to a request (`where T : IRequest<R>`), an
// argument of unknown type is taken to be that parameter: the class
// forwards the request it wraps.
//
// It returns the argument when it is a `new T(...)` and a send was recorded.
func csharpRecordSend(b *builder, inv *tree_sitter.Node, owner graph.NodeID, vars map[string]string, reqParam string) *tree_sitter.Node {
	fn := field(inv, "function")
	if fn == nil || fn.Kind() != "member_access_expression" {
		return nil
	}
	nameNode := field(fn, "name")
	if nameNode == nil || nameNode.Kind() != "identifier" {
		return nil
	}
	method := b.text(nameNode)
	if strings.HasSuffix(method, "Async") {
		method = strings.TrimSuffix(method, "Async")
	}
	via, ok := csharpSendMethods[method]
	if !ok {
		return nil
	}
	args := field(inv, "arguments")
	if args == nil {
		return nil
	}
	var first *tree_sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if a := args.NamedChild(i); a != nil && a.Kind() == "argument" {
			first = a
			break
		}
	}
	if first == nil || first.NamedChildCount() == 0 {
		return nil
	}
	expr := first.NamedChild(first.NamedChildCount() - 1)
	key := ""
	switch expr.Kind() {
	case "object_creation_expression":
		key = csharpTypeKey(b, field(expr, "type"))
	case "identifier":
		key = vars[b.text(expr)]
	}
	if key == "" || key == "object" {
		key = reqParam
	}
	if key == "" || !looksLikeTypeName(strings.SplitN(key, "<", 2)[0]) && key != reqParam {
		return nil
	}
	line := int(inv.StartPosition().Row) + 1
	b.addListProp(owner, PropMsgSends, EncodeRecord(key, via, strconv.Itoa(line)))
	if expr.Kind() == "object_creation_expression" {
		return expr
	}
	return nil
}

// csharpParamTypes returns a copy of vars with the declaration's parameters added.
func csharpParamTypes(b *builder, decl *tree_sitter.Node, outer map[string]string) map[string]string {
	vars := map[string]string{}
	for k, v := range outer {
		vars[k] = v
	}
	params := field(decl, "parameters")
	if params == nil {
		return vars
	}
	for i := uint(0); i < params.NamedChildCount(); i++ {
		p := params.NamedChild(i)
		if p == nil || p.Kind() != "parameter" {
			continue
		}
		if nm, t := field(p, "name"), field(p, "type"); nm != nil && t != nil {
			vars[b.text(nm)] = csharpTypeKey(b, t)
		}
	}
	return vars
}

// csharpMemberID returns the node ID walkCSharp gives a method or constructor.
func csharpMemberID(b *builder, n *tree_sitter.Node) graph.NodeID {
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

// csharpGenericParts splits `IRequestHandler<CreateOrderCommand, bool>` into
// its outer name and its type argument keys.
func csharpGenericParts(b *builder, g *tree_sitter.Node) (string, []string) {
	outer := ""
	var args []string
	for i := uint(0); i < g.NamedChildCount(); i++ {
		c := g.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "identifier":
			if outer == "" {
				outer = b.text(c)
			}
		case "type_argument_list":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				args = append(args, csharpTypeKey(b, c.NamedChild(j)))
			}
		}
	}
	return outer, args
}

// csharpTypeKey returns a type as the index matches it: namespaces and
// nullability dropped, no spaces, type arguments kept
// (`Shop.IdentifiedCommand<Shop.CreateOrderCommand, bool>?` ->
// `IdentifiedCommand<CreateOrderCommand,bool>`).
func csharpTypeKey(b *builder, t *tree_sitter.Node) string {
	if t == nil {
		return ""
	}
	switch t.Kind() {
	case "identifier", "predefined_type":
		return b.text(t)
	case "qualified_name", "alias_qualified_name":
		return csharpTypeKey(b, field(t, "name"))
	case "nullable_type":
		return csharpTypeKey(b, field(t, "type"))
	case "array_type":
		return csharpTypeKey(b, field(t, "type")) + "[]"
	case "generic_name":
		outer, args := csharpGenericParts(b, t)
		return outer + "<" + strings.Join(args, ",") + ">"
	}
	return strings.Join(strings.Fields(b.text(t)), "")
}

// csharpRecordSubscribe records `bus.AddSubscription<TEvent, THandler>()`.
func csharpRecordSubscribe(b *builder, inv *tree_sitter.Node, owner graph.NodeID) {
	fn := field(inv, "function")
	if fn != nil && fn.Kind() == "member_access_expression" {
		fn = field(fn, "name")
	}
	if fn == nil || fn.Kind() != "generic_name" {
		return
	}
	outer, args := csharpGenericParts(b, fn)
	if !csharpSubscribeMethods[outer] || len(args) != 2 || args[0] == "" || args[1] == "" {
		return
	}
	b.addListProp(owner, PropMsgSubscribes, EncodeRecord(args[0], args[1]))
}
