package index

import (
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// PropMatchMessage is the "match" value of a triggers edge made from a C#
// message send (MediatR) to the handler that runs on it.
const PropMatchMessage = "cs_message"

// msgMember is one store the message pass reads: the repo in a single-repo
// index, or each member in a workspace.
type msgMember struct {
	name  string
	store graph.Store
}

type msgType struct {
	member  int
	node    graph.Node
	params  []string
	handles [][3]string // kind, message key, receiving method ("" = Handle)
	bases   []string    // generic base type keys
}

type msgReceiver struct {
	member int
	node   graph.Node
	kind   string
}

type msgSend struct {
	member int
	from   graph.Node
	key    string
	via    string
	// inherited names the generic base method the send was written in,
	// when the sender is a class that inherits it.
	inherited string
}

// msgLink is one triggers edge the message pass wants.
type msgLink struct {
	fromMember, toMember int
	from, to             graph.Node
	messages, via        map[string]bool
	// eventTypes are the sender member's declarations of an event type the
	// link carries, for a handler in another member (each service declares
	// its own copy of an integration event).
	eventTypes []graph.Node
}

// messageLinks links C# message sends to their handlers across members:
// `mediator.Send(new CreateOrderCommand(...))` to the Handle method of the
// class implementing IRequestHandler<CreateOrderCommand, ...>. A class that
// inherits Handle from a generic base handler (CreateOrderIdentifiedCommandHandler
// : IdentifiedCommandHandler<CreateOrderCommand, bool>) is the target itself,
// and it sends what the base's Handle forwards, with the base's type
// parameters replaced. A request goes to handlers in the sender's own member
// when there are any; an event (notification) goes to every handler.
func messageLinks(members []msgMember) ([]*msgLink, int, error) {
	var types []*msgType
	byName := map[string][]*msgType{}
	// methods holds C# method nodes by "member\x00path\x00receiver".
	methods := map[string][]graph.Node{}
	var sends []msgSend
	type msgSub struct {
		member       int
		key, handler string
	}
	var subs []msgSub
	for mi, m := range members {
		err := m.store.ForEachNode(func(n graph.Node) bool {
			if !strings.HasSuffix(n.Path, ".cs") {
				return true
			}
			switch n.Kind {
			case parse.KindType:
				t := &msgType{member: mi, node: n}
				if p := n.Props[parse.PropTypeParams]; p != "" {
					t.params = strings.Split(p, ",")
				}
				for _, rec := range parse.DecodeRecords(n.Props[parse.PropMsgHandles]) {
					if len(rec) >= 2 {
						h := [3]string{rec[0], rec[1], ""}
						if len(rec) > 2 {
							h[2] = rec[2]
						}
						t.handles = append(t.handles, h)
					}
				}
				for _, rec := range parse.DecodeRecords(n.Props[parse.PropGenericBases]) {
					if len(rec) >= 1 && rec[0] != "" {
						t.bases = append(t.bases, rec[0])
					}
				}
				types = append(types, t)
				byName[n.Name] = append(byName[n.Name], t)
			case parse.KindMethod:
				if recv := csMethodReceiver(n); recv != "" {
					k := methodsKey(mi, n.Path, recv)
					methods[k] = append(methods[k], n)
				}
			}
			for _, rec := range parse.DecodeRecords(n.Props[parse.PropMsgSends]) {
				if len(rec) >= 2 && rec[0] != "" {
					sends = append(sends, msgSend{member: mi, from: n, key: rec[0], via: rec[1]})
				}
			}
			for _, rec := range parse.DecodeRecords(n.Props[parse.PropMsgSubscribes]) {
				if len(rec) >= 2 && rec[0] != "" && rec[1] != "" {
					subs = append(subs, msgSub{member: mi, key: rec[0], handler: rec[1]})
				}
			}
			return true
		})
		if err != nil {
			return nil, 0, err
		}
	}

	// findBase picks the generic class a base key names: same arity, the
	// user's member first.
	findBase := func(member int, key string) *msgType {
		outer, args := splitTypeKey(key)
		var hits []*msgType
		for _, t := range byName[outer] {
			if len(t.params) == len(args) {
				hits = append(hits, t)
			}
		}
		for _, t := range hits {
			if t.member == member {
				return t
			}
		}
		if len(hits) == 1 {
			return hits[0]
		}
		return nil
	}

	receivers := map[string][]msgReceiver{}
	for _, t := range types {
		if len(t.params) > 0 {
			continue // an open generic handler handles nothing concrete
		}
		own := methods[methodsKey(t.member, t.node.Path, t.node.Name)]
		seen := map[[2]string]bool{}
		var walk func(cur *msgType, subst map[string]string, depth int)
		walk = func(cur *msgType, subst map[string]string, depth int) {
			for _, h := range cur.handles {
				key := substTypeKey(h[1], subst)
				if seen[[2]string{h[0], key}] {
					continue
				}
				seen[[2]string{h[0], key}] = true
				receivers[key] = append(receivers[key], msgReceiver{member: t.member, node: handlerTarget(t.node, own, h[2]), kind: h[0]})
			}
			if cur != t && len(cur.params) > 0 {
				// What the generic base's methods send, as this class.
				for _, m := range methods[methodsKey(cur.member, cur.node.Path, cur.node.Name)] {
					for _, rec := range parse.DecodeRecords(m.Props[parse.PropMsgSends]) {
						if len(rec) < 2 || !mentionsParam(rec[0], cur.params) {
							continue
						}
						sends = append(sends, msgSend{member: t.member, from: t.node, key: substTypeKey(rec[0], subst), via: rec[1], inherited: m.Name})
					}
				}
			}
			if depth >= 4 {
				return
			}
			for _, bk := range cur.bases {
				bk = substTypeKey(bk, subst)
				base := findBase(cur.member, bk)
				if base == nil || base == cur {
					continue
				}
				_, args := splitTypeKey(bk)
				next := map[string]string{}
				for i, p := range base.params {
					next[p] = args[i]
				}
				walk(base, next, depth+1)
			}
		}
		walk(t, nil, 0)
	}

	// AddSubscription<TEvent, THandler>(): THandler handles TEvent, whether
	// or not it lists a handler interface.
	for _, sub := range subs {
		hs := byName[handlerName(sub.handler)]
		var pick []*msgType
		for _, h := range hs {
			if h.member == sub.member && len(h.params) == 0 {
				pick = append(pick, h)
			}
		}
		if len(pick) == 0 && len(hs) == 1 && len(hs[0].params) == 0 {
			pick = hs
		}
		for _, h := range pick {
			// The subscription names no interface: use the method the
			// class's own handler interface names, else Handle, else Consume.
			name := "Handle"
			for _, hd := range h.handles {
				if hd[2] != "" {
					name = hd[2]
					break
				}
			}
			own := methods[methodsKey(h.member, h.node.Path, h.node.Name)]
			target := handlerTarget(h.node, own, name)
			if target.ID == h.node.ID && name == "Handle" {
				target = handlerTarget(h.node, own, "Consume")
			}
			receivers[sub.key] = append(receivers[sub.key], msgReceiver{member: h.member, node: target, kind: parse.MsgKindEvent})
		}
	}

	links := map[[2]string]*msgLink{}
	for _, s := range sends {
		cands := sendTargets(receivers[s.key], s.member, s.via)
		if len(cands) == 0 {
			continue
		}
		for _, r := range cands {
			if r.member == s.member && r.node.ID == s.from.ID {
				continue
			}
			k := [2]string{members[s.member].name + "\x00" + string(s.from.ID), members[r.member].name + "\x00" + string(r.node.ID)}
			l := links[k]
			if l == nil {
				l = &msgLink{fromMember: s.member, toMember: r.member, from: s.from, to: r.node, messages: map[string]bool{}, via: map[string]bool{}}
				links[k] = l
			}
			if !l.messages[s.key] && r.kind == parse.MsgKindEvent && r.member != s.member {
				outer, _ := splitTypeKey(s.key)
				for _, t := range byName[outer] {
					if t.member == s.member {
						l.eventTypes = append(l.eventTypes, t.node)
					}
				}
			}
			l.messages[s.key] = true
			via := s.via
			if s.inherited != "" {
				via += ":inherited"
			}
			l.via[via] = true
		}
	}
	out := make([]*msgLink, 0, len(links))
	for _, l := range links {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].from.ID != out[j].from.ID {
			return out[i].from.ID < out[j].from.ID
		}
		return out[i].to.ID < out[j].to.ID
	})
	return out, len(receivers), nil
}

