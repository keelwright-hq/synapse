package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// Client and server in one repo: the client call gets a calls edge to the
// server override, labelled match=grpc.
func TestIndexerCSharpGRPCSameRepo(t *testing.T) {
	root := t.TempDir()
	for rel, src := range map[string]string{
		"greet.proto": `syntax = "proto3";
package greet;
service Greeter { rpc SayHello(HelloRequest) returns (HelloReply); }
message HelloRequest {}
message HelloReply {}`,
		"Server.cs": `public class GreeterService : Greeter.GreeterBase {
    public override Task<HelloReply> SayHello(HelloRequest r, ServerCallContext c) => null;
    public Task<HelloReply> Unrelated() => null;
}`,
		"Client.cs": `public class Caller {
    private readonly Greeter.GreeterClient _client;
    public async Task Run() { await _client.SayHelloAsync(new HelloRequest()); }
}`,
	} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{}); err != nil {
		t.Fatal(err)
	}
	es, err := store.OutEdges("method:Client.cs#Caller.Run()", "calls")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range es {
		if e.To == "method:Server.cs#GreeterService.SayHello(HelloRequest,ServerCallContext)" {
			found = e.Props["match"] == "grpc" && e.Props["rpc"] == "Greeter.SayHello"
		}
	}
	if !found {
		t.Errorf("Caller.Run calls %+v, want GreeterService.SayHello with match=grpc", es)
	}
}

// A client name is in scope only after its declaration and inside its
// block; a local function parameter of another type shadows a client field.
func TestIndexerCSharpGRPCScopes(t *testing.T) {
	root := t.TempDir()
	for rel, src := range map[string]string{
		"greet.proto": `syntax = "proto3";
package greet;
service Greeter { rpc SayHello(HelloRequest) returns (HelloReply); }
message HelloRequest {}
message HelloReply {}`,
		"Server.cs": `public class GreeterService : Greeter.GreeterBase {
    public override Task<HelloReply> SayHello(HelloRequest r, ServerCallContext c) => null;
}`,
		"Client.cs": `public class Caller {
    private readonly Greeter.GreeterClient client;
    public void Ok() { Greeter.GreeterClient g = null; g.SayHelloAsync(null); }
    public void Field() { client.SayHelloAsync(null); }
    public void OrderMatters() { h.SayHelloAsync(null); Greeter.GreeterClient h = null; }
    public void BlockScope() { { Greeter.GreeterClient g = null; } g.SayHelloAsync(null); }
    public void Shadowed() { void Inner(Other client) { client.SayHelloAsync(null); } Inner(null); }
    public void LambdaShadow() { Run(client => client.SayHelloAsync(null)); }
}`,
	} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{}); err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]bool{
		"Ok": true, "Field": true, "OrderMatters": false, "BlockScope": false, "Shadowed": false, "LambdaShadow": false,
	} {
		es, err := store.OutEdges(graph.NodeID("method:Client.cs#Caller."+method+"()"), "calls")
		if err != nil {
			t.Fatal(err)
		}
		got := false
		for _, e := range es {
			if e.Props["match"] == "grpc" {
				got = true
			}
		}
		if got != want {
			t.Errorf("Caller.%s grpc link = %v, want %v (%+v)", method, got, want, es)
		}
	}
}

// Removing a method's last client call removes its gRPC edge on re-index.
func TestIndexerCSharpGRPCStaleEdge(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("greet.proto", `syntax = "proto3";
service Greeter { rpc SayHello(HelloRequest) returns (HelloReply); }
message HelloRequest {}
message HelloReply {}`)
	write("Server.cs", `public class GreeterService : Greeter.GreeterBase {
    public override Task<HelloReply> SayHello(HelloRequest r, ServerCallContext c) => null;
}`)
	write("Client.cs", `public class Caller {
    private readonly Greeter.GreeterClient client;
    public void Run() { client.SayHelloAsync(null); }
}`)
	store := memory.New()
	links := func() int {
		t.Helper()
		if _, err := index.New(store).Run(root, index.Options{}); err != nil {
			t.Fatal(err)
		}
		es, err := store.OutEdges("method:Client.cs#Caller.Run()", "calls")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range es {
			if e.Props["match"] == "grpc" {
				n++
			}
		}
		return n
	}
	if n := links(); n != 1 {
		t.Fatalf("before: %d grpc edges, want 1", n)
	}
	write("Client.cs", `public class Caller {
    private readonly Greeter.GreeterClient client;
    public void Run() { }
}`)
	if n := links(); n != 0 {
		t.Errorf("after removing the call: %d grpc edges, want 0", n)
	}
}
