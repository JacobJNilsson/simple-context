// Package router holds one library that routes requests to its mounts.
package router

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// Options are the optional settings of a router.
type Options struct {
	// Description is the text that describe "" shows, and empty shows none.
	Description string
}

// Router is a library whose children are its mounts. It routes each request to the mount that owns the first path segment.
type Router struct {
	name string
	// instance is the random id that the router appends to the trace of each forwarded request, so it can find loops.
	instance string
	mounts   map[string]protocol.Handler
	opts     Options
}

// New returns a router named name over mounts, keyed by mount name.
// It fails when name or a mount name is not a path segment.
func New(name string, mounts map[string]protocol.Handler, opts Options) (*Router, error) {
	if !protocol.ValidSegment(name) {
		return nil, fmt.Errorf("library name %q is not a path segment", name)
	}
	for mount := range mounts {
		if !protocol.ValidSegment(mount) {
			return nil, fmt.Errorf("mount name %q is not a path segment", mount)
		}
	}
	instance := make([]byte, 8)
	if _, err := rand.Read(instance); err != nil {
		return nil, fmt.Errorf("make the instance id: %w", err)
	}
	return &Router{name: name, instance: hex.EncodeToString(instance), mounts: mounts, opts: opts}, nil
}

// Handle checks req, refuses it when the router has forwarded it before, and routes it.
func (r *Router) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	if err := protocol.CheckRequest(req); err != nil {
		return protocol.Failure(req, err)
	}
	if slices.Contains(req.Trace, r.instance) {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindLoop, Message: "the request came back to library " + r.name})
	}
	if req.Op == protocol.OpDescribe {
		return r.describe(ctx, req)
	}
	return protocol.Failure(req, &protocol.Error{Kind: protocol.KindBadRequest, Message: fmt.Sprintf("op %q is not supported yet", req.Op)})
}

// mount returns the mount named by the first segment of path, or a not_found error when no mount has that name.
func (r *Router) mount(path protocol.Path) (protocol.Handler, *protocol.Error) {
	mount, ok := r.mounts[path[0]]
	if !ok {
		return nil, &protocol.Error{Kind: protocol.KindNotFound, Message: fmt.Sprintf("no tool or mount named %q", path[0]), Path: path[0]}
	}
	return mount, nil
}

// forward sends req's op with params to mount, with the router's instance appended to the trace.
// CONTRACT: protocol.NewRequest sets the type of params, because each op has its own params type.
func (r *Router) forward(ctx context.Context, req protocol.Request, mount protocol.Handler, params any) protocol.Reply {
	forwarded, err := protocol.NewRequest(req.Op, params)
	if err != nil {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindInternal, Message: err.Error()})
	}
	forwarded.Trace = append(slices.Clone(req.Trace), r.instance)
	forwarded.TimeoutMS = req.TimeoutMS
	return mount.Handle(ctx, forwarded)
}
