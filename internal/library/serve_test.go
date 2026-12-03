package library_test

// These tests check the listener rule of Serve.
// A Unix listener and an http listener on a loopback address ask for no token.
// An http listener on any other address asks for one of the client tokens, and Serve refuses to start without one.

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/library"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/secret"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// clientToken is the value of the client token env:TEST_CLIENT_TOKEN in these tests.
const clientToken = "c1ient-t0ken"

// freePort returns a TCP port that no listener holds at the time of the call.
func freePort(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// socketPath returns a path for a Unix socket that stays below the 108 bytes of a socket address.
func socketPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "s.sock")
}

// serveLeaf opens a library named name that mounts leaf as foods, and serves it on listen until the test ends.
// It returns stop, which stops Serve and returns what Serve wrote to stderr. The test skips when the sandbox refuses Unix sockets.
func serveLeaf(t *testing.T, name string, leaf fakeleaf.Leaf, listen config.Listen) (stop func() string) {
	t.Helper()
	mount, vars := stdioMount(t, "foods", leaf)
	vars["TEST_CLIENT_TOKEN"] = clientToken
	lib := open(t, config.Config{Name: name, Mounts: []config.Mount{mount}}, vars)
	ctx, cancel := context.WithCancel(context.Background())
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- library.Serve(ctx, lib, listen, func(n string) string { return vars[n] }, &stderr) }()
	select {
	case err := <-done:
		cancel()
		if errors.Is(err, syscall.EPERM) {
			t.Skip("this sandbox refuses Unix sockets:", err)
		}
		t.Fatalf("Serve returned %v before the test ended", err)
	case <-time.After(100 * time.Millisecond):
	}
	stop = sync.OnceValue(func() string {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		return stderr.String()
	})
	t.Cleanup(func() { stop() })
	return stop
}

// describeAt sends describe "" to the library at url with token, and retries for 5 s while the listener is not up.
func describeAt(t *testing.T, url, token string) protocol.Reply {
	t.Helper()
	client, err := transport.NewHTTPClient(url, token)
	if err != nil {
		t.Fatal(err)
	}
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		reply := client.Handle(context.Background(), req)
		if reply.OK || reply.Error.Kind != protocol.KindUnavailable || time.Now().After(deadline) {
			return reply
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// clientTokens returns the one client token env:TEST_CLIENT_TOKEN, which serveLeaf resolves to clientToken.
func clientTokens(t *testing.T) []secret.Ref {
	t.Helper()
	ref, err := secret.ParseRef("env:TEST_CLIENT_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	return []secret.Ref{ref}
}

func TestServeRefusesANonLoopbackListenerWithoutClientTokens(t *testing.T) {
	lib := open(t, config.Config{Name: "local"}, nil)

	err := library.Serve(context.Background(), lib, config.Listen{HTTP: "0.0.0.0:" + freePort(t)}, func(string) string { return "" }, &bytes.Buffer{})

	var keyErr *library.KeyError
	if !errors.As(err, &keyErr) || keyErr.Key != "listen.client_tokens" {
		t.Errorf("Serve error = %v, want a KeyError for listen.client_tokens", err)
	}
}

// TestServeAsksNoTokenOnLoopbackOrUnix checks that both listeners answer without a token while client_tokens is set.
func TestServeAsksNoTokenOnLoopbackOrUnix(t *testing.T) {
	addr := "127.0.0.1:" + freePort(t)
	socket := socketPath(t)
	listen := config.Listen{HTTP: addr, Unix: socket, ClientTokens: clientTokens(t)}

	stop := serveLeaf(t, "local", fakeleaf.Leaf{Name: "hello"}, listen)

	for _, url := range []string{"http://" + addr + "/sctx", "unix://" + socket} {
		if reply := describeAt(t, url, ""); !reply.OK {
			t.Errorf("describe at %s without a token = %+v, want success", url, reply.Error)
		}
	}
	wantWarning := "sctx: listen.client_tokens is unused, because no listener asks for a token.\n"
	if stderr := stop(); stderr != wantWarning {
		t.Errorf("stderr = %q, want %q", stderr, wantWarning)
	}
}

func TestServeAsksATokenOnANonLoopbackListener(t *testing.T) {
	port := freePort(t)
	listen := config.Listen{HTTP: "0.0.0.0:" + port, ClientTokens: clientTokens(t)}
	url := "http://127.0.0.1:" + port + "/sctx"

	stop := serveLeaf(t, "local", fakeleaf.Leaf{Name: "hello"}, listen)

	if reply := describeAt(t, url, ""); reply.OK || reply.Error.Kind != protocol.KindUnauthorized {
		t.Errorf("describe without a token = %+v, want kind unauthorized", reply.Error)
	}
	if reply := describeAt(t, url, clientToken); !reply.OK {
		t.Errorf("describe with the client token = %+v, want success", reply.Error)
	}
	wantWarning := "sctx: listen.http 0.0.0.0:" + port + " has no TLS, so client tokens cross the network in clear text.\n"
	if stderr := stop(); stderr != wantWarning {
		t.Errorf("stderr = %q, want %q", stderr, wantWarning)
	}
}

func TestSocketHasMode0600(t *testing.T) {
	socket := socketPath(t)

	serveLeaf(t, "local", fakeleaf.Leaf{Name: "hello"}, config.Listen{Unix: socket})

	describeAt(t, "unix://"+socket, "")
	info, err := os.Stat(socket)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, want 0600", info.Mode().Perm())
	}
}

// TestCallThroughAUnixMountCarriesThreeHops checks that a library which mounts another library over its Unix socket adds its own hop.
// Library lib-a serves the leaf hello as foods on a socket, and library lib-b mounts lib-a as a.
func TestCallThroughAUnixMountCarriesThreeHops(t *testing.T) {
	socket := socketPath(t)
	leaf := fakeleaf.Leaf{Name: "hello", Tools: []fakeleaf.Tool{{Name: "echo", Content: []byte(`"hi"`), Source: source}}}
	serveLeaf(t, "lib-a", leaf, config.Listen{Unix: socket})
	describeAt(t, "unix://"+socket, "")
	b := open(t, config.Config{Name: "lib-b", Mounts: []config.Mount{{Name: "a", URL: "unix://" + socket, Enabled: true}}}, nil)
	req, err := protocol.NewRequest(protocol.OpCall, protocol.CallParams{Path: "a/foods/echo"})
	if err != nil {
		t.Fatal(err)
	}

	var result protocol.CallResult
	err = b.Handler.Handle(context.Background(), req).Decode(&result)

	if err != nil {
		t.Fatal(err)
	}
	wantVia := []string{"hello", "lib-a", "lib-b"}
	if string(result.Content) != `"hi"` || !reflect.DeepEqual(result.Via, wantVia) {
		t.Errorf("call gives content %s and via %q, want \"hi\" and %q", result.Content, result.Via, wantVia)
	}
}
