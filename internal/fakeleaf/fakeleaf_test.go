package fakeleaf

import (
	"context"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// TestHandle checks the replies that the adapter contract asks of a leaf, for each op and for each failure option.
func TestHandle(t *testing.T) {
	tool := Tool{
		Name:    "echo",
		Title:   "Echo",
		Content: []byte(`"hi"`),
		Source:  protocol.Source{URL: "https://example.org", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"},
	}
	tests := []struct {
		name       string
		leaf       Leaf
		op         string
		params     any
		wantResult string
		wantKind   protocol.Kind
	}{
		{
			name:       "search lists every tool",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:         protocol.OpSearch,
			params:     protocol.SearchParams{Query: "zz"},
			wantResult: `{"hits":[{"id":"echo","title":"Echo"}],"truncated":false}`,
		},
		{
			name:     "search in a branch is not found",
			leaf:     Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:       protocol.OpSearch,
			params:   protocol.SearchParams{In: "echo"},
			wantKind: protocol.KindNotFound,
		},
		{
			name:       "describe the leaf lists its tools",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:         protocol.OpDescribe,
			params:     protocol.DescribeParams{},
			wantResult: `{"kind":"library","name":"leaf","protocol":"1","children":[{"name":"echo","kind":"tool","title":"Echo"}]}`,
		},
		{
			name:       "describe a tool drops the fetch time",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:         protocol.OpDescribe,
			params:     protocol.DescribeParams{Path: "echo"},
			wantResult: `{"kind":"tool","id":"echo","title":"Echo","input_schema":{"type":"object"},"source":{"url":"https://example.org","license":"CC0-1.0"},"via":["leaf"]}`,
		},
		{
			name:       "call returns content and source",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:         protocol.OpCall,
			params:     protocol.CallParams{Path: "echo"},
			wantResult: `{"content":"hi","source":{"url":"https://example.org","license":"CC0-1.0","fetched_at":"2026-12-03T10:15:00Z"},"via":["leaf"]}`,
		},
		{
			name:       "call with BadSource gives the invalid license",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}, BadSource: true},
			op:         protocol.OpCall,
			params:     protocol.CallParams{Path: "echo"},
			wantResult: `{"content":"hi","source":{"url":"https://example.org","license":"MIT license","fetched_at":"2026-12-03T10:15:00Z"},"via":["leaf"]}`,
		},
		{
			name:     "call a missing tool is not found",
			leaf:     Leaf{Name: "leaf", Tools: []Tool{tool}},
			op:       protocol.OpCall,
			params:   protocol.CallParams{Path: "zz"},
			wantKind: protocol.KindNotFound,
		},
		{
			name:       "describe with DuplicateChild lists the first tool twice",
			leaf:       Leaf{Name: "leaf", Tools: []Tool{tool}, DuplicateChild: true},
			op:         protocol.OpDescribe,
			params:     protocol.DescribeParams{},
			wantResult: `{"kind":"library","name":"leaf","protocol":"1","children":[{"name":"echo","kind":"tool","title":"Echo"},{"name":"echo","kind":"tool","title":"Echo"}]}`,
		},
		{
			name:     "describe a missing tool with NotFoundKind gives that kind",
			leaf:     Leaf{Name: "leaf", Tools: []Tool{tool}, NotFoundKind: protocol.KindInternal},
			op:       protocol.OpDescribe,
			params:   protocol.DescribeParams{Path: "zz"},
			wantKind: protocol.KindInternal,
		},
		{
			name:     "Fail fails every request",
			leaf:     Leaf{Name: "leaf", Tools: []Tool{tool}, Fail: protocol.KindUpstream},
			op:       protocol.OpDescribe,
			params:   protocol.DescribeParams{},
			wantKind: protocol.KindUpstream,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := protocol.NewRequest(tt.op, tt.params)
			if err != nil {
				t.Fatal(err)
			}

			reply := tt.leaf.Handle(context.Background(), req)

			if tt.wantKind != "" {
				if reply.OK || reply.Error.Kind != tt.wantKind {
					t.Errorf("reply = %+v, want error kind %s", reply, tt.wantKind)
				}
				return
			}
			if !reply.OK || string(reply.Result) != tt.wantResult {
				t.Errorf("result = %s, error = %v, want %s", reply.Result, reply.Error, tt.wantResult)
			}
		})
	}
}

func TestHandleAfterDeadlineGivesTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{})
	if err != nil {
		t.Fatal(err)
	}

	reply := Leaf{Name: "leaf", Delay: time.Hour}.Handle(ctx, req)

	if reply.OK || reply.Error.Kind != protocol.KindTimeout {
		t.Errorf("reply = %+v, want error kind timeout", reply)
	}
}
