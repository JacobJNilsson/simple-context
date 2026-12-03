package router

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// spyRouter returns a router named root whose only mount x stores each request it gets and answers it with not_found.
// The returned slice holds the requests that reached x, so a test can check what the router forwarded.
func spyRouter(t *testing.T) (*Router, *[]protocol.Request) {
	t.Helper()
	forwarded := &[]protocol.Request{}
	spy := protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
		*forwarded = append(*forwarded, req)
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindNotFound, Message: "no tool"})
	})
	return newRouter(t, "root", map[string]protocol.Handler{"x": spy}, Options{}), forwarded
}

// onlyForwarded returns the one request in forwarded, or fails the test when the mount got another number of requests.
func onlyForwarded(t *testing.T, forwarded []protocol.Request) protocol.Request {
	t.Helper()
	if len(forwarded) != 1 {
		t.Fatalf("the mount got %d requests, want 1", len(forwarded))
	}
	return forwarded[0]
}

func TestCallToolThroughThreeRoutersAddsEachHop(t *testing.T) {
	root := newFixture(t)

	var got protocol.CallResult
	err := root.Handle(context.Background(), callRequest(t, "a/b/c/tool")).Decode(&got)
	if err != nil {
		t.Fatal(err)
	}

	want := protocol.CallResult{
		Content: json.RawMessage(`{"answer":42}`),
		Source:  protocol.Source{URL: "https://example.org", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"},
		Via:     []string{"leaf-c", "lib-b", "lib-a", "lib-root"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("call a/b/c/tool = %+v, want %+v", got, want)
	}
}

func TestCallForwardsTheRestOfThePathAndTheArgs(t *testing.T) {
	r, forwarded := spyRouter(t)
	req, err := protocol.NewRequest(protocol.OpCall, protocol.CallParams{Path: "x/t", Args: json.RawMessage(`{"q":"oats"}`)})
	if err != nil {
		t.Fatal(err)
	}

	r.Handle(context.Background(), req)

	var got protocol.CallParams
	if err := json.Unmarshal(onlyForwarded(t, *forwarded).Params, &got); err != nil {
		t.Fatal(err)
	}
	if got.Path != "t" || string(got.Args) != `{"q":"oats"}` {
		t.Errorf("forwarded params = path %q and args %s, want t and {\"q\":\"oats\"}", got.Path, got.Args)
	}
}

func TestForwardedRequestCarriesRemainingTimeMinusMargin(t *testing.T) {
	r, forwarded := spyRouter(t)
	req := callRequest(t, "x/t")
	req.TimeoutMS = 5000

	r.Handle(context.Background(), req)

	// The 5000 ms minus the 200 ms margin give 4800 ms, less the few milliseconds the router itself takes.
	if got := onlyForwarded(t, *forwarded).TimeoutMS; got < 4700 || got > 4800 {
		t.Errorf("forwarded timeout_ms = %d, want 4700 to 4800", got)
	}
}

func TestLessTimeThanMarginGivesTimeoutWithoutForwarding(t *testing.T) {
	r, forwarded := spyRouter(t)
	req := callRequest(t, "x/t")
	req.TimeoutMS = 150

	got := replyError(t, r.Handle(context.Background(), req))

	if got.Kind != protocol.KindTimeout || got.Path != "x" {
		t.Errorf("error = %+v, want kind timeout and path x", got)
	}
	if len(*forwarded) != 0 {
		t.Errorf("the mount got %d requests, want 0", len(*forwarded))
	}
}
