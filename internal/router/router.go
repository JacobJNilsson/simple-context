// Package router holds one library that routes requests to its mounts.
package router

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// Options are the optional settings of a router.
type Options struct {
	// Description is the text that describe "" shows, and empty shows none.
	Description string
	// Secrets are the secret values that the library holds, such as the env secrets of its stdio mounts.
	// Each reply shows <redacted> in place of them, so a mount that echoes a secret cannot reveal it. Nil redacts nothing.
	Secrets []string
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

// Handle checks req, refuses it when the router has forwarded it before, and routes it within req's timeout.
// The reply shows <redacted> in place of each value of Options.Secrets.
func (r *Router) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	return r.redact(req, r.route(ctx, req))
}

// route answers req without redaction.
func (r *Router) route(ctx context.Context, req protocol.Request) protocol.Reply {
	if err := protocol.CheckRequest(req); err != nil {
		return protocol.Failure(req, err)
	}
	if slices.Contains(req.Trace, r.instance) {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindLoop, Message: "the request came back to library " + r.name})
	}
	ctx, cancel := context.WithTimeout(ctx, protocol.Timeout(req))
	defer cancel()
	switch req.Op {
	case protocol.OpDescribe:
		return r.describe(ctx, req)
	case protocol.OpCall:
		return r.call(ctx, req)
	default:
		// protocol.CheckRequest accepts only the three ops, so the rest is search.
		return r.search(ctx, req)
	}
}

// decodeParams stores req's params in p. Handle has run protocol.CheckRequest, which decoded the same params, so no error can occur.
// CONTRACT: encoding/json.Unmarshal sets the type of p, because each op has its own params type.
func decodeParams(req protocol.Request, p any) {
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, p)
	}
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
// The mount gets the time left before ctx's deadline minus protocol.ForwardingMargin, so its reply arrives before the router's own deadline.
// CONTRACT: protocol.NewRequest sets the type of params, because each op has its own params type.
func (r *Router) forward(ctx context.Context, req protocol.Request, mount protocol.Handler, params any) protocol.Reply {
	// Handle sets a deadline on every ctx that reaches forward.
	deadline, _ := ctx.Deadline()
	remaining := time.Until(deadline) - protocol.ForwardingMargin
	// A timeout_ms of 0 means the op's default, so the mount needs at least one whole millisecond.
	if remaining < time.Millisecond {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindTimeout, Message: "less time is left than the forwarding margin of 200 ms"})
	}
	forwarded, err := protocol.NewRequest(req.Op, params)
	if err != nil {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindInternal, Message: err.Error()})
	}
	forwarded.Trace = append(slices.Clone(req.Trace), r.instance)
	forwarded.TimeoutMS = remaining.Milliseconds()
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	return mount.Handle(ctx, forwarded)
}

// addHop returns via with the router's name appended, as the hop of each tool describe and call result.
func (r *Router) addHop(via []string) []string {
	return append(slices.Clone(via), r.name)
}

// prefixError returns err from the mount named mount, with its path made relative to the router and its message cleaned.
func prefixError(mount string, err *protocol.Error) *protocol.Error {
	if err == nil {
		return badReply(mount, "the reply is not ok and holds no error")
	}
	prefixed := *err
	prefixed.Path = join(mount, err.Path)
	prefixed.Message = protocol.Clean(err.Message, protocol.MaxErrorMessageRunes)
	return &prefixed
}

// badReply returns the bad_reply error for a reply from the mount named mount.
func badReply(mount, message string) *protocol.Error {
	return &protocol.Error{Kind: protocol.KindBadReply, Message: message, Path: mount}
}

// join returns the path of id below the mount named mount, which is the mount itself when id is empty.
func join(mount, id string) string {
	if id == "" {
		return mount
	}
	return mount + "/" + id
}
