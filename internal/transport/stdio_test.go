// The tests in this file check that the stdio client and server carry requests and replies as one JSON line each, as SPEC.md says.
package transport_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// TestMain lets the test binary serve as a fake leaf child, when a stdio test starts it with fakeleaf.Command.
// It also serves as a broken child, when a stdio test starts it with brokenChild.
func TestMain(m *testing.M) {
	fakeleaf.ServeIfChild()
	serveIfBrokenChild()
	os.Exit(m.Run())
}

// brokenEnv is the variable that names the way a broken child breaks the protocol.
const brokenEnv = "SCTX_TRANSPORT_BROKEN"

// The ways a broken child breaks the protocol, as values of brokenEnv.
const (
	// crashOnCall serves twoTools and exits at its first call request without a reply.
	crashOnCall = "crash-on-call"
	// longLine answers each request with one line of 8 MiB + 1 byte.
	longLine = "long-line"
	// showEnv answers each request with a call result whose content is the child's environment, sorted.
	showEnv = "show-env"
	// stderrLines writes the lines "one" and "two" to stderr and then serves twoTools.
	stderrLines = "stderr-lines"
)

// serveIfBrokenChild serves stdin and stdout in the way that brokenEnv names, and exits, and returns at once when brokenEnv is unset.
func serveIfBrokenChild() {
	mode, found := os.LookupEnv(brokenEnv)
	if !found {
		return
	}
	handler := protocol.HandlerFunc(twoTools.Handle)
	switch mode {
	case crashOnCall:
		handler = func(ctx context.Context, req protocol.Request) protocol.Reply {
			if req.Op == protocol.OpCall {
				os.Exit(1)
			}
			return twoTools.Handle(ctx, req)
		}
	case longLine:
		handler = func(context.Context, protocol.Request) protocol.Reply {
			_, _ = os.Stdout.WriteString(strings.Repeat("x", protocol.MaxReplyBytes+1) + "\n")
			// The child waits for the client to kill it, so the reply never comes.
			time.Sleep(time.Hour)
			return protocol.Reply{}
		}
	case showEnv:
		handler = func(_ context.Context, req protocol.Request) protocol.Reply {
			env := os.Environ()
			slices.Sort(env)
			content, _ := json.Marshal(env)
			return protocol.Success(req, protocol.CallResult{Content: content})
		}
	case stderrLines:
		_, _ = os.Stderr.WriteString("one\ntwo\n")
	}
	_ = transport.ServeStdio(context.Background(), handler, os.Stdin, os.Stdout)
	os.Exit(0)
}

// startBrokenChild returns a client for the test binary as a child that breaks the protocol in the way mode names.
// The child gets the extra environment entries env, and its stderr goes to stderr. The client closes when the test ends.
func startBrokenChild(t *testing.T, mode string, env []string, stderr io.Writer) *transport.StdioClient {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := transport.NewStdioClient(transport.StdioMount{
		Command: []string{binary, "-test.run=^$"},
		Env:     append([]string{brokenEnv + "=" + mode}, env...),
		Stderr:  stderr,
		Name:    "broken",
	})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// call returns the request that calls path, with the id 8.
func call(path string) protocol.Request {
	return protocol.Request{Version: "1", ID: "8", Op: protocol.OpCall, Params: json.RawMessage(`{"path":"` + path + `"}`)}
}

// failureOf returns the error of reply, and fails the test when reply is a success.
func failureOf(t *testing.T, reply protocol.Reply) *protocol.Error {
	t.Helper()
	if reply.OK || reply.Error == nil {
		t.Fatalf("reply = %+v, want a failure", reply)
	}
	return reply.Error
}

// The restart rule: a crash fails the open request with unavailable, and the client starts no child within 5 s of the crash.
func TestStdioClientRestartsACrashedChildAfter5Seconds(t *testing.T) {
	t.Parallel()
	client := startBrokenChild(t, crashOnCall, nil, io.Discard)

	crashed := failureOf(t, client.Handle(context.Background(), call("a")))
	early := failureOf(t, client.Handle(context.Background(), describe("a")))
	time.Sleep(5 * time.Second)
	late := client.Handle(context.Background(), describe("a"))

	if crashed.Kind != protocol.KindUnavailable {
		t.Errorf("the call that crashed the child: kind %s, want unavailable", crashed.Kind)
	}
	if early.Kind != protocol.KindUnavailable || !strings.Contains(early.Message, "restarting") {
		t.Errorf("a describe at once after the crash: kind %s and message %q, want unavailable and restarting", early.Kind, early.Message)
	}
	if !late.OK {
		t.Errorf("a describe 5 s after the crash: %+v, want a success", late.Error)
	}
}

func TestStdioClientFailsALineOver8MiBWithTooLarge(t *testing.T) {
	client := startBrokenChild(t, longLine, nil, io.Discard)

	got := failureOf(t, client.Handle(context.Background(), describe("a")))

	if got.Kind != protocol.KindTooLarge {
		t.Errorf("kind %s, want too_large", got.Kind)
	}
}

func TestStdioClientGivesTheChildOnlyFourLibraryVariablesAndTheMountEnv(t *testing.T) {
	home, tmp := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmp)
	t.Setenv("LANG", "C.UTF-8")
	t.Setenv("SCTX_OTHER_TOKEN", "must-not-reach-the-child")
	client := startBrokenChild(t, showEnv, []string{"OFF_KEY=k"}, io.Discard)

	var result protocol.CallResult
	if err := client.Handle(context.Background(), call("a")).Decode(&result); err != nil {
		t.Fatal(err)
	}

	want := []string{"HOME=" + home, "LANG=C.UTF-8", "OFF_KEY=k", "PATH=" + os.Getenv("PATH"), brokenEnv + "=" + showEnv, "TMPDIR=" + tmp}
	slices.Sort(want)
	var got []string
	if err := json.Unmarshal(result.Content, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("child environment = %q, want %q", got, want)
	}
}

func TestStdioClientPrefixesEachStderrLineWithTheMountName(t *testing.T) {
	var stderr syncBuffer
	client := startBrokenChild(t, stderrLines, nil, &stderr)

	if reply := client.Handle(context.Background(), describe("a")); !reply.OK {
		t.Fatal(reply.Error)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	if want := "[broken] one\n[broken] two\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// syncBuffer is a strings.Builder that the child's stderr copier and the test can use at the same time.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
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
