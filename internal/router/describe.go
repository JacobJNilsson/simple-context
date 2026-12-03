package router

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"unicode/utf8"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// describe answers a describe: the router itself for an empty path, and the checked reply of the mount for a longer one.
func (r *Router) describe(ctx context.Context, req protocol.Request) protocol.Reply {
	var p protocol.DescribeParams
	if len(req.Params) > 0 {
		// CheckRequest has decoded and checked the same params, so neither this call nor ParsePath fails.
		_ = json.Unmarshal(req.Params, &p)
	}
	path, _ := protocol.ParsePath(p.Path)
	if len(path) == 0 {
		return protocol.Success(req, r.self())
	}
	mount, err := r.mount(path)
	if err != nil {
		return protocol.Failure(req, err)
	}
	reply := r.forward(ctx, req, mount, protocol.DescribeParams{Path: path[1:].String()})
	d, err := r.fromMount(path[0], reply)
	if err != nil {
		return protocol.Failure(req, err)
	}
	return protocol.Success(req, d)
}

// self returns the router's own library description, with each mount as a library child in name order.
func (r *Router) self() protocol.Description {
	children := make([]protocol.Child, 0, len(r.mounts))
	for name := range r.mounts {
		children = append(children, protocol.Child{Name: name, Kind: "library"})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].Name < children[j].Name })
	return protocol.Description{
		Kind:        "library",
		Name:        r.name,
		Protocol:    protocol.Version,
		Description: r.opts.Description,
		Children:    children,
	}
}

// fromMount checks the describe reply of the mount named mount and returns it as seen from the router.
// The id gets the mount's name as prefix, the strings get cleaned, and a tool gets the router's hop in via.
func (r *Router) fromMount(mount string, reply protocol.Reply) (protocol.Description, *protocol.Error) {
	var d protocol.Description
	if !reply.OK {
		return d, prefixError(mount, reply.Error)
	}
	if err := reply.Decode(&d); err != nil {
		return d, badReply(mount, err.Error())
	}
	var problem error
	switch d.Kind {
	case "tool":
		problem = checkTool(d)
		d.Via = r.addHop(d.Via)
	case "library":
		problem = checkLibrary(d)
		d.Via = nil
	default:
		problem = errors.New(`kind must be "tool" or "library"`)
	}
	if problem != nil {
		return d, badReply(mount, problem.Error())
	}
	d.ID = join(mount, d.ID)
	return clean(d), nil
}

// checkTool returns the first rule of a tool describe that d breaks, or nil when d keeps them all.
func checkTool(d protocol.Description) error {
	if d.Source == nil {
		return errors.New("source is missing")
	}
	if err := protocol.CheckSource(*d.Source, false); err != nil {
		return err
	}
	if len(d.InputSchema) > protocol.MaxInputSchemaBytes {
		return errors.New("input_schema is over 64 KiB")
	}
	var schema struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(d.InputSchema, &schema); err != nil || schema.Type != "object" {
		return errors.New(`input_schema must be a JSON object whose type is "object"`)
	}
	if len(d.Via) == 0 {
		return errors.New("via is missing or empty")
	}
	return nil
}

// checkLibrary returns the first rule of a library describe that d breaks, or nil when d keeps them all.
func checkLibrary(d protocol.Description) error {
	if !protocol.ValidSegment(d.Name) {
		return errors.New("name must be a path segment")
	}
	for _, child := range d.Children {
		if !protocol.ValidSegment(child.Name) {
			return errors.New("each child name must be a path segment")
		}
	}
	return nil
}

// clean returns d without control characters and with each text cut to its limit, so a mount cannot write terminal escape codes.
func clean(d protocol.Description) protocol.Description {
	d.ID = withoutControl(d.ID)
	d.Protocol = withoutControl(d.Protocol)
	for i := range d.Via {
		d.Via[i] = withoutControl(d.Via[i])
	}
	d.Title = protocol.Clean(d.Title, protocol.MaxTitleRunes)
	d.Summary = protocol.Clean(d.Summary, protocol.MaxSummaryRunes)
	d.Description = cutBytes(withoutControl(d.Description), protocol.MaxDescriptionBytes)
	for i := range d.Children {
		d.Children[i].Kind = withoutControl(d.Children[i].Kind)
		d.Children[i].Title = protocol.Clean(d.Children[i].Title, protocol.MaxTitleRunes)
	}
	return d
}

// withoutControl returns s without control characters and cuts nothing, because s never holds more runes than bytes.
func withoutControl(s string) string {
	return protocol.Clean(s, len(s))
}

// cutBytes returns s when it fits in maxBytes, and otherwise its longest prefix of whole runes that fits with "…" after it.
func cutBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	const ellipsis = "…"
	cut := maxBytes - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
