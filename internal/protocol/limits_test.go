package protocol

import (
	"math"
	"testing"
	"time"
)

// TestTimeout checks that a missing timeout_ms gives the op's default and that 300 s caps every timeout.
func TestTimeout(t *testing.T) {
	tests := []struct {
		name string
		req  Request
		want time.Duration
	}{
		{name: "search default", req: Request{Op: "search"}, want: 10 * time.Second},
		{name: "describe default", req: Request{Op: "describe"}, want: 10 * time.Second},
		{name: "call default", req: Request{Op: "call"}, want: 60 * time.Second},
		{name: "negative gives the default", req: Request{Op: "call", TimeoutMS: -5}, want: 60 * time.Second},
		{name: "set timeout", req: Request{Op: "call", TimeoutMS: 9800}, want: 9800 * time.Millisecond},
		{name: "over the maximum", req: Request{Op: "call", TimeoutMS: 900000}, want: 300 * time.Second},
		{name: "largest integer", req: Request{Op: "call", TimeoutMS: math.MaxInt64}, want: 300 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Timeout(tt.req); got != tt.want {
				t.Errorf("Timeout() = %v, want %v", got, tt.want)
			}
		})
	}
}
