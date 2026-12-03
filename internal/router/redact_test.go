package router

import (
	"context"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// TestReplyShowsRedactedForEachSecret checks that no reply of the router holds a value of Options.Secrets, even when a mount echoes it.
func TestReplyShowsRedactedForEachSecret(t *testing.T) {
	const token = "s3cret-token"
	tests := []struct {
		name  string
		mount protocol.Handler
	}{
		{
			name: "call result",
			mount: rawMount(`{"content":"the token is ` + token + `",` +
				`"source":{"url":"https://example.org","license":"CC0-1.0","fetched_at":"2026-12-03T10:15:00Z"},"via":["leaf"]}`),
		},
		{
			name: "error message",
			mount: protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
				return protocol.Failure(req, &protocol.Error{Kind: protocol.KindUpstream, Message: "the token " + token + " expired"})
			}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouter(t, "root", map[string]protocol.Handler{"x": tt.mount}, Options{Secrets: []string{token}})

			reply := r.Handle(context.Background(), callRequest(t, "x/t"))

			text := string(reply.Result)
			if reply.Error != nil {
				text += reply.Error.Message
			}
			if strings.Contains(text, token) || !strings.Contains(text, "<redacted>") {
				t.Errorf("reply text = %s, want <redacted> in place of the token", text)
			}
		})
	}
}
