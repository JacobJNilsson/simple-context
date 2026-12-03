// The tests in this file check that the stdio client and server carry requests and replies as one JSON line each, as SPEC.md says.
package transport_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// TestMain lets the test binary serve as a fake leaf child, when a stdio test starts it with fakeleaf.Command.
func TestMain(m *testing.M) {
	fakeleaf.ServeIfChild()
	os.Exit(m.Run())
}

// twoTools is a leaf with the tools a and b, and it waits 100 ms before each reply, so two requests are open at the same time.
var twoTools = fakeleaf.Leaf{
	Name:  "two",
	Tools: []fakeleaf.Tool{{Name: "a", Title: "A"}, {Name: "b", Title: "B"}},
	Delay: 100 * time.Millisecond,
}

// startChild returns a client for a child process that serves leaf, and closes it when the test ends.
func startChild(t *testing.T, leaf fakeleaf.Leaf) *transport.StdioClient {
	t.Helper()
	command, env := fakeleaf.Command(t, leaf)
	client := transport.NewStdioClient(transport.StdioMount{Command: command, Env: env, Stderr: io.Discard, Name: leaf.Name})
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	return client
}

// describe returns the request that describes path, with the id 7.
func describe(path string) protocol.Request {
	return protocol.Request{Version: "1", ID: "7", Op: protocol.OpDescribe, Params: json.RawMessage(`{"path":"` + path + `"}`)}
}

func TestStdioClientDescribesThroughAChild(t *testing.T) {
	client := startChild(t, twoTools)

	reply := client.Handle(context.Background(), describe("a"))

	var got protocol.Description
	if err := reply.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if reply.ID != "7" || got.ID != "a" || got.Title != "A" {
		t.Errorf("reply id %q, description id %q and title %q, want 7, a and A", reply.ID, got.ID, got.Title)
	}
}

// Both requests carry the id 7, so only the client's own wire ids can tell their replies apart.
func TestStdioClientMatchesConcurrentRepliesWithTheSameID(t *testing.T) {
	client := startChild(t, twoTools)
	paths := []string{"a", "b"}
	replies := make([]protocol.Reply, len(paths))
	var wg sync.WaitGroup

	for i, path := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			replies[i] = client.Handle(context.Background(), describe(path))
		}()
	}
	wg.Wait()

	for i, path := range paths {
		var got protocol.Description
		if err := replies[i].Decode(&got); err != nil {
			t.Fatal(err)
		}
		if replies[i].ID != "7" || got.ID != path {
			t.Errorf("reply %d: id %q, description id %q, want 7 and %s", i, replies[i].ID, got.ID, path)
		}
	}
}

// The server writes the reply to a refused line before it reads the next line, so the replies come in the order of the lines.
func TestServeStdioRefusesALineAndGoesOn(t *testing.T) {
	notFound := `{"sctx":"1","id":"7","ok":false,"error":{"kind":"not_found","message":"no tool named \"zz\"","path":"zz"}}` + "\n"
	cases := []struct{ name, line, wantReply string }{
		{
			"a line that is not JSON", "not json\n",
			`{"sctx":"1","id":"","ok":false,"error":{"kind":"bad_request","message":"the line must be a JSON request envelope"}}` + "\n",
		},
		{
			"a line of 1 MiB + 1 byte", strings.Repeat("x", protocol.MaxRequestBytes+1) + "\n",
			`{"sctx":"1","id":"","ok":false,"error":{"kind":"too_large","message":"the request is larger than 1048576 bytes"}}` + "\n",
		},
	}
	for _, c := range cases {
		in := strings.NewReader(c.line + `{"sctx":"1","id":"7","op":"describe","params":{"path":"zz"}}` + "\n")
		var out strings.Builder

		err := transport.ServeStdio(context.Background(), fakeleaf.Leaf{Name: "empty"}, in, &out)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if want := c.wantReply + notFound; out.String() != want {
			t.Errorf("%s: output =\n%.300s\nwant\n%s", c.name, out.String(), want)
		}
	}
}
