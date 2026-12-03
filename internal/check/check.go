// Package check holds the conformance suite, which tells an adapter author whether a library keeps the protocol.
package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// Options are the optional parts of the suite.
type Options struct {
	// CallTool is the tool that the call check calls, and empty skips the call check.
	CallTool string
	// CallArgs are the args of that call, and nil sends none.
	CallArgs json.RawMessage
	// Pipelined sends every request before it reads a reply, and returns the replies in request order.
	// Only a stdio target can run it, so nil skips the pipelining check.
	Pipelined func(ctx context.Context, reqs []protocol.Request) ([]protocol.Reply, error)
}

// Result is the outcome of one named check. Err is nil when the check passed, and holds the reason otherwise.
type Result struct {
	Name string
	Err  error
}

// maxDescribedTools caps the tool describes of one run, so a library with many tools still gets a short run.
const maxDescribedTools = 20

// errNoRoot fails each check that reads the root description when describe-root failed.
var errNoRoot = errors.New("describe-root failed, so this check has no root description to read")

// suite holds the target of one run and the root description that later checks read.
type suite struct {
	ctx     context.Context
	target  protocol.Handler
	opts    Options
	root    protocol.Description
	rootErr error
}

// Run sends the checks of the adapter contract to target and returns one Result per check, in a fixed order.
// It skips pipelining when opts.Pipelined is nil, and call when opts.CallTool is empty.
func Run(ctx context.Context, target protocol.Handler, opts Options) []Result {
	s := &suite{ctx: ctx, target: target, opts: opts}
	s.root, s.rootErr = s.describeRoot()
	results := []Result{
		{Name: "describe-root", Err: s.rootErr},
		{Name: "children", Err: s.needRoot(s.children)},
		{Name: "search-all", Err: s.needRoot(s.searchAll)},
		{Name: "describe-tools", Err: s.needRoot(s.describeTools)},
		{Name: "not-found", Err: s.wantError(protocol.KindNotFound, func(req *protocol.Request) {
			req.Params = json.RawMessage(`{"path":"zz-no-such-tool"}`)
		})},
		{Name: "unknown-op", Err: s.wantError(protocol.KindBadRequest, func(req *protocol.Request) { req.Op = "zz" })},
		{Name: "unknown-version", Err: s.unknownVersion()},
		{Name: "unknown-fields", Err: s.needRoot(s.unknownFields)},
	}
	if opts.Pipelined != nil {
		results = append(results, Result{Name: "pipelining", Err: s.pipelining()})
	}
	if opts.CallTool != "" {
		results = append(results, Result{Name: "call", Err: s.needRoot(s.call)})
	}
	return results
}

// needRoot runs check, or returns errNoRoot without a run when describe-root failed.
func (s *suite) needRoot(check func() error) error {
	if s.rootErr != nil {
		return errNoRoot
	}
	return check()
}

// send sends op with params to the target and stores the result in v. It fails when the reply does not echo the request id.
// CONTRACT: protocol.NewRequest and encoding/json set the types of params and v, because each op has its own types.
func (s *suite) send(op string, params, v any) error {
	req, err := protocol.NewRequest(op, params)
	if err != nil {
		return err
	}
	reply := s.target.Handle(s.ctx, req)
	if reply.ID != req.ID {
		return fmt.Errorf("the reply id is %q, want %q", reply.ID, req.ID)
	}
	return reply.Decode(v)
}

// wantError sends describe "" after change alters it, and fails unless the reply is an error of kind want.
func (s *suite) wantError(want protocol.Kind, change func(*protocol.Request)) error {
	_, err := s.sendForError(want, change)
	return err
}

// sendForError sends describe "" after change alters it, and returns the reply's error, or an error when that error is not of kind want.
func (s *suite) sendForError(want protocol.Kind, change func(*protocol.Request)) (*protocol.Error, error) {
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{})
	if err != nil {
		return nil, err
	}
	change(&req)
	reply := s.target.Handle(s.ctx, req)
	if reply.OK {
		return nil, fmt.Errorf("the reply is ok, want error kind %s", want)
	}
	if reply.Error == nil || reply.Error.Kind != want {
		return nil, fmt.Errorf("the reply error is %v, want kind %s", reply.Error, want)
	}
	return reply.Error, nil
}

func (s *suite) describeRoot() (protocol.Description, error) {
	var d protocol.Description
	if err := s.send(protocol.OpDescribe, protocol.DescribeParams{}, &d); err != nil {
		return d, err
	}
	switch {
	case d.Kind != "library":
		return d, fmt.Errorf("kind is %q, want \"library\"", d.Kind)
	case !protocol.ValidSegment(d.Name):
		return d, fmt.Errorf("name %q is not a path segment", d.Name)
	case d.Protocol != protocol.Version:
		return d, fmt.Errorf("protocol is %q, want %q", d.Protocol, protocol.Version)
	}
	return d, nil
}

func (s *suite) children() error {
	seen := map[string]bool{}
	for _, child := range s.root.Children {
		if !protocol.ValidSegment(child.Name) {
			return fmt.Errorf("child name %q is not a path segment", child.Name)
		}
		if seen[child.Name] {
			return fmt.Errorf("child name %q appears more than once", child.Name)
		}
		seen[child.Name] = true
	}
	return nil
}

