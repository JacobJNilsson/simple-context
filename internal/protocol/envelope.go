// Package protocol holds the wire types, the path rules and the limits of the sctx protocol.
package protocol

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync/atomic"
)

// Version is the protocol major version that this package speaks.
const Version = "1"

// The three operations of the protocol.
const (
	OpSearch   = "search"
	OpDescribe = "describe"
	OpCall     = "call"
)

// Request is the request envelope that a client sends to a library.
type Request struct {
	Version string `json:"sctx"`
	ID      string `json:"id"`
	Op      string `json:"op"`
	// Trace holds the instance ids of the libraries that forwarded the request, oldest first, and is empty from an agent.
	Trace []string `json:"trace,omitempty"`
	// TimeoutMS is the time the sender waits for the reply, and 0 means the op's default.
	TimeoutMS int64           `json:"timeout_ms,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
}

// Reply is the reply envelope that a library sends back. It holds Result when OK is true and Error otherwise.
type Reply struct {
	Version string          `json:"sctx"`
	ID      string          `json:"id"`
	OK      bool            `json:"ok"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is the error object of a failed reply.
type Error struct {
	Kind    Kind   `json:"kind"`
	Message string `json:"message"`
	// Path is the path that failed, relative to the library that sends the reply, and is empty when no path failed.
	Path string `json:"path,omitempty"`
	// Supported lists the protocol majors that the library speaks, and is set only on kind unsupported_version.
	Supported []string `json:"supported,omitempty"`
}

// Error returns the kind, the message and the path, if any, as one line.
func (e *Error) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("%s: %s", e.Kind, e.Message)
	}
	return fmt.Sprintf("%s: %s (%s)", e.Kind, e.Message, e.Path)
}

// Kind names the class of a protocol error.
type Kind string

// The error kinds of protocol version 1. SPEC.md says when each one applies and whether a retry helps.
const (
	KindBadRequest         Kind = "bad_request"
	KindNotFound           Kind = "not_found"
	KindUnsupportedVersion Kind = "unsupported_version"
	KindUnauthorized       Kind = "unauthorized"
	KindTooLarge           Kind = "too_large"
	KindTooDeep            Kind = "too_deep"
	KindLoop               Kind = "loop"
	KindTimeout            Kind = "timeout"
	KindUnavailable        Kind = "unavailable"
	KindBadReply           Kind = "bad_reply"
	KindUpstream           Kind = "upstream"
	KindInternal           Kind = "internal"
)

// Handler answers protocol requests. A library implements it for any transport.
type Handler interface {
	Handle(ctx context.Context, req Request) Reply
}

// HandlerFunc lets a plain function serve as a Handler.
type HandlerFunc func(ctx context.Context, req Request) Reply

// Handle calls f.
func (f HandlerFunc) Handle(ctx context.Context, req Request) Reply {
	return f(ctx, req)
}

// lastID counts the requests that NewRequest made in this process, so each request gets its own id.
var lastID atomic.Uint64

// NewRequest returns a version 1 request for op with an id that no earlier request of this process used.
// CONTRACT: encoding/json.Marshal sets the type of params, because each op has its own params type.
func NewRequest(op string, params any) (Request, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return Request{}, fmt.Errorf("encode %s params: %w", op, err)
	}
	id := strconv.FormatUint(lastID.Add(1), 10)
	return Request{Version: Version, ID: id, Op: op, Params: raw}, nil
}

// Success returns the reply to req that carries result, or kind internal when result does not encode.
// CONTRACT: encoding/json.Marshal sets the type of result, because each op has its own result type.
func Success(req Request, result any) Reply {
	raw, err := json.Marshal(result)
	if err != nil {
		return Failure(req, &Error{Kind: KindInternal, Message: "encode the result: " + err.Error()})
	}
	return Reply{Version: Version, ID: req.ID, OK: true, Result: raw}
}

// Failure returns the reply to req that carries err.
func Failure(req Request, err *Error) Reply {
	return Reply{Version: Version, ID: req.ID, Error: err}
}

// Decode stores the result in v, or returns the reply's *Error when the reply is not OK.
// CONTRACT: encoding/json.Unmarshal sets the type of v, because each op has its own result type.
func (r Reply) Decode(v any) error {
	if !r.OK {
		if r.Error == nil {
			return &Error{Kind: KindBadReply, Message: "the reply is not ok and holds no error"}
		}
		return r.Error
	}
	if err := json.Unmarshal(r.Result, v); err != nil {
		return &Error{Kind: KindBadReply, Message: "decode the result: " + err.Error()}
	}
	return nil
}

// CheckRequest returns the error that req's envelope or params break first, or nil when the request is valid.
func CheckRequest(req Request) *Error {
	if req.Version != Version {
		return &Error{
			Kind:      KindUnsupportedVersion,
			Message:   fmt.Sprintf("protocol version %q is not supported", req.Version),
			Supported: []string{Version},
		}
	}
	switch req.Op {
	case OpSearch, OpDescribe, OpCall:
	default:
		return &Error{Kind: KindBadRequest, Message: fmt.Sprintf("unknown op %q", req.Op)}
	}
	if req.ID == "" || len(req.ID) > MaxIDBytes {
		return &Error{Kind: KindBadRequest, Message: fmt.Sprintf("the id must hold 1 to %d bytes", MaxIDBytes)}
	}
	if len(req.Trace) > MaxTraceEntries {
		return &Error{Kind: KindTooDeep, Message: fmt.Sprintf("the trace holds more than %d entries", MaxTraceEntries)}
	}
	return checkParams(req)
}
