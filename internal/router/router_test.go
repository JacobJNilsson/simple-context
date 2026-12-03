package router

import (
	"context"
	"reflect"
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
	leaf := fakeleaf.Leaf{Name: "leaf-c", Tools: []fakeleaf.Tool{{Name: "tool", Title: "Tool"}}}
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

func TestDescribeMissingMountIsNotFound(t *testing.T) {
	root := newFixture(t)

	got := replyError(t, root.Handle(context.Background(), describeRequest(t, "x/tool")))

	if got.Kind != protocol.KindNotFound || got.Path != "x" {
		t.Errorf("error = %+v, want kind not_found and path x", got)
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

func TestRouterMountedUnderItselfGivesLoop(t *testing.T) {
	var r *Router
	self := protocol.HandlerFunc(func(ctx context.Context, req protocol.Request) protocol.Reply {
		return r.Handle(ctx, req)
	})
	r = newRouter(t, "root", map[string]protocol.Handler{"self": self}, Options{})

	got := replyError(t, r.Handle(context.Background(), describeRequest(t, "self")))

	if got.Kind != protocol.KindLoop {
		t.Errorf("error kind = %s, want loop", got.Kind)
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