// tools returns the names of the root's children of kind tool.
func (s *suite) tools() []string {
	var names []string
	for _, child := range s.root.Children {
		if child.Kind == "tool" {
			names = append(names, child.Name)
		}
	}
	return names
}

func (s *suite) searchAll() error {
	var result protocol.SearchResult
	if err := s.send(protocol.OpSearch, protocol.SearchParams{Limit: protocol.MaxSearchLimit}, &result); err != nil {
		return err
	}
	found := map[string]bool{}
	for _, hit := range result.Hits {
		if err := checkHit(hit); err != nil {
			return err
		}
		found[hit.ID] = true
	}
	for _, tool := range s.tools() {
		if !found[tool] {
			return fmt.Errorf("the tool %q is missing from the hits", tool)
		}
	}
	return nil
}

func checkHit(hit protocol.Hit) error {
	if path, err := protocol.ParsePath(hit.ID); err != nil || len(path) == 0 {
		return fmt.Errorf("hit id %q is not a valid path", hit.ID)
	}
	if hit.Title == "" || utf8.RuneCountInString(hit.Title) > protocol.MaxTitleRunes {
		return fmt.Errorf("the title of hit %q must hold 1 to %d runes", hit.ID, protocol.MaxTitleRunes)
	}
	if utf8.RuneCountInString(hit.Summary) > protocol.MaxSummaryRunes {
		return fmt.Errorf("the summary of hit %q holds more than %d runes", hit.ID, protocol.MaxSummaryRunes)
	}
	return nil
}

func (s *suite) describeTools() error {
	tools := s.tools()
	if len(tools) > maxDescribedTools {
		tools = tools[:maxDescribedTools]
	}
	for _, tool := range tools {
		var d protocol.Description
		if err := s.send(protocol.OpDescribe, protocol.DescribeParams{Path: tool}, &d); err != nil {
			return fmt.Errorf("describe %s: %w", tool, err)
		}
		if err := checkTool(d, tool, s.root.Name); err != nil {
			return fmt.Errorf("describe %s: %w", tool, err)
		}
	}
	return nil
}

// checkTool returns the first rule of the adapter contract that the describe d of the tool named tool breaks, in the library named library.
func checkTool(d protocol.Description, tool, library string) error {
	if d.Kind != "tool" {
		return fmt.Errorf("kind is %q, want \"tool\"", d.Kind)
	}
	if d.ID != tool {
		return fmt.Errorf("id is %q, want %q", d.ID, tool)
	}
	var schema struct {
		Type string `json:"type"`
	}
	if len(d.InputSchema) > protocol.MaxInputSchemaBytes || json.Unmarshal(d.InputSchema, &schema) != nil || schema.Type != "object" {
		return errors.New(`input_schema must be a JSON object of at most 64 KiB whose type is "object"`)
	}
	if d.Source == nil {
		return errors.New("source is missing")
	}
	if err := protocol.CheckSource(*d.Source, false); err != nil {
		return err
	}
	if !slices.Equal(d.Via, []string{library}) {
		return fmt.Errorf("via is %q, want [%q]", d.Via, library)
	}
	return nil
}

func (s *suite) unknownVersion() error {
	replyErr, err := s.sendForError(protocol.KindUnsupportedVersion, func(req *protocol.Request) { req.Version = "99" })
	if err != nil {
		return err
	}
	if !slices.Contains(replyErr.Supported, protocol.Version) {
		return fmt.Errorf("supported is %q, want it to hold %q", replyErr.Supported, protocol.Version)
	}
	return nil
}

// unknownFields sends describe "" with a params field that no version 1 reader knows, and wants the describe-root reply.
func (s *suite) unknownFields() error {
	var d protocol.Description
	params := map[string]any{"path": "", "zz_unknown_field": true}
	if err := s.send(protocol.OpDescribe, params, &d); err != nil {
		return err
	}
	got, err := json.Marshal(d)
	if err != nil {
		return err
	}
	want, err := json.Marshal(s.root)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("the reply is %s, want the describe-root reply %s", got, want)
	}
	return nil
}

func (s *suite) pipelining() error {
	first, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{})
	if err != nil {
		return err
	}
	second, err := protocol.NewRequest(protocol.OpSearch, protocol.SearchParams{})
	if err != nil {
		return err
	}
	reqs := []protocol.Request{first, second}
	replies, err := s.opts.Pipelined(s.ctx, reqs)
	if err != nil {
		return err
	}
	if len(replies) != len(reqs) {
		return fmt.Errorf("got %d replies to %d requests", len(replies), len(reqs))
	}
	for i, reply := range replies {
		if reply.ID != reqs[i].ID {
			return fmt.Errorf("the reply to the %s request has id %q, want %q", reqs[i].Op, reply.ID, reqs[i].ID)
		}
		var result json.RawMessage
		if err := reply.Decode(&result); err != nil {
			return fmt.Errorf("the %s request failed: %w", reqs[i].Op, err)
		}
	}
	return nil
}

func (s *suite) call() error {
	var result protocol.CallResult
	params := protocol.CallParams{Path: s.opts.CallTool, Args: s.opts.CallArgs}
	if err := s.send(protocol.OpCall, params, &result); err != nil {
		return err
	}
	if err := protocol.CheckSource(result.Source, true); err != nil {
		return err
	}
	if len(result.Via) == 0 || result.Via[0] != s.root.Name {
		return fmt.Errorf("via is %q, want it to start with %q", result.Via, s.root.Name)
	}
	return nil
}