func (l *msgLink) props() map[string]string {
	return map[string]string{
		parse.PropProvenance: parse.ProvenanceInferred,
		"match":              PropMatchMessage,
		PropEventName:        joinSorted(l.messages),
		PropEventVia:         joinSorted(l.via),
	}
}

// resolveMessages writes the message links inside this repo and removes the
// ones a previous run made that no longer hold.
func (idx *Indexer) resolveMessages(log *slog.Logger) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	links, receivers, err := messageLinks([]msgMember{{store: idx.store}})
	if err != nil {
		return err
	}
	desired := map[graph.NodeID]map[graph.NodeID]bool{}
	for _, l := range links {
		if desired[l.from.ID] == nil {
			desired[l.from.ID] = map[graph.NodeID]bool{}
		}
		desired[l.from.ID][l.to.ID] = true
	}
	// Drop stale links from every node that can send: C# types and any
	// node with a msg_sends record.
	var candidates []graph.NodeID
	err = idx.store.ForEachNode(func(n graph.Node) bool {
		if n.Props[parse.PropMsgSends] != "" || (n.Kind == parse.KindType && strings.HasSuffix(n.Path, ".cs")) {
			candidates = append(candidates, n.ID)
		}
		return true
	})
	if err != nil {
		return err
	}
	for _, id := range candidates {
		existing, err := idx.store.OutEdges(id, parse.EdgeTriggers)
		if err != nil {
			return err
		}
		for _, e := range existing {
			if e.Props["match"] == PropMatchMessage && !desired[id][e.To] {
				if err := idx.store.DeleteEdge(id, e.To, parse.EdgeTriggers); err != nil {
					return err
				}
			}
		}
	}
	for _, l := range links {
		if err := idx.store.PutEdge(graph.Edge{From: l.from.ID, To: l.to.ID, Type: parse.EdgeTriggers, Props: l.props()}); err != nil {
			return err
		}
	}
	log.Info("index resolved messages", "handled_messages", receivers, "links", len(links))
	return nil
}

