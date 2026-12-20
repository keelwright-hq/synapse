package bind

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

type putFunc func(fromRepo string, fromStore graph.Store, from graph.Node, toRepo string, to graph.Node, typ graph.EdgeType, match string) error

// isGRPCOp reports whether op comes from a .proto service.
func isGRPCOp(op operationRef) bool {
	return op.service != "" && op.node.Props["grpc_path"] != ""
}

// grpcKey identifies an RPC across copies of one .proto: the gRPC path
// /{package}.{Service}/{Method} is what goes on the wire.
func grpcKey(op operationRef) string {
	return op.node.Props["grpc_path"]
}

// isGRPCClientSymbol reports whether sym looks like a generated or hand-written
// gRPC client method rather than a server implementation: its type is named
// *Client or *Stub (C# Basket.BasketClient, Go basketClient, Java
// BasketBlockingStub), or its id lists a call-options parameter (C#
// CallOptions).
func isGRPCClientSymbol(n graph.Node) bool {
	if n.Kind == parse.KindMethod {
		recv := strings.ToLower(methodReceiver(n))
		if strings.HasSuffix(recv, "client") || strings.HasSuffix(recv, "stub") {
			return true
		}
	}
	// Parameter types are in the id after '#' for C#, Java and Kotlin; a Go
	// id has none, so a Go client is found by its *Client receiver only.
	id := string(n.ID)
	if i := strings.LastIndexByte(id, '#'); i >= 0 {
		id = id[i+1:]
	}
	return strings.Contains(id, "CallOption")
}

// methodReceiver returns the innermost type name of a method: from the node
// id ("method:path#Basket.BasketClient.GetBasket(...)" in C#, where Name is
// only "GetBasket"), else from a dotted Name ("basketClient.GetBasket").
func methodReceiver(n graph.Node) string {
	s := strings.SplitN(string(n.ID), "(", 2)[0]
	if i := strings.LastIndexByte(s, '#'); i >= 0 {
		s = s[i+1:]
	} else {
		s = n.Name
	}
	j := strings.LastIndexByte(s, '.')
	if j <= 0 {
		return ""
	}
	s = s[:j]
	if k := strings.LastIndexByte(s, '.'); k >= 0 {
		s = s[k+1:]
	}
	return s
}

// grpcMatch is one symbol whose name matches an RPC in one .proto copy.
type grpcMatch struct {
	sym    symbolRef
	op     operationRef
	client bool
}

func grpcNameMatches(grpcOps []operationRef, syms []symbolRef) []grpcMatch {
	var out []grpcMatch
	for _, op := range grpcOps {
		wants := operationNameFolds(op)
		for _, sym := range syms {
			if foldMatches(sym.fold, wants) {
				out = append(out, grpcMatch{sym: sym, op: op, client: isGRPCClientSymbol(sym.node)})
			}
		}
	}
	return out
}

// grpcTargets picks the copies of one RPC that a client in fromRepo consumes:
// the copies in members that serve it; else the copy in fromRepo itself; else
// every copy.
func grpcTargets(copies []operationRef, fromRepo string, served map[string]bool) []operationRef {
	var out []operationRef
	for _, op := range copies {
		if served[op.repo] {
			out = append(out, op)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, op := range copies {
		if op.repo == fromRepo {
			out = append(out, op)
		}
	}
	if len(out) > 0 {
		return out
	}
	return copies
}

// grpcPathTargets filters the operations one path literal names: gRPC copies
// go through grpcTargets, other operations pass through.
func grpcPathTargets(ops []operationRef, fromRepo string, served map[string]map[string]bool) []operationRef {
	var out []operationRef
	copies := map[string][]operationRef{}
	var keys []string
	for _, op := range ops {
		if !isGRPCOp(op) {
			out = append(out, op)
			continue
		}
		k := grpcKey(op)
		if _, ok := copies[k]; !ok {
			keys = append(keys, k)
		}
		copies[k] = append(copies[k], op)
	}
	for _, k := range keys {
		out = append(out, grpcTargets(copies[k], fromRepo, served[k])...)
	}
	return out
}

// bindGRPCByName binds symbols to .proto RPCs by name. A .proto is often
// copied into each client (eShop's ClientApp keeps its own basket.proto), so
// matching every copy would link a server to a client's copy. Instead:
//   - a server-side symbol implements the copy in its own member, and nothing
//     in other members (another member's copy is not a service it calls);
//   - a client symbol (*Client, *Stub, call options) never implements; it
//     consumes the copies whose member serves the RPC, else its own copy,
//     else every copy.
//
// It returns, per gRPC path, the members whose own copy has a server-side
// implementation.
func bindGRPCByName(grpcOps []operationRef, syms []symbolRef, put putFunc) (map[string]map[string]bool, error) {
	matches := grpcNameMatches(grpcOps, syms)
	served := map[string]map[string]bool{}
	copies := map[string][]operationRef{}
	for _, op := range grpcOps {
		copies[grpcKey(op)] = append(copies[grpcKey(op)], op)
	}
	for _, m := range matches {
		if m.client || m.sym.repo != m.op.repo {
			continue
		}
		k := grpcKey(m.op)
		if served[k] == nil {
			served[k] = map[string]bool{}
		}
		served[k][m.op.repo] = true
		if err := put(m.sym.repo, m.sym.store, m.sym.node, m.op.repo, m.op.node, parse.EdgeImplements, MatchOperationID); err != nil {
			return nil, err
		}
	}
	type symKey struct {
		repo string
		id   graph.NodeID
		rpc  string
	}
	done := map[symKey]bool{}
	for _, m := range matches {
		if !m.client {
			continue
		}
		k := grpcKey(m.op)
		sk := symKey{repo: m.sym.repo, id: m.sym.node.ID, rpc: k}
		if done[sk] {
			continue
		}
		done[sk] = true
		for _, op := range grpcTargets(copies[k], m.sym.repo, served[k]) {
			if err := put(m.sym.repo, m.sym.store, m.sym.node, op.repo, op.node, parse.EdgeConsumes, MatchOperationID); err != nil {
				return nil, err
			}
		}
	}
	return served, nil
}
