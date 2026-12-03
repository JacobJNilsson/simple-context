package router

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// describe answers a describe: the router itself for an empty path, and the mount's reply for a longer one.
func (r *Router) describe(ctx context.Context, req protocol.Request) protocol.Reply {
	var p protocol.DescribeParams
	if len(req.Params) > 0 {
		// CheckRequest has decoded and checked the same params, so neither this call nor ParsePath fails.
		_ = json.Unmarshal(req.Params, &p)
	}
	path, _ := protocol.ParsePath(p.Path)
	if len(path) == 0 {
		return protocol.Success(req, r.self())
	}
	mount, err := r.mount(path)
	if err != nil {
		return protocol.Failure(req, err)
	}
	reply := r.forward(ctx, req, mount, protocol.DescribeParams{Path: path[1:].String()})
	reply.ID = req.ID
	return reply
}

// self returns the router's own library description, with each mount as a library child in name order.
func (r *Router) self() protocol.Description {
	children := make([]protocol.Child, 0, len(r.mounts))
	for name := range r.mounts {
		children = append(children, protocol.Child{Name: name, Kind: "library"})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].Name < children[j].Name })
	return protocol.Description{
		Kind:        "library",
		Name:        r.name,
		Protocol:    protocol.Version,
		Description: r.opts.Description,
		Children:    children,
	}
}