// LinkWorkspaceMessages writes the message links between members to the
// overlay (MediatR requests handled in a referenced project, notifications
// handled in several). Links inside one member are written by its own index.
func LinkWorkspaceMessages(members []WorkspaceMember, overlay graph.Store) (int, error) {
	if overlay == nil || len(members) < 2 {
		return 0, nil
	}
	ms := make([]msgMember, len(members))
	for i, m := range members {
		ms[i] = msgMember{name: m.Name, store: m.Store}
	}
	links, _, err := messageLinks(ms)
	if err != nil {
		return 0, err
	}
	w := overlayWriter{overlay: overlay}
	n := 0
	for _, l := range links {
		if l.fromMember == l.toMember {
			continue
		}
		added, err := w.put(l.from, l.to, parse.EdgeTriggers, l.props())
		if err != nil {
			return n, err
		}
		if added {
			n++
		}
		// The handler uses the sender's event type, so `affected` on that
		// type lists the handlers in other members.
		for _, et := range l.eventTypes {
			if _, err := w.put(l.to, et, parse.EdgeReferences, map[string]string{
				parse.PropProvenance: parse.ProvenanceInferred,
				"match":              PropMatchMessage,
			}); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func methodsKey(member int, path, recv string) string {
	return strconv.Itoa(member) + "\x00" + path + "\x00" + recv
}

// csMethodReceiver returns Recv from a method ID "method:path#Recv.Name(sig)".
func csMethodReceiver(n graph.Node) string {
	id := string(n.ID)
	i := strings.LastIndexByte(strings.SplitN(id, "(", 2)[0], '#')
	if i < 0 {
		return ""
	}
	rest := strings.SplitN(id[i+1:], "(", 2)[0]
	j := strings.LastIndexByte(rest, '.')
	if j <= 0 {
		return ""
	}
	return rest[:j]
}

// handlerTarget is the class's method that receives a message: the one
// named name ("" = Handle), or the class itself when it has none.
func handlerTarget(class graph.Node, own []graph.Node, name string) graph.Node {
	if name == "" {
		name = "Handle"
	}
	if ms := methodsNamed(own, name); len(ms) > 0 {
		return ms[0]
	}
	return class
}

func methodsNamed(ms []graph.Node, name string) []graph.Node {
	var out []graph.Node
	for _, m := range ms {
		if m.Name == name {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// splitTypeKey splits `A<B<C,D>,E>` into A and [B<C,D>, E].
func splitTypeKey(key string) (string, []string) {
	i := strings.IndexByte(key, '<')
	if i < 0 || !strings.HasSuffix(key, ">") {
		return key, nil
	}
	inner := key[i+1 : len(key)-1]
	var args []string
	depth, start := 0, 0
	for j, r := range inner {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, inner[start:j])
				start = j + 1
			}
		}
	}
	args = append(args, inner[start:])
	return key[:i], args
}

// typeKeyTokens splits a type key into identifiers and punctuation.
func typeKeyTokens(key string) []string {
	var out []string
	start := 0
	for j, r := range key {
		if r == '<' || r == '>' || r == ',' || r == '[' || r == ']' {
			if start < j {
				out = append(out, key[start:j])
			}
			out = append(out, string(r))
			start = j + 1
		}
	}
	if start < len(key) {
		out = append(out, key[start:])
	}
	return out
}

func substTypeKey(key string, subst map[string]string) string {
	if len(subst) == 0 {
		return key
	}
	toks := typeKeyTokens(key)
	for i, t := range toks {
		if v, ok := subst[t]; ok {
			toks[i] = v
		}
	}
	return strings.Join(toks, "")
}

func mentionsParam(key string, params []string) bool {
	for _, t := range typeKeyTokens(key) {
		for _, p := range params {
			if t == p {
				return true
			}
		}
	}
	return false
}

// handlerName returns the class name in a handler type key (`Ns.Handler` and
// generic arguments dropped).
func handlerName(key string) string {
	outer, _ := splitTypeKey(key)
	return outer
}

// sendTargets picks the receivers a send reaches by its kind: Send and
// CreateStream go to request handlers, and to those in the sender's own
// member when it has any; Publish goes to every event (notification)
// handler, as does constructing a message (`new E(...)`). A request handler
// never receives a Publish and an event handler never receives a Send.
func sendTargets(all []msgReceiver, member int, via string) []msgReceiver {
	want := parse.MsgKindRequest
	if via == parse.MsgViaPublish || via == parse.MsgViaNew {
		// Constructing a message publishes it only to event handlers.
		want = parse.MsgKindEvent
	}
	var cands, own []msgReceiver
	for _, r := range all {
		if r.kind != want {
			continue
		}
		cands = append(cands, r)
		if r.member == member {
			own = append(own, r)
		}
	}
	if want == parse.MsgKindRequest && len(own) > 0 {
		return own
	}
	return cands
}
