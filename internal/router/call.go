package router

import (
	"context"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// call forwards a call to the mount that owns the first path segment and returns its checked result.
func (r *Router) call(ctx context.Context, req protocol.Request) protocol.Reply {
	var p protocol.CallParams
	decodeParams(req, &p)
	path, _ := protocol.ParsePath(p.Path)
	if len(path) == 0 {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindBadRequest, Message: "path must name a tool"})
	}
	mount, err := r.mount(path)
	if err != nil {
		return protocol.Failure(req, err)
	}
	reply := r.forward(ctx, req, mount, protocol.CallParams{Path: path[1:].String(), Args: p.Args})
	result, err := r.callFromMount(path[0], reply)
	if err != nil {
		return protocol.Failure(req, err)
	}
	return protocol.Success(req, result)
}

// callFromMount checks the call reply of the mount named mount and returns it with the router's hop in via.
// A reply without complete provenance becomes bad_reply, so every result that reaches an agent names its source.
func (r *Router) callFromMount(mount string, reply protocol.Reply) (protocol.CallResult, *protocol.Error) {
	var result protocol.CallResult
	if !reply.OK {
		return result, prefixError(mount, reply.Error)
	}
	if err := reply.Decode(&result); err != nil {
		return result, badReply(mount, err.Error())
	}
	if err := protocol.CheckSource(result.Source, true); err != nil {
		return result, badReply(mount, err.Error())
	}
	if len(result.Via) == 0 {
		return result, badReply(mount, "via is missing or empty")
	}
	for i := range result.Via {
		result.Via[i] = withoutControl(result.Via[i])
	}
	result.Via = r.addHop(result.Via)
	return result, nil
}
