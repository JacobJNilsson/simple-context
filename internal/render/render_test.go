// The tests in this file check the text forms of search, call content and errors that the CLI tests do not reach.
// Output over a limit is cut without splitting a rune.
package render

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

func TestCallPrintsContent(t *testing.T) {
	header := "Source: https://example.org\nLicense: unknown\nFetched: 2026-12-03T10:15:00Z\nVia: leaf\n"
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "a string prints as is", content: `"line one\nline two"`, want: "line one\nline two\n"},
		{
			name:    "content over the limit is cut with a notice",
			content: `"` + strings.Repeat("a", 1030) + `"`,
			want:    strings.Repeat("a", 1024) + "\nOutput cut at 1 KiB. Run with --json for all of it.\n",
		},
		{
			name:    "a cut never splits a rune",
			content: `"` + strings.Repeat("a", 1023) + `ö"`,
			want:    strings.Repeat("a", 1023) + "\nOutput cut at 1 KiB. Run with --json for all of it.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := protocol.CallResult{
				Content: json.RawMessage(tt.content),
				Source:  protocol.Source{URL: "https://example.org", License: "unknown", FetchedAt: "2026-12-03T10:15:00Z"},
				Via:     []string{"leaf"},
			}
			var out bytes.Buffer

			Call(&out, r, 1024)

			if out.String() != header+tt.want {
				t.Errorf("output = %q, want %q", out.String(), header+tt.want)
			}
		})
	}
}

func TestDescribeOfALibraryAlignsItsChildren(t *testing.T) {
	d := protocol.Description{
		Kind:        "library",
		ID:          "team",
		Name:        "team-library",
		Protocol:    "1",
		Description: "Shared data sources of the team.",
		Children:    []protocol.Child{{Name: "foods", Kind: "library"}, {Name: "weather", Kind: "tool", Title: "Weather forecast"}},
	}
	var out bytes.Buffer

	Describe(&out, d)

	want := "team (library team-library, protocol 1): Shared data sources of the team.\n" +
		"foods/     library\n" +
		"weather    tool  Weather forecast\n"
	if out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func TestSearchPrintsShortLines(t *testing.T) {
	tests := []struct {
		name   string
		result protocol.SearchResult
		want   string
	}{
		{name: "no hits print a notice", result: protocol.SearchResult{}, want: "No tools match.\n"},
		{
			name:   "a summary over the limit is cut without splitting a rune",
			result: protocol.SearchResult{Hits: []protocol.Hit{{ID: "a/b", Title: "B", Summary: "ööööö long"}}},
			want:   "a/b    B: ööööö\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer

			Search(&out, tt.result, 5)

			if out.String() != tt.want {
				t.Errorf("output = %q, want %q", out.String(), tt.want)
			}
		})
	}
}

func TestErrorWithoutAPathLeavesThePathOut(t *testing.T) {
	var out bytes.Buffer

	Error(&out, &protocol.Error{Kind: protocol.KindUnavailable, Message: "restarting"})

	if out.String() != "unavailable: restarting\n" {
		t.Errorf("output = %q, want %q", out.String(), "unavailable: restarting\n")
	}
}
