package router

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// newFixture builds the tree of section 10 of the plan and returns its root.
// Router lib-root mounts a, which is router lib-a, which mounts b, which is router lib-b.
// Router lib-b mounts c, which is the fake leaf leaf-c with the tool "tool".
// The describe tests send their requests to the root.
func newFixture(t *testing.T) *Router {
	t.Helper()
	leaf := fakeleaf.Leaf{Name: "leaf-c", Tools: []fakeleaf.Tool{{
		Name:    "tool",
		Title:   "Tool",
		Summary: "Does one thing.",
		Source:  protocol.Source{URL: "https://example.org", License: "CC0-1.0"},
	}}}
	libB := newRouter(t, "lib-b", map[string]protocol.Handler{"c": leaf}, Options{})
	libA := newRouter(t, "lib-a", map[string]protocol.Handler{"b": libB}, Options{})
	return newRouter(t, "lib-root", map[string]protocol.Handler{"a": libA}, Options{Description: "The root."})
}

// newRouter returns a router or fails the test.
func newRouter(t *testing.T, name string, mounts map[string]protocol.Handler, opts Options) *Router {
	t.Helper()
	r, err := New(name, mounts, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// describeRequest returns a describe request of path, as an agent sends it.
func describeRequest(t *testing.T, path string) protocol.Request {
	t.Helper()
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// replyError returns the error of reply, or fails the test when the reply is OK.
func replyError(t *testing.T, reply protocol.Reply) *protocol.Error {
	t.Helper()
	if reply.OK || reply.Error == nil {
		t.Fatalf("the reply is OK, want an error: %s", reply.Result)
	}
	return reply.Error
}

// decodeDescription returns the description in reply, or fails the test when the reply is an error.
func decodeDescription(t *testing.T, reply protocol.Reply) protocol.Description {
	t.Helper()
	var d protocol.Description
	if err := reply.Decode(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

// rawMount returns a mount that answers every request with result, so a test can send a reply that a fake leaf never sends.
func rawMount(result string) protocol.HandlerFunc {
	return func(_ context.Context, req protocol.Request) protocol.Reply {
		return protocol.Reply{Version: protocol.Version, ID: req.ID, OK: true, Result: json.RawMessage(result)}
	}
}

func TestNewRefusesNamesThatAreNotSegments(t *testing.T) {
	tests := []struct {
		name   string
		mounts map[string]protocol.Handler
	}{
		{name: "Root", mounts: nil},
		{name: "root", mounts: map[string]protocol.Handler{"a/b": fakeleaf.Leaf{Name: "x"}}},
	}
	for _, tt := range tests {
		_, err := New(tt.name, tt.mounts, Options{})

		if err == nil {
			t.Errorf("New(%q, %v) succeeded, want an error", tt.name, tt.mounts)
		}
	}
}

func TestDescribeEmptyPathListsMounts(t *testing.T) {
	root := newFixture(t)

	reply := root.Handle(context.Background(), describeRequest(t, ""))
	var got protocol.Description
	if err := reply.Decode(&got); err != nil {
		t.Fatal(err)
	}

	want := protocol.Description{
		Kind:        "library",
		Name:        "lib-root",
		Protocol:    "1",
		Description: "The root.",
		Children:    []protocol.Child{{Name: "a", Kind: "library"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("describe \"\" = %+v, want %+v", got, want)
	}
}

func TestDescribeEmptyPathListsMountsInNameOrder(t *testing.T) {
	r := newRouter(t, "root", map[string]protocol.Handler{
		"b": fakeleaf.Leaf{Name: "leaf-b"},
		"a": fakeleaf.Leaf{Name: "leaf-a"},
	}, Options{})

	reply := r.Handle(context.Background(), describeRequest(t, ""))
	var got protocol.Description
	if err := reply.Decode(&got); err != nil {
		t.Fatal(err)
	}

	want := []protocol.Child{{Name: "a", Kind: "library"}, {Name: "b", Kind: "library"}}
	if !reflect.DeepEqual(got.Children, want) {
		t.Errorf("children = %+v, want %+v", got.Children, want)
	}
}

func TestDescribeToolThroughThreeRoutersAddsEachHop(t *testing.T) {
	root := newFixture(t)

	got := decodeDescription(t, root.Handle(context.Background(), describeRequest(t, "a/b/c/tool")))

	want := protocol.Description{
		Kind:        "tool",
		ID:          "a/b/c/tool",
		Title:       "Tool",
		Summary:     "Does one thing.",
		Description: "Does one thing.",
		InputSchema: json.RawMessage(`{"type":"object"}`),
		Source:      &protocol.Source{URL: "https://example.org", License: "CC0-1.0"},
		Via:         []string{"leaf-c", "lib-b", "lib-a", "lib-root"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("describe a/b/c/tool = %+v, want %+v", got, want)
	}
}

func TestDescribeMountGivesItsLibraryWithTheMountID(t *testing.T) {
	root := newFixture(t)

	got := decodeDescription(t, root.Handle(context.Background(), describeRequest(t, "a")))

	want := protocol.Description{
		Kind:     "library",
		ID:       "a",
		Name:     "lib-a",
		Protocol: "1",
		Children: []protocol.Child{{Name: "b", Kind: "library"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("describe a = %+v, want %+v", got, want)
	}
}

// TestDescribeCleansStrings checks that the router removes control characters from a mount's texts and cuts a long description with "…".
func TestDescribeCleansStrings(t *testing.T) {
	tests := []struct {
		name            string
		id              string
		title           string
		description     string
		via             []string
		wantID          string
		wantTitle       string
		wantDescription string
		wantVia         []string
	}{
		{
			name:            "escape code in the title",
			id:              "t",
			title:           "\u001b[31mRed",
			description:     "",
			via:             []string{"leaf"},
			wantID:          "x/t",
			wantTitle:       "[31mRed",
			wantDescription: "",
			wantVia:         []string{"leaf", "root"},
		},
		{
			name:            "description of 16 KiB and one byte",
			id:              "t",
			title:           "",
			description:     strings.Repeat("a", 16385),
			via:             []string{"leaf"},
			wantID:          "x/t",
			wantTitle:       "",
			wantDescription: strings.Repeat("a", 16381) + "…",
			wantVia:         []string{"leaf", "root"},
		},
		{
			name:            "escape code in the id and in via",
			id:              "t\u001b[2J",
			title:           "",
			description:     "",
			via:             []string{"leaf\u001b[31m"},
			wantID:          "x/t[2J",
			wantTitle:       "",
			wantDescription: "",
			wantVia:         []string{"leaf[31m", "root"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := json.Marshal(protocol.Description{
				Kind:        "tool",
				ID:          tt.id,
				Title:       tt.title,
				Description: tt.description,
				InputSchema: json.RawMessage(`{"type":"object"}`),
				Source:      &protocol.Source{URL: "https://example.org", License: "unknown"},
				Via:         tt.via,
			})
			if err != nil {
				t.Fatal(err)
			}
			r := newRouter(t, "root", map[string]protocol.Handler{"x": rawMount(string(result))}, Options{})

			got := decodeDescription(t, r.Handle(context.Background(), describeRequest(t, "x/t")))

			if got.ID != tt.wantID || got.Title != tt.wantTitle || got.Description != tt.wantDescription || !reflect.DeepEqual(got.Via, tt.wantVia) {
				t.Errorf("id %q, title %q, description of %d bytes and via %q, want %q, %q, %d bytes and %q",
					got.ID, got.Title, len(got.Description), got.Via, tt.wantID, tt.wantTitle, len(tt.wantDescription), tt.wantVia)
			}
		})
	}
}

// TestDescribeReplyThatBreaksProtocolIsBadReply checks that a describe reply from a mount that breaks a rule of SPEC 3.6
// becomes bad_reply with the mount's path.
func TestDescribeReplyThatBreaksProtocolIsBadReply(t *testing.T) {
	source := `"source":{"url":"https://example.org","license":"CC0-1.0"}`
	tests := []struct {
		name  string
		mount protocol.Handler
	}{
		{
			name:  "no via",
			mount: rawMount(`{"kind":"tool","id":"t","input_schema":{"type":"object"},` + source + `}`),
		},
		{
			name: "license MIT license",
			mount: fakeleaf.Leaf{Name: "leaf", BadSource: true, Tools: []fakeleaf.Tool{{
				Name: "t", Source: protocol.Source{URL: "https://example.org", License: "CC0-1.0"},
			}}},
		},
		{
			name:  "input schema of type array",
			mount: rawMount(`{"kind":"tool","id":"t","input_schema":{"type":"array"},` + source + `,"via":["leaf"]}`),
		},
		{
			name:  "library name that is not a segment",
			mount: rawMount(`{"kind":"library","name":"Lib","protocol":"1"}`),
		},
		{
			name:  "library child name that is not a segment",
			mount: rawMount(`{"kind":"library","name":"lib","protocol":"1","children":[{"name":"A/b","kind":"tool"}]}`),
		},
		{
			name:  "kind that is neither tool nor library",
			mount: rawMount(`{"kind":"folder","name":"lib"}`),
		},
		{
			name: "not ok without an error",
			mount: protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
				return protocol.Reply{Version: protocol.Version, ID: req.ID, OK: false}
			}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouter(t, "root", map[string]protocol.Handler{"x": tt.mount}, Options{})

			got := replyError(t, r.Handle(context.Background(), describeRequest(t, "x/t")))

			if got.Kind != protocol.KindBadReply || got.Path != "x" {
				t.Errorf("error = %+v, want kind bad_reply and path x", got)
			}
		})
	}
}

// TestDescribeErrorPathIsFromTheRoot checks that an error's path is the full path from the library that got the request.
func TestDescribeErrorPathIsFromTheRoot(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantKind protocol.Kind
		wantPath string
	}{
		{name: "missing mount", path: "x/tool", wantKind: protocol.KindNotFound, wantPath: "x"},
		{name: "missing tool in the leaf", path: "a/b/c/zz", wantKind: protocol.KindNotFound, wantPath: "a/b/c/zz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newFixture(t)

			got := replyError(t, root.Handle(context.Background(), describeRequest(t, tt.path)))

			if got.Kind != tt.wantKind || got.Path != tt.wantPath {
				t.Errorf("error = %+v, want kind %s and path %s", got, tt.wantKind, tt.wantPath)
			}
		})
	}
}

func TestOwnInstanceInTraceGivesLoop(t *testing.T) {
	var forwarded protocol.Request
	spy := protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
		forwarded = req
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindNotFound, Message: "no tool"})
	})
	r := newRouter(t, "root", map[string]protocol.Handler{"x": spy}, Options{})
	r.Handle(context.Background(), describeRequest(t, "x/t"))
	req := describeRequest(t, "")
	req.Trace = forwarded.Trace

	got := replyError(t, r.Handle(context.Background(), req))

	if got.Kind != protocol.KindLoop {
		t.Errorf("error kind = %s, want loop", got.Kind)
	}
}

func TestRouterMountedUnderItselfGivesLoopWithoutRecursion(t *testing.T) {
	var r *Router
	visits := 0
	self := protocol.HandlerFunc(func(ctx context.Context, req protocol.Request) protocol.Reply {
		visits++
		return r.Handle(ctx, req)
	})
	r = newRouter(t, "root", map[string]protocol.Handler{"self": self}, Options{})

	got := replyError(t, r.Handle(context.Background(), describeRequest(t, "self/self/t")))

	if got.Kind != protocol.KindLoop || got.Path != "self" {
		t.Errorf("error = %+v, want kind loop and path self", got)
	}
	if visits != 1 {
		t.Errorf("the mount got %d requests, want 1", visits)
	}
}

func TestCallAndSearchAreNotSupportedYet(t *testing.T) {
	r := newFixture(t)
	for _, op := range []string{protocol.OpCall, protocol.OpSearch} {
		req, err := protocol.NewRequest(op, struct{}{})
		if err != nil {
			t.Fatal(err)
		}

		got := replyError(t, r.Handle(context.Background(), req))

		if got.Kind != protocol.KindBadRequest {
			t.Errorf("%s error kind = %s, want bad_request", op, got.Kind)
		}
	}
}
