package index_test

import (
	"os"
	"path/filepath"
	"testing"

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
