package index

import (
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// MatchGRPC is the "match" value of a calls edge from a C# gRPC client call
// to the server method that implements the RPC.
const MatchGRPC = "grpc"

type grpcStore struct {
	name  string
	store graph.Store
}

type grpcLink struct {
	fromMember, toMember int
	from, to             graph.Node
	rpc                  string
}

// grpcLinks links calls on generated C# gRPC clients (`client.DeleteBasketAsync(req)`
// on a `Basket.BasketClient`) to the server method that overrides the RPC
// (`override DeleteBasket` in a class deriving `Basket.BasketBase`). A link
// needs a .proto service of that name with that RPC in one of the stores, so
// a *Client type that is not a gRPC client links nothing. It also returns the
// number of RPCs declared in those .proto files.
func grpcLinks(stores []grpcStore) ([]grpcLink, int, error) {
	rpcs := map[string]bool{}     // "Service.Rpc" declared in a .proto
	servers := map[string][]int{} // "Service" -> indexes into types
	var types []struct {
		member int
		node   graph.Node
	}
	methods := map[string][]graph.Node{} // member\x00path\x00recv\x00name
	type call struct {
		member   int
		from     graph.Node
		svc, rpc string
	}
	var calls []call
	for mi, s := range stores {
		err := s.store.ForEachNode(func(n graph.Node) bool {
			switch n.Kind {
			case parse.KindOperation:
				if svc, op := n.Props["service"], n.Props["operation_id"]; svc != "" && op != "" && n.Props["grpc_path"] != "" {
					rpcs[svc+"."+op] = true
				}
			case parse.KindType:
				if strings.HasSuffix(n.Path, ".cs") {
					for _, st := range strings.Split(n.Props[parse.PropSupertypes], ",") {
						st = parse.TypeLeaf(strings.TrimSpace(st))
						if strings.HasSuffix(st, "Base") && len(st) > len("Base") {
							types = append(types, struct {
								member int
								node   graph.Node
							}{mi, n})
							servers[strings.TrimSuffix(st, "Base")] = append(servers[strings.TrimSuffix(st, "Base")], len(types)-1)
						}
					}
				}
			case parse.KindMethod:
				if recv := grpcMethodReceiver(n.ID); recv != "" {
					k := grpcMethodKey(mi, n.Path, recv, n.Name)
					methods[k] = append(methods[k], n)
				}
			}
			for _, rec := range parse.DecodeRecords(n.Props[parse.PropGRPCCalls]) {
				if len(rec) >= 2 && rec[0] != "" && rec[1] != "" {
					calls = append(calls, call{member: mi, from: n, svc: rec[0], rpc: rec[1]})
				}
			}
			return true
		})
		if err != nil {
			return nil, 0, err
		}
	}

	seen := map[[2]string]bool{}
	var out []grpcLink
	for _, c := range calls {
		if !rpcs[c.svc+"."+c.rpc] {
			continue
		}
		for _, ti := range servers[c.svc] {
			t := types[ti]
			for _, m := range methods[grpcMethodKey(t.member, t.node.Path, t.node.Name, c.rpc)] {
				if !containsString(strings.Split(m.Props[parse.PropModifiers], ","), "override") {
					continue
				}
				k := [2]string{stores[c.member].name + "\x00" + string(c.from.ID), stores[t.member].name + "\x00" + string(m.ID)}
				if seen[k] {
					continue
				}
				seen[k] = true
				out = append(out, grpcLink{fromMember: c.member, toMember: t.member, from: c.from, to: m, rpc: c.svc + "." + c.rpc})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].from.ID != out[j].from.ID {
			return out[i].from.ID < out[j].from.ID
		}
		return out[i].to.ID < out[j].to.ID
	})
	return out, len(rpcs), nil
}

func (l grpcLink) props() map[string]string {
	return map[string]string{
		parse.PropProvenance: parse.ProvenanceInferred,
		"match":              MatchGRPC,
		"rpc":                l.rpc,
	}
}

// resolveGRPC writes the gRPC links inside this repo (client and server in
// one project) and removes stale ones.
func (idx *Indexer) resolveGRPC(log *slog.Logger) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	links, rpcs, err := grpcLinks([]grpcStore{{store: idx.store}})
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
	var callers []graph.NodeID
	err = idx.store.ForEachNode(func(n graph.Node) bool {
		if n.Props[parse.PropGRPCCalls] != "" {
			callers = append(callers, n.ID)
		}
		return true
	})
	if err != nil {
		return err
	}
	for _, id := range callers {
		existing, err := idx.store.OutEdges(id, parse.EdgeCalls)
		if err != nil {
			return err
		}
		for _, e := range existing {
			if e.Props["match"] == MatchGRPC && !desired[id][e.To] {
				if err := idx.store.DeleteEdge(id, e.To, parse.EdgeCalls); err != nil {
					return err
				}
			}
		}
	}
	for _, l := range links {
		if err := idx.store.PutEdge(graph.Edge{From: l.from.ID, To: l.to.ID, Type: parse.EdgeCalls, Props: l.props()}); err != nil {
			return err
		}
	}
	if len(callers) > 0 {
		// Before the .proto check, any receiver whose type ends in Client
		// counts, so a repo without gRPC would look like one that failed to
		// link: say why there are no links.
		attrs := []any{"client_type_callers", len(callers), "proto_rpcs", rpcs, "links", len(links)}
		if rpcs == 0 {
			attrs = append(attrs, "note", "no .proto service indexed in this repo; callers are uses of any *Client type")
		}
		log.Info("index resolved grpc", attrs...)
	}
	return nil
}

// LinkWorkspaceGRPC writes gRPC client-to-server links between members to
// the overlay.
func LinkWorkspaceGRPC(members []WorkspaceMember, overlay graph.Store) (int, error) {
	if overlay == nil || len(members) < 2 {
		return 0, nil
	}
	ss := make([]grpcStore, len(members))
	for i, m := range members {
		ss[i] = grpcStore{name: m.Name, store: m.Store}
	}
	links, _, err := grpcLinks(ss)
	if err != nil {
		return 0, err
	}
	w := overlayWriter{overlay: overlay}
	n := 0
	for _, l := range links {
		if l.fromMember == l.toMember {
			continue
		}
		added, err := w.put(l.from, l.to, parse.EdgeCalls, l.props())
		if err != nil {
			return n, err
		}
		if added {
			n++
		}
	}
	return n, nil
}

func grpcMethodKey(member int, path, recv, name string) string {
	return strings.Join([]string{strconv.Itoa(member), path, recv, name}, "\x00")
}

// grpcMethodReceiver returns Recv from a method ID "method:path#Recv.Name(sig)".
func grpcMethodReceiver(id graph.NodeID) string {
	s := strings.SplitN(string(id), "(", 2)[0]
	i := strings.LastIndexByte(s, '#')
	if i < 0 {
		return ""
	}
	s = s[i+1:]
	j := strings.LastIndexByte(s, '.')
	if j <= 0 {
		return ""
	}
	return s[:j]
}
