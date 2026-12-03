package check

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// correctLeaf returns a leaf that keeps the adapter contract. It has two tools, so the children and search checks compare more than one name.
func correctLeaf() fakeleaf.Leaf {
	source := protocol.Source{URL: "https://example.org/echo", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"}
	return fakeleaf.Leaf{
		Name: "hello",
		Tools: []fakeleaf.Tool{
			{Name: "echo", Title: "Echo", Summary: "Returns the text it gets.", Content: json.RawMessage(`"hi"`), Source: source},
			{Name: "upper", Title: "Upper", Summary: "Returns the text in upper case.", Source: source},
		},
	}
}

// pipelinedOver returns a Pipelined function that sends each request to h from its own goroutine, as the CLI does for a stdio target.
func pipelinedOver(h protocol.Handler) func(context.Context, []protocol.Request) ([]protocol.Reply, error) {
	return func(ctx context.Context, reqs []protocol.Request) ([]protocol.Reply, error) {
		replies := make([]protocol.Reply, len(reqs))
		var wg sync.WaitGroup
		for i, req := range reqs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				replies[i] = h.Handle(ctx, req)
			}()
		}
		wg.Wait()
		return replies, nil
	}
}

func TestRunPassesEveryCheckOfACorrectLeaf(t *testing.T) {
	leaf := correctLeaf()
	opts := Options{CallTool: "echo", CallArgs: json.RawMessage(`{"text":"hi"}`), Pipelined: pipelinedOver(leaf)}

	results := Run(context.Background(), leaf, opts)

	want := []string{
		"describe-root", "children", "search-all", "describe-tools", "not-found",
		"unknown-op", "unknown-version", "unknown-fields", "pipelining", "call",
	}
	if got := names(results); !slices.Equal(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}
	for _, r := range results {
		if r.Err != nil {
			t.Errorf("%s failed: %v", r.Name, r.Err)
		}
	}
}

func TestRunSkipsPipeliningAndCallWithoutTheirOptions(t *testing.T) {
	results := Run(context.Background(), correctLeaf(), Options{})

	want := []string{
		"describe-root", "children", "search-all", "describe-tools", "not-found",
		"unknown-op", "unknown-version", "unknown-fields",
	}
	if got := names(results); !slices.Equal(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}
}

// TestRunFailsTheCheckOfEachFault checks that each fault of a leaf fails exactly the check that covers it.
func TestRunFailsTheCheckOfEachFault(t *testing.T) {
	tests := []struct {
		name       string
		fault      func(*fakeleaf.Leaf)
		wantFailed []string
	}{
		{name: "bad source", fault: func(l *fakeleaf.Leaf) { l.BadSource = true }, wantFailed: []string{"describe-tools"}},
		{name: "duplicate child", fault: func(l *fakeleaf.Leaf) { l.DuplicateChild = true }, wantFailed: []string{"children"}},
		{name: "wrong not_found kind", fault: func(l *fakeleaf.Leaf) { l.NotFoundKind = protocol.KindBadRequest }, wantFailed: []string{"not-found"}},
		{
			// The leaf checks the version and the op before it fails, so unknown-op and unknown-version still pass.
			name:       "failed root describe",
			fault:      func(l *fakeleaf.Leaf) { l.Fail = protocol.KindUpstream },
			wantFailed: []string{"describe-root", "children", "search-all", "describe-tools", "not-found", "unknown-fields"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			leaf := correctLeaf()
			tt.fault(&leaf)

			results := Run(context.Background(), leaf, Options{})

			var failed []string
			for _, r := range results {
				if r.Err != nil {
					failed = append(failed, r.Name)
				}
			}
			if !slices.Equal(failed, tt.wantFailed) {
				t.Errorf("failed checks = %v, want %v", failed, tt.wantFailed)
			}
		})
	}
}

func names(results []Result) []string {
	var out []string
	for _, r := range results {
		out = append(out, r.Name)
	}
	return out
}
