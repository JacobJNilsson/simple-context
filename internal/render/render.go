// Package render writes the text forms of replies, so the CLI and the MCP server print the same text.
package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// columnPadding is the number of spaces between the longest name in the first column and the second column.
// It is the gap after the child names of a library describe and after the hit ids of a search.
const columnPadding = 4

// SearchSummaryRunes is the most summary runes that one hit line of search prints, so each hit stays one short line.
const SearchSummaryRunes = 120

// CallOutputBytes is the most content bytes that the text form of a call prints, so one large result cannot flood an agent's context.
const CallOutputBytes = 64 << 10

// Search writes r as text: one line per hit, one "Not searched" line per branch error, and a notice when r is truncated.
// A hit line holds the id, padded to one column, then the title and the summary cut at summaryRunes.
func Search(w io.Writer, r protocol.SearchResult, summaryRunes int) {
	var b strings.Builder
	if len(r.Hits) == 0 {
		b.WriteString("No tools match.\n")
	}
	width := 0
	for _, h := range r.Hits {
		width = max(width, len(h.ID))
	}
	for _, h := range r.Hits {
		b.WriteString(h.ID + strings.Repeat(" ", width-len(h.ID)+columnPadding) + h.Title)
		if h.Summary != "" {
			b.WriteString(": " + cutRunes(h.Summary, summaryRunes))
		}
		b.WriteString("\n")
	}
	for _, e := range r.Errors {
		fmt.Fprintf(&b, "Not searched: %s (%s: %s)\n", e.Path, e.Kind, e.Message)
	}
	if r.Truncated {
		b.WriteString("More tools match. Narrow with --in or more words.\n")
	}
	_, _ = io.WriteString(w, b.String())
}

// cutRunes returns s cut to at most maxRunes runes.
func cutRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// Describe writes d as text: a tool's title, description, source and input schema, or a library's header and children.
func Describe(w io.Writer, d protocol.Description) {
	var b strings.Builder
	if d.Kind == "library" {
		describeLibrary(&b, d)
	} else {
		describeTool(&b, d)
	}
	_, _ = io.WriteString(w, b.String())
}

func describeTool(b *strings.Builder, d protocol.Description) {
	b.WriteString(d.ID)
	if d.Title != "" {
		b.WriteString(": " + d.Title)
	}
	b.WriteString("\n")
	if d.Description != "" {
		b.WriteString(d.Description + "\n")
	}
	if d.Source != nil {
		b.WriteString("Source: " + d.Source.URL + "\nLicense: " + d.Source.License + "\n")
	}
	if len(d.InputSchema) > 0 {
		var schema bytes.Buffer
		if json.Compact(&schema, d.InputSchema) != nil {
			schema.Reset()
			schema.Write(d.InputSchema)
		}
		b.WriteString("Input: " + schema.String() + "\n")
	}
}

// describeLibrary writes the header line of d and one line per child, with the child names in one padded column.
// The root library has an empty id, so its header starts with "library".
func describeLibrary(b *strings.Builder, d protocol.Description) {
	header := "library " + d.Name + ", protocol " + d.Protocol
	if d.ID != "" {
		header = d.ID + " (" + header + ")"
	}
	if d.Description != "" {
		header += ": " + d.Description
	}
	b.WriteString(header + "\n")
	names := make([]string, len(d.Children))
	width := 0
	for i, c := range d.Children {
		names[i] = c.Name
		if c.Kind == "library" {
			names[i] += "/"
		}
		width = max(width, len(names[i]))
	}
	for i, c := range d.Children {
		b.WriteString(names[i] + strings.Repeat(" ", width-len(names[i])+columnPadding) + c.Kind)
		if c.Title != "" {
			b.WriteString("  " + c.Title)
		}
		b.WriteString("\n")
	}
}

// Call writes r as text: its source, license, fetch time and via, then its content.
// String content prints as is, and other content prints as indented JSON.
// Content over maxBytes is cut at a rune boundary and ends with a notice that names --json.
func Call(w io.Writer, r protocol.CallResult, maxBytes int) {
	var b strings.Builder
	b.WriteString("Source: " + r.Source.URL + "\n")
	b.WriteString("License: " + r.Source.License + "\n")
	b.WriteString("Fetched: " + r.Source.FetchedAt + "\n")
	b.WriteString("Via: " + strings.Join(r.Via, " < ") + "\n")
	text, cut := cutBytes(contentText(r.Content), maxBytes)
	b.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	if cut {
		fmt.Fprintf(&b, "Output cut at %d KiB. Run with --json for all of it.\n", maxBytes/1024)
	}
	_, _ = io.WriteString(w, b.String())
}

// contentText returns content as a string when it is a JSON string, and as indented JSON otherwise.
func contentText(content json.RawMessage) string {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return s
	}
	var indented bytes.Buffer
	if json.Indent(&indented, content, "", "  ") != nil {
		return string(content)
	}
	return indented.String()
}

// cutBytes returns s cut to at most maxBytes without splitting a rune, and whether it cut anything.
func cutBytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

// Error writes e as one line: its kind, its message, and its path in parentheses when the path is not empty.
func Error(w io.Writer, e *protocol.Error) {
	line := string(e.Kind) + ": " + e.Message
	if e.Path != "" {
		line += " (" + e.Path + ")"
	}
	_, _ = io.WriteString(w, line+"\n")
}
