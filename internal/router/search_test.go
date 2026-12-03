package router

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// These tests check the search of SPEC "Search fan-out, merge and order": one ranked list over the subtree, with branch errors beside it.

// searchResult sends a search with p to r and returns its result, or fails the test when the reply is an error.
func searchResult(t *testing.T, r *Router, p protocol.SearchParams, timeoutMS int64) protocol.SearchResult {
	t.Helper()
	req, err := protocol.NewRequest(protocol.OpSearch, p)
	if err != nil {
		t.Fatal(err)
	}
	req.TimeoutMS = timeoutMS
	var result protocol.SearchResult
	if err := r.Handle(context.Background(), req).Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

// leaf returns a fake leaf named name with a tool for each pair of tool name and title, so a fixture states only what a search reads.
func leaf(name string, namesAndTitles ...string) fakeleaf.Leaf {
	l := fakeleaf.Leaf{Name: name}
	for i := 0; i+1 < len(namesAndTitles); i += 2 {
		l.Tools = append(l.Tools, fakeleaf.Tool{Name: namesAndTitles[i], Title: namesAndTitles[i+1]})
	}
	return l
}

func TestSearchMergesHitsOfAllMounts(t *testing.T) {
	tests := []struct {
		name  string
		query string
		limit int
		want  protocol.SearchResult
	}{
		{
			// a/weather matches no term, so the search drops it.
			name:  "ordered by score then id",
			query: "food barcode",
			limit: 20,
			want: protocol.SearchResult{Hits: []protocol.Hit{
				{ID: "a/product", Title: "Food product by barcode", Score: 1},
				{ID: "b/pantry", Title: "Food pantry", Score: 0.5},
				{ID: "b/search", Title: "Food search", Score: 0.5},
			}},
		},
		{
			name:  "empty query lists every tool by id",
			query: "",
			limit: 20,
			want: protocol.SearchResult{Hits: []protocol.Hit{
				{ID: "a/product", Title: "Food product by barcode", Score: 1},
				{ID: "a/weather", Title: "Weather forecast", Score: 1},
				{ID: "b/pantry", Title: "Food pantry", Score: 1},
				{ID: "b/search", Title: "Food search", Score: 1},
			}},
		},
		{
			// Each mount keeps its hits within limit 2, and the merge of 3 hits drops b/search.
			name:  "limit 2 over the merged hits of both mounts",
			query: "food barcode",
			limit: 2,
			want: protocol.SearchResult{Hits: []protocol.Hit{
				{ID: "a/product", Title: "Food product by barcode", Score: 1},
				{ID: "b/pantry", Title: "Food pantry", Score: 0.5},
			}, Truncated: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouter(t, "root", map[string]protocol.Handler{
				"b": leaf("leaf-b", "search", "Food search", "pantry", "Food pantry"),
				"a": leaf("leaf-a", "product", "Food product by barcode", "weather", "Weather forecast"),
			}, Options{})

			got := searchResult(t, r, protocol.SearchParams{Query: tt.query, Limit: tt.limit}, 0)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("search %q = %+v, want %+v", tt.query, got, tt.want)
			}
		})
	}
}

