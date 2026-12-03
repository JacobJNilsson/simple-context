// Package fakeleaf holds fake leaf libraries that follow the adapter contract, for the tests of other packages.
package fakeleaf

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// Tool is one tool of a fake leaf.
type Tool struct {
	// Name is the tool's single-segment id.
	Name    string
	Title   string
	Summary string
	// Content is what a call of the tool returns, and nil returns JSON null.
	Content json.RawMessage
	// Source is what a call returns as its source. A describe returns it without FetchedAt.
	Source protocol.Source
}

// Leaf is a fake leaf library. Its zero options give a leaf that answers every request by the contract.
type Leaf struct {
	Name  string
	Tools []Tool
	// Fail is the error kind that every request gets, and empty means the leaf answers normally.
	Fail protocol.Kind
	// Delay is how long the leaf waits before it answers, so a test can pass a deadline.
	Delay time.Duration
	// BadSource makes every tool describe and call carry the license "MIT license", which is not a valid license.
	BadSource bool
	// DuplicateChild makes describe "" list the first tool twice, which breaks the clash rule.
	DuplicateChild bool
	// NotFoundKind is the error kind for a path that names no tool, and empty gives not_found as the contract asks.
	NotFoundKind protocol.Kind
}

// inputSchema is the input schema of every tool of a fake leaf.
var inputSchema = json.RawMessage(`{"type":"object"}`)

// Handle answers req by the adapter contract, after Delay, or with Fail when it is set.
func (l Leaf) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	if l.Delay > 0 {
		select {
		case <-time.After(l.Delay):
		case <-ctx.Done():
			return protocol.Failure(req, &protocol.Error{Kind: protocol.KindTimeout, Message: "the deadline passed"})
		}
	}
	if err := protocol.CheckRequest(req); err != nil {
		return protocol.Failure(req, err)
	}
	if l.Fail != "" {
		return protocol.Failure(req, &protocol.Error{Kind: l.Fail, Message: "the fake leaf fails every request"})
	}
	switch req.Op {
	case protocol.OpSearch:
		return l.search(req)
	case protocol.OpDescribe:
		return l.describe(req)
	default:
		return l.call(req)
	}
}

func (l Leaf) search(req protocol.Request) protocol.Reply {
	var p protocol.SearchParams
	decodeParams(req, &p)
	if p.In != "" {
		return protocol.Failure(req, &protocol.Error{Kind: protocol.KindNotFound, Message: "a leaf has no branches", Path: p.In})
	}
	hits := []protocol.Hit{}
	for _, t := range l.Tools {
		hits = append(hits, protocol.Hit{ID: t.Name, Title: t.Title, Summary: t.Summary})
	}
	return protocol.Success(req, protocol.SearchResult{Hits: hits})
}

func (l Leaf) describe(req protocol.Request) protocol.Reply {
	var p protocol.DescribeParams
	decodeParams(req, &p)
	if p.Path == "" {
		children := []protocol.Child{}
		for _, t := range l.Tools {
			children = append(children, protocol.Child{Name: t.Name, Kind: "tool", Title: t.Title})
		}
		if l.DuplicateChild && len(children) > 0 {
			children = append(children, children[0])
		}
		return protocol.Success(req, protocol.Description{Kind: "library", Name: l.Name, Protocol: protocol.Version, Children: children})
	}
	t, ok := l.tool(p.Path)
	if !ok {
		return l.notFound(req, p.Path)
	}
	source := l.source(t)
	source.FetchedAt = ""
	return protocol.Success(req, protocol.Description{
		Kind:        "tool",
		ID:          t.Name,
		Title:       t.Title,
		Summary:     t.Summary,
		Description: t.Summary,
		InputSchema: inputSchema,
		Source:      &source,
		Via:         []string{l.Name},
	})
}

func (l Leaf) call(req protocol.Request) protocol.Reply {
	var p protocol.CallParams
	decodeParams(req, &p)
	t, ok := l.tool(p.Path)
	if !ok {
		return l.notFound(req, p.Path)
	}
	content := t.Content
	if content == nil {
		content = json.RawMessage("null")
	}
	return protocol.Success(req, protocol.CallResult{Content: content, Source: l.source(t), Via: []string{l.Name}})
}

// tool returns the tool whose name is path.
func (l Leaf) tool(path string) (Tool, bool) {
	for _, t := range l.Tools {
		if t.Name == path {
			return t, true
		}
	}
	return Tool{}, false
}

// source returns t's source, with the invalid license when BadSource is set.
func (l Leaf) source(t Tool) protocol.Source {
	if l.BadSource {
		t.Source.License = "MIT license"
	}
	return t.Source
}

// decodeParams stores req's params in p. Handle has run protocol.CheckRequest, which decoded the same params, so no error can occur.
// CONTRACT: encoding/json.Unmarshal sets the type of p, because each op has its own params type.
func decodeParams(req protocol.Request, p any) {
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, p)
	}
}

// notFound returns the reply for a path that names no tool, with NotFoundKind when it is set.
func (l Leaf) notFound(req protocol.Request, path string) protocol.Reply {
	kind := protocol.KindNotFound
	if l.NotFoundKind != "" {
		kind = l.NotFoundKind
	}
	return protocol.Failure(req, &protocol.Error{Kind: kind, Message: fmt.Sprintf("no tool named %q", path), Path: path})
}
