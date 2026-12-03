package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
)

// SearchParams are the params of a search request.
type SearchParams struct {
	// Query holds the words to match, and an empty query lists every tool in the branch.
	Query string `json:"query"`
	// In is the branch path to search, relative to the receiving library, and empty means the whole subtree.
	In string `json:"in,omitempty"`
	// Limit is the most hits to return, and 0 means DefaultSearchLimit.
	Limit int `json:"limit,omitempty"`
}

// SearchResult is the result of a search. It is still a success when some branches did not answer.
type SearchResult struct {
	Hits []Hit `json:"hits"`
	// Errors lists each branch that did not answer, and is empty when every branch answered.
	Errors []BranchError `json:"errors,omitempty"`
	// Truncated is true when the library dropped hits to keep to the limit.
	Truncated bool `json:"truncated"`
}

// Hit is one tool that a search found. A hit is always a tool, never a library.
type Hit struct {
	// ID is the tool's full path from the receiving library.
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
	// Score is in 0 to 1 and set by the receiving library, so a leaf may leave it at 0.
	Score float64 `json:"score,omitempty"`
}

// BranchError names a branch that did not answer a search, with the kind and the message of its failure.
type BranchError struct {
	Path    string `json:"path"`
	Kind    Kind   `json:"kind"`
	Message string `json:"message"`
}

// DescribeParams are the params of a describe request.
type DescribeParams struct {
	// Path names a tool or a library, and empty describes the receiving library.
	Path string `json:"path"`
}

// Description is the result of a describe. Kind is "tool" or "library", and each kind uses its own fields.
type Description struct {
	Kind string `json:"kind"`
	// ID is the path from the receiving library. A leaf sends a tool's segment, and sends it empty for itself.
	ID string `json:"id,omitempty"`
	// Name is a library's own config name, and is empty for a tool.
	Name        string `json:"name,omitempty"`
	Title       string `json:"title,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Description string `json:"description,omitempty"`
	// Protocol is the protocol major that a library speaks, and is empty for a tool.
	Protocol string `json:"protocol,omitempty"`
	// InputSchema is a tool's JSON Schema object, and is empty for a library.
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
	// Source names a tool's provider without a fetch time, and is nil for a library.
	Source *Source `json:"source,omitempty"`
	// Children lists a library's direct children, and is empty for a tool.
	Children []Child `json:"children,omitempty"`
	// Via lists the library names that a tool's description came through, leaf first, and is empty for a library.
	Via []string `json:"via,omitempty"`
}

// Child is one direct child of a library: a tool or a mounted library.
type Child struct {
	Name string `json:"name"`
	// Kind is "tool" or "library".
	Kind string `json:"kind"`
	// Title is a tool's title, and is empty for a library.
	Title string `json:"title,omitempty"`
}

// CallParams are the params of a call request.
type CallParams struct {
	Path string `json:"path"`
	// Args is the tool's argument object, and a missing value means an empty object.
	Args json.RawMessage `json:"args,omitempty"`
}

// CallResult is the result of a call, with the provenance that every result carries.
type CallResult struct {
	Content json.RawMessage `json:"content"`
	Source  Source          `json:"source"`
	// Via lists the library names that the result came through, leaf first.
	Via []string `json:"via"`
}

// LicenseUnknown is the license of a source whose provider states no license.
const LicenseUnknown = "unknown"

// Source names where data came from and under which license. CheckSource states the rules for each field.
type Source struct {
	URL string `json:"url"`
	// License is an SPDX id, an https URL of the terms, or LicenseUnknown.
	License string `json:"license"`
	// FetchedAt is the RFC 3339 UTC time of the fetch from the provider, and is empty in a tool description.
	FetchedAt string `json:"fetched_at,omitempty"`
}

// checkParams returns the error that req's params break first, or nil when they are valid for req's op.
func checkParams(req Request) *Error {
	switch req.Op {
	case OpSearch:
		var p SearchParams
		if err := decodeParams(req.Params, &p); err != nil {
			return err
		}
		return checkSearch(p)
	case OpDescribe:
		var p DescribeParams
		if err := decodeParams(req.Params, &p); err != nil {
			return err
		}
		return checkPath("path", p.Path)
	default:
		var p CallParams
		if err := decodeParams(req.Params, &p); err != nil {
			return err
		}
		return checkPath("path", p.Path)
	}
}

// decodeParams stores raw in p, and leaves p at its zero value when the request has no params.
// CONTRACT: encoding/json.Unmarshal sets the type of p, because each op has its own params type.
func decodeParams(raw json.RawMessage, p any) *Error {
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, p); err != nil {
		return &Error{Kind: KindBadRequest, Message: "decode the params: " + err.Error()}
	}
	return nil
}

func checkSearch(p SearchParams) *Error {
	if len(p.Query) > MaxQueryBytes {
		return &Error{Kind: KindBadRequest, Message: fmt.Sprintf("the query is longer than %d bytes", MaxQueryBytes)}
	}
	if p.Limit != 0 && (p.Limit < MinSearchLimit || p.Limit > MaxSearchLimit) {
		return &Error{Kind: KindBadRequest, Message: fmt.Sprintf("the limit must be %d to %d", MinSearchLimit, MaxSearchLimit)}
	}
	return checkPath("in", p.In)
}

// checkPath returns the ParsePath error of the params field named field, with the field name in its message.
func checkPath(field, path string) *Error {
	_, err := ParsePath(path)
	var pathErr *Error
	if !errors.As(err, &pathErr) {
		return nil
	}
	return &Error{Kind: pathErr.Kind, Message: field + ": " + pathErr.Message}
}