func TestSearchWithOneMountDownGivesOtherHitsAndBranchError(t *testing.T) {
	papers := fakeleaf.Leaf{Name: "papers", Fail: protocol.KindUnavailable}
	team := newRouter(t, "team-library", map[string]protocol.Handler{"papers": papers, "foods": leaf("foods", "product", "Food product")}, Options{})
	r := newRouter(t, "root", map[string]protocol.Handler{"team": team}, Options{})

	got := searchResult(t, r, protocol.SearchParams{}, 0)

	want := protocol.SearchResult{
		Hits:   []protocol.Hit{{ID: "team/foods/product", Title: "Food product", Score: 1}},
		Errors: []protocol.BranchError{{Path: "team/papers", Kind: protocol.KindUnavailable, Message: "the fake leaf fails every request"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("search = %+v, want %+v", got, want)
	}
}

func TestSearchAnswersBeforeTheDeadlineWhenAMountIsSlow(t *testing.T) {
	// The slow mount ignores its context and answers only when the test ends.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	slow := protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
		<-release
		return protocol.Success(req, protocol.SearchResult{})
	})
	r := newRouter(t, "root", map[string]protocol.Handler{"slow": slow, "fast": leaf("fast", "tool", "Tool")}, Options{})
	start := time.Now()

	got := searchResult(t, r, protocol.SearchParams{}, 500)

	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Errorf("the search took %s, want less than the 500 ms deadline", elapsed)
	}
	want := protocol.SearchResult{
		Hits:   []protocol.Hit{{ID: "fast/tool", Title: "Tool", Score: 1}},
		Errors: []protocol.BranchError{{Path: "slow", Kind: protocol.KindTimeout, Message: "the mount did not answer before the deadline"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("search = %+v, want %+v", got, want)
	}
}

func TestSearchInBranchAsksOnlyThatBranch(t *testing.T) {
	var asked []string
	// counted returns l as a mount that adds name to asked for each request it gets.
	counted := func(name string, l fakeleaf.Leaf) protocol.HandlerFunc {
		return func(ctx context.Context, req protocol.Request) protocol.Reply {
			asked = append(asked, name)
			return l.Handle(ctx, req)
		}
	}
	libA := newRouter(t, "lib-a", map[string]protocol.Handler{"b": counted("a/b", leaf("leaf-b", "tool", "Tool")), "c": counted("a/c", leaf("leaf-c"))}, Options{})
	r := newRouter(t, "root", map[string]protocol.Handler{"a": libA, "x": counted("x", leaf("leaf-x"))}, Options{})

	got := searchResult(t, r, protocol.SearchParams{In: "a/b"}, 0)

	want := protocol.SearchResult{Hits: []protocol.Hit{{ID: "a/b/tool", Title: "Tool", Score: 1}}}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(asked, []string{"a/b"}) {
		t.Errorf("search = %+v and asked %q, want %+v and [a/b]", got, asked, want)
	}
}

func TestSearchInThatDoesNotNameABranchFails(t *testing.T) {
	for _, in := range []string{"zz", "a/zz", "a/b/tool"} {
		t.Run(in, func(t *testing.T) {
			libA := newRouter(t, "lib-a", map[string]protocol.Handler{"b": leaf("leaf-b", "tool", "Tool")}, Options{})
			r := newRouter(t, "root", map[string]protocol.Handler{"a": libA}, Options{})
			req, err := protocol.NewRequest(protocol.OpSearch, protocol.SearchParams{In: in})
			if err != nil {
				t.Fatal(err)
			}

			got := replyError(t, r.Handle(context.Background(), req))

			if got.Kind != protocol.KindNotFound || got.Path != in {
				t.Errorf("error = %+v, want kind not_found and path %q", got, in)
			}
		})
	}
}

// TestSearchCleansAndCutsMountReply checks steps 4 and 6 to 11 of the search on the reply of one mount x, searched with limit 2.
func TestSearchCleansAndCutsMountReply(t *testing.T) {
	tests := []struct {
		name  string
		mount protocol.Handler
		want  protocol.SearchResult
	}{
		{
			name:  "3 hits over limit 2",
			mount: rawMount(`{"hits":[{"id":"c","title":"C"},{"id":"b","title":"B"},{"id":"a","title":"A"}]}`),
			want:  protocol.SearchResult{Hits: []protocol.Hit{{ID: "x/a", Title: "A", Score: 1}, {ID: "x/b", Title: "B", Score: 1}}, Truncated: true},
		},
		{
			name:  "a truncated reply",
			mount: rawMount(`{"hits":[{"id":"a","title":"A"}],"truncated":true}`),
			want:  protocol.SearchResult{Hits: []protocol.Hit{{ID: "x/a", Title: "A", Score: 1}}, Truncated: true},
		},
		{
			name:  "control characters and invalid ids",
			mount: rawMount(`{"hits":[{"id":"ok","title":"\u001b[31mRed"},{"id":"","title":"No id"},{"id":"Upper","title":"U"},{"id":"a//b","title":"E"}]}`),
			want:  protocol.SearchResult{Hits: []protocol.Hit{{ID: "x/ok", Title: "[31mRed", Score: 1}}},
		},
		{
			name:  "a branch error of the mount",
			mount: rawMount(`{"hits":[],"errors":[{"path":"p","kind":"timeout","message":"slow\u001b[2J"}]}`),
			want:  protocol.SearchResult{Hits: []protocol.Hit{}, Errors: []protocol.BranchError{{Path: "x/p", Kind: protocol.KindTimeout, Message: "slow[2J"}}},
		},
		{
			name: "a whole failure whose error names a path",
			mount: protocol.HandlerFunc(func(_ context.Context, req protocol.Request) protocol.Reply {
				return protocol.Failure(req, &protocol.Error{Kind: protocol.KindUpstream, Message: "the provider failed", Path: "foo"})
			}),
			want: protocol.SearchResult{Hits: []protocol.Hit{}, Errors: []protocol.BranchError{{Path: "x", Kind: protocol.KindUpstream, Message: "the provider failed"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRouter(t, "root", map[string]protocol.Handler{"x": tt.mount}, Options{})

			got := searchResult(t, r, protocol.SearchParams{Limit: 2}, 0)

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("search = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSearchOfRouterMountedUnderItselfGivesLoopEntry(t *testing.T) {
	r, visits := selfMountedRouter(t)

	got := searchResult(t, r, protocol.SearchParams{}, 0)

	if len(got.Errors) != 1 || got.Errors[0].Path != "self" || got.Errors[0].Kind != protocol.KindLoop || *visits != 1 {
		t.Errorf("errors = %+v after %d requests to the mount, want one loop entry with path self after 1", got.Errors, *visits)
	}
}

// TestScore checks the score rule: a term scores 2 on a strong word of the id or title, 1 on a weak word of the summary,
// and the sum is divided by twice the number of terms.
func TestScore(t *testing.T) {
	tests := []struct {
		name, query, id, title, summary string
		want                            float64
	}{
		{name: "empty query", query: "", id: "a/b", title: "T", summary: "S", want: 1},
		{name: "query without letters or digits", query: "?! -", id: "a/b", title: "T", summary: "S", want: 1},
		{name: "term in the title", query: "food", id: "x/y", title: "Food product", summary: "", want: 1},
		{name: "term in an id segment split on a dash", query: "barcode", id: "foods/by-barcode", title: "", summary: "", want: 1},
		{name: "term in an id segment split on an underscore", query: "code", id: "foods/bar_code", title: "", summary: "", want: 1},
		{name: "term only in the summary", query: "nutrients", id: "x/y", title: "Product", summary: "Finds nutrients.", want: 0.5},
		{name: "prefix of a word", query: "nutri", id: "x/y", title: "Nutrients", summary: "", want: 1},
		{name: "term inside a word", query: "code", id: "x/barcode", title: "", summary: "", want: 0},
		{name: "upper case query", query: "FOOD", id: "x/y", title: "food", summary: "", want: 1},
		{name: "strong, weak and no match", query: "food nutrients weather", id: "x/y", title: "Food", summary: "Nutrients.", want: 0.5},
		{name: "duplicate terms count once", query: "food food nutrients", id: "x/y", title: "Food", summary: "Nutrients.", want: 0.75},
		{name: "rounded to 3 decimals", query: "food a b", id: "x/y", title: "Food", summary: "", want: 0.333},
		{name: "only the first 16 terms", query: "t1 t2 t3 t4 t5 t6 t7 t8 t9 t10 t11 t12 t13 t14 t15 t16 match", id: "x/match", title: "", summary: "", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := score(queryTerms(tt.query), tt.id, tt.title, tt.summary)

			if got != tt.want {
				t.Errorf("score(%q, %q, %q, %q) = %v, want %v", tt.query, tt.id, tt.title, tt.summary, got, tt.want)
			}
		})
	}
}
