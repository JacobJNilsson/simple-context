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
// The describe and call tests send their requests to the root.
func newFixture(t *testing.T) *Router {
	t.Helper()
	leaf := fakeleaf.Leaf{Name: "leaf-c", Tools: []fakeleaf.Tool{{
		Name:    "tool",
		Title:   "Tool",
		Summary: "Does one thing.",
		Content: json.RawMessage(`{"answer":42}`),
		Source:  protocol.Source{URL: "https://example.org", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"},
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

// pathRequest returns a request of op whose only param is path, as an agent sends a describe or a call without args.
func pathRequest(t *testing.T, op, path string) protocol.Request {
	t.Helper()
	req, err := protocol.NewRequest(op, map[string]string{"path": path})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// describeRequest returns a describe request of path.
func describeRequest(t *testing.T, path string) protocol.Request {
	t.Helper()
	return pathRequest(t, protocol.OpDescribe, path)
}

// callRequest returns a call request of path with empty args.
func callRequest(t *testing.T, path string) protocol.Request {
	t.Helper()
	return pathRequest(t, protocol.OpCall, path)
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

// TestReplyThatBreaksProtocolIsBadReply checks that a describe or call reply from a mount that breaks a rule of SPEC 3.6 or 3.7
// becomes bad_reply with the mount's path.
func TestReplyThatBreaksProtocolIsBadReply(t *testing.T) {
	source := `"source":{"url":"https://example.org","license":"CC0-1.0"}`
	// mounts maps each op to the mounts whose replies to it break a rule, keyed by the rule they break.
	mounts := map[string]map[string]protocol.Handler{
		protocol.OpDescribe: {
			"no via": rawMount(`{"kind":"tool","id":"t","input_schema":{"type":"object"},` + source + `}`),
			"license MIT license": fakeleaf.Leaf{Name: "leaf", BadSource: true, Tools: []fakeleaf.Tool{{
				Name: "t", Source: protocol.Source{URL: "https://example.org", License: "CC0-1.0"},
			}}},
			"input schema of type array":            rawMount(`{"kind":"tool","id":"t","input_schema":{"type":"array"},` + source + `,"via":["leaf"]}`),
			"library name that is not a segment":    rawMount(`{"kind":"library","name":"Lib","protocol":"1"}`),
			"library child that is not a segment":   rawMount(`{"kind":"library","name":"lib","protocol":"1","children":[{"name":"A/b","kind":"tool"}]}`),
			"kind that is neither tool nor library": rawMount(`{"kind":"folder","name":"lib"}`),
			"not ok without an error": protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
				return protocol.Reply{Version: protocol.Version, ID: req.ID, OK: false}
			}),
		},
		protocol.OpCall: {
			"no fetched_at":                   rawMount(`{"content":1,` + source + `,"via":["leaf"]}`),
			"fetched_at that is not RFC 3339": rawMount(`{"content":1,"source":{"url":"https://example.org","license":"CC0-1.0","fetched_at":"today"},"via":["leaf"]}`),
			"no source url":                   rawMount(`{"content":1,"source":{"license":"CC0-1.0","fetched_at":"2026-12-03T10:15:00Z"},"via":["leaf"]}`),
			"license MIT license":             rawMount(`{"content":1,"source":{"url":"https://example.org","license":"MIT license","fetched_at":"2026-12-03T10:15:00Z"},"via":["leaf"]}`),
			"no via":                          rawMount(`{"content":1,"source":{"url":"https://example.org","license":"CC0-1.0","fetched_at":"2026-12-03T10:15:00Z"}}`),
			"result that is not an object":    rawMount(`[1]`),
		},
	}
	for op, byRule := range mounts {
		for rule, mount := range byRule {
			t.Run(op+" with "+rule, func(t *testing.T) {
				r := newRouter(t, "root", map[string]protocol.Handler{"x": mount}, Options{})

				got := replyError(t, r.Handle(context.Background(), pathRequest(t, op, "x/t")))

				if got.Kind != protocol.KindBadReply || got.Path != "x" {
					t.Errorf("error = %+v, want kind bad_reply and path x", got)
				}
			})
		}
	}
}

// TestErrorPathIsFromTheRoot checks that an error's path is the full path from the library that got the request.
func TestErrorPathIsFromTheRoot(t *testing.T) {
	tests := []struct {
		name     string
		op       string
		path     string
		wantKind protocol.Kind
		wantPath string
	}{
		{name: "describe of a missing mount", op: protocol.OpDescribe, path: "x/tool", wantKind: protocol.KindNotFound, wantPath: "x"},
		{name: "describe of a missing tool in the leaf", op: protocol.OpDescribe, path: "a/b/c/zz", wantKind: protocol.KindNotFound, wantPath: "a/b/c/zz"},
		{name: "call of a missing mount", op: protocol.OpCall, path: "x/y", wantKind: protocol.KindNotFound, wantPath: "x"},
		{name: "call of a missing tool in the leaf", op: protocol.OpCall, path: "a/b/c/zz", wantKind: protocol.KindNotFound, wantPath: "a/b/c/zz"},
		{name: "call of the empty path", op: protocol.OpCall, path: "", wantKind: protocol.KindBadRequest, wantPath: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newFixture(t)

			got := replyError(t, root.Handle(context.Background(), pathRequest(t, tt.op, tt.path)))

			if got.Kind != tt.wantKind || got.Path != tt.wantPath {
				t.Errorf("error = %+v, want kind %s and path %q", got, tt.wantKind, tt.wantPath)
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

// selfMountedRouter returns a router named root that mounts itself as "self", and a counter of the requests that reached the mount.
// The loop tests use it to check that a request comes back to the router at most once.
func selfMountedRouter(t *testing.T) (*Router, *int) {
	t.Helper()
	var r *Router
	visits := new(int)
	self := protocol.HandlerFunc(func(ctx context.Context, req protocol.Request) protocol.Reply {
		*visits++
		return r.Handle(ctx, req)
	})
	r = newRouter(t, "root", map[string]protocol.Handler{"self": self}, Options{})
	return r, visits
}

func TestRouterMountedUnderItselfGivesLoopWithoutRecursion(t *testing.T) {
	r, visits := selfMountedRouter(t)

	got := replyError(t, r.Handle(context.Background(), describeRequest(t, "self/self/t")))

	if got.Kind != protocol.KindLoop || got.Path != "self" {
		t.Errorf("error = %+v, want kind loop and path self", got)
	}
	if *visits != 1 {
		t.Errorf("the mount got %d requests, want 1", *visits)
	}
}
