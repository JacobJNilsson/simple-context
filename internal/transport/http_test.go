// The tests in this file check the HTTP handler's status table and the client's rules from SPEC.md.
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// describeLeaf answers every request with the description of a tool named echo.
var describeLeaf = protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
	return protocol.Success(req, protocol.Description{Kind: "tool", ID: "echo", Title: "Echo"})
})

// describeEcho is the request that every client test sends.
var describeEcho = protocol.Request{Version: "1", ID: "7", Op: protocol.OpDescribe, Params: json.RawMessage(`{"path":"echo"}`)}

// serve starts a test server with handler, and returns a client for it that sends token.
func serve(t *testing.T, handler http.Handler, token string) *HTTPClient {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewHTTPClient(server.URL+"/sctx", token)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// wantKind fails the test when reply is not an error of kind want.
func wantKind(t *testing.T, reply protocol.Reply, want protocol.Kind) {
	t.Helper()
	if reply.OK || reply.Error == nil || reply.Error.Kind != want {
		t.Fatalf("reply = %+v, error %+v, want kind %s", reply, reply.Error, want)
	}
}

func TestHTTPRoundTrip(t *testing.T) {
	cases := []struct{ token, wantAuth string }{{"agent-token", "Bearer agent-token"}, {"", ""}}
	for _, c := range cases {
		auth := make(chan string, 1)
		client := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth <- r.Header.Get("Authorization")
			HTTPHandler(describeLeaf, nil).ServeHTTP(w, r)
		}), c.token)

		reply := client.Handle(context.Background(), describeEcho)

		var got protocol.Description
		if err := reply.Decode(&got); err != nil {
			t.Fatal(err)
		}
		if gotAuth := <-auth; reply.ID != "7" || got.ID != "echo" || gotAuth != c.wantAuth {
			t.Errorf("reply id %q, description id %q, Authorization %q, want 7, echo and %q", reply.ID, got.ID, gotAuth, c.wantAuth)
		}
	}
}

func TestHTTPHandlerStatus(t *testing.T) {
	valid := `{"sctx":"1","id":"7","op":"describe","params":{"path":"echo"}}`
	agent := []string{"agent-token"}
	cases := []struct {
		name, method, auth, body string
		tokens                   []string
		wantStatus               int
		wantKind                 protocol.Kind
	}{
		{"a valid token passes", "POST", "Bearer agent-token", valid, agent, 200, ""},
		{"the second token passes", "POST", "Bearer agent-token", valid, []string{"other", "agent-token"}, 200, ""},
		{"no token on an open handler passes", "POST", "", valid, nil, 200, ""},
		{"a wrong token fails", "POST", "Bearer wrong", valid, agent, 401, protocol.KindUnauthorized},
		{"a missing token fails", "POST", "", valid, agent, 401, protocol.KindUnauthorized},
		{"a token without Bearer fails", "POST", "agent-token", valid, agent, 401, protocol.KindUnauthorized},
		{"a body over 1 MiB fails", "POST", "", strings.Repeat(" ", protocol.MaxRequestBytes+1), nil, 413, protocol.KindTooLarge},
		{"a body that is not JSON fails", "POST", "", "describe echo", nil, 400, protocol.KindBadRequest},
		{"a JSON body that is not an object fails", "POST", "", "null", nil, 400, protocol.KindBadRequest},
		{"a GET fails", "GET", "", "", nil, 405, protocol.KindBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			httpReq := httptest.NewRequest(c.method, "/sctx", strings.NewReader(c.body))
			httpReq.Header.Set("Authorization", c.auth)
			recorder := httptest.NewRecorder()

			HTTPHandler(describeLeaf, c.tokens).ServeHTTP(recorder, httpReq)

			var reply protocol.Reply
			if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
				t.Fatalf("body %q is not a reply envelope: %v", recorder.Body.String(), err)
			}
			if recorder.Code != c.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, c.wantStatus)
			}
			if c.wantKind == "" && !reply.OK {
				t.Errorf("reply error = %+v, want ok", reply.Error)
			}
			if c.wantKind != "" {
				wantKind(t, reply, c.wantKind)
			}
		})
	}
}

func TestHTTPClientErrorKinds(t *testing.T) {
	cases := []struct {
		name     string
		handler  http.HandlerFunc
		wantKind protocol.Kind
		// wantText is a part of the error message, and is empty when the case checks only the kind.
		wantText string
	}{
		{"an envelope with status 401 keeps its kind", HTTPHandler(describeLeaf, []string{"other"}).ServeHTTP, protocol.KindUnauthorized, ""},
		{"status 502 without an envelope is unavailable", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "<html>proxy down</html>", http.StatusBadGateway)
		}, protocol.KindUnavailable, "502 Bad Gateway"},
		{"status 200 without an envelope is a bad reply", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html>hello</html>"))
		}, protocol.KindBadReply, ""},
		{"a reply over 8 MiB is too large", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat(" ", protocol.MaxReplyBytes+1)))
		}, protocol.KindTooLarge, ""},
		{"a reply after timeout_ms is a timeout", HTTPHandler(protocol.HandlerFunc(func(ctx context.Context, req protocol.Request) protocol.Reply {
			<-ctx.Done()
			return protocol.Success(req, nil)
		}), nil).ServeHTTP, protocol.KindTimeout, ""},
		{"a redirect is not followed", http.RedirectHandler("/elsewhere", http.StatusTemporaryRedirect).ServeHTTP, protocol.KindUnavailable, "follows no redirect"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := serve(t, c.handler, "agent-token")
			req := describeEcho
			req.TimeoutMS = 500

			reply := client.Handle(context.Background(), req)

			wantKind(t, reply, c.wantKind)
			if !strings.Contains(reply.Error.Message, c.wantText) {
				t.Errorf("message = %q, want it to hold %q", reply.Error.Message, c.wantText)
			}
		})
	}
}

func TestHTTPClientErrorHidesURLSecrets(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closedAddr := closed.Listener.Addr().String()
	closed.Close()
	client, err := NewHTTPClient("http://user:pass-word@"+closedAddr+"/sctx?key=query-key", "")
	if err != nil {
		t.Fatal(err)
	}

	reply := client.Handle(context.Background(), describeEcho)

	wantKind(t, reply, protocol.KindUnavailable)
	if !strings.Contains(reply.Error.Message, "http://"+closedAddr+"/sctx:") {
		t.Errorf("message %q does not name the URL without userinfo and query", reply.Error.Message)
	}
	if strings.Contains(reply.Error.Message, "pass-word") || strings.Contains(reply.Error.Message, "query-key") {
		t.Errorf("message %q holds a secret of the URL", reply.Error.Message)
	}
}

func TestHTTPClientOverUnixSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "sctx.sock")
	var config net.ListenConfig
	listener, err := config.Listen(context.Background(), "unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("this sandbox refuses Unix sockets:", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: HTTPHandler(describeLeaf, nil)}}
	server.Start()
	defer server.Close()
	client, err := NewHTTPClient("unix://"+socket, "")
	if err != nil {
		t.Fatal(err)
	}

	reply := client.Handle(context.Background(), describeEcho)

	var got protocol.Description
	if err := reply.Decode(&got); err != nil {
		t.Fatal(err)
	}
}

func TestNewHTTPClientRefusesBadURL(t *testing.T) {
	for _, rawURL := range []string{"ftp://example.org/sctx", "https:///sctx", "unix://", "bad\x7f"} {
		if _, err := NewHTTPClient(rawURL, ""); err == nil {
			t.Errorf("NewHTTPClient(%q) gave no error", rawURL)
		}
	}
}
