package protocol

import "time"

// The limits of protocol version 1. They bound the memory and the time that one request can take in every library of a tree.
const (
	MaxRequestBytes      = 1 << 20
	MaxReplyBytes        = 8 << 20
	MaxIDBytes           = 64
	MaxQueryBytes        = 1 << 10
	MinSearchLimit       = 1
	MaxSearchLimit       = 100
	DefaultSearchLimit   = 20
	MaxTitleRunes        = 100
	MaxSummaryRunes      = 300
	MaxDescriptionBytes  = 16 << 10
	MaxInputSchemaBytes  = 64 << 10
	MaxErrorMessageRunes = 300
	MaxPathSegments      = 8
	MaxPathBytes         = 256
	MaxTraceEntries      = 8
	MaxMounts            = 64
)

// The timeouts of protocol version 1.
const (
	DefaultSearchTimeout   = 10 * time.Second
	DefaultDescribeTimeout = 10 * time.Second
	DefaultCallTimeout     = 60 * time.Second
	MaxTimeout             = 300 * time.Second
	// ForwardingMargin is the time a router keeps for itself, so a mount's reply arrives before the router's own deadline.
	ForwardingMargin = 200 * time.Millisecond
)

// Timeout returns the time to wait for req's reply: its timeout_ms, or the op's default when that is 0, and at most MaxTimeout.
func Timeout(req Request) time.Duration {
	switch {
	case req.TimeoutMS <= 0:
		return defaultTimeout(req.Op)
	case req.TimeoutMS > MaxTimeout.Milliseconds():
		return MaxTimeout
	default:
		return time.Duration(req.TimeoutMS) * time.Millisecond
	}
}

func defaultTimeout(op string) time.Duration {
	switch op {
	case OpSearch:
		return DefaultSearchTimeout
	case OpDescribe:
		return DefaultDescribeTimeout
	default:
		return DefaultCallTimeout
	}
}
