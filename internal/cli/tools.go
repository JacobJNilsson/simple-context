package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/library"
	"github.com/JacobJNilsson/simple-context/internal/mcp"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/render"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// textSearchLimit is the default limit of search in text mode, which keeps the hit list short for an agent's context.
const textSearchLimit = 10

// streams holds what a command reads and writes besides its arguments.
type streams struct {
	home   string
	getenv func(string) string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

// search runs sctx search: it searches the branch of --in, or the whole tree, for the query words in args.
// Text mode asks for textSearchLimit hits when --limit is not set, and --json leaves the default to the library.
func search(args []string, s streams) int {
	flags, asJSON := toolFlags("search")
	in := flags.String("in", "", "search only the branch at this path")
	limit := flags.Int("limit", 0, "the most hits to return")
	if err := flags.Parse(args); err != nil {
		return misuse(s.stderr, "search takes [--in <path>] [--limit <n>] [--json] <query words...>")
	}
	params := protocol.SearchParams{Query: strings.Join(flags.Args(), " "), In: *in, Limit: *limit}
	if params.Limit == 0 && !*asJSON {
		params.Limit = textSearchLimit
	}
	return exchange(s, protocol.OpSearch, params, *asJSON, func(w io.Writer, r protocol.SearchResult) {
		render.Search(w, r, render.SearchSummaryRunes)
	})
}

// describe runs sctx describe: it describes the tool or library at the path in args, or the root when args name no path.
func describe(args []string, s streams) int {
	flags, asJSON := toolFlags("describe")
	if err := flags.Parse(args); err != nil || flags.NArg() > 1 {
		return misuse(s.stderr, "describe takes [--json] [<path>]")
	}
	return exchange(s, protocol.OpDescribe, protocol.DescribeParams{Path: flags.Arg(0)}, *asJSON, render.Describe)
}

// call runs sctx call: it calls the tool at the path in args, with the args JSON from args, from stdin for "-", or none.
func call(args []string, s streams) int {
	flags, asJSON := toolFlags("call")
	if err := flags.Parse(args); err != nil || flags.NArg() < 1 || flags.NArg() > 2 {
		return misuse(s.stderr, "call takes [--json] <path> [<args json> | -]")
	}
	params := protocol.CallParams{Path: flags.Arg(0)}
	switch {
	case flags.NArg() < 2:
	case flags.Arg(1) == "-":
		raw, err := io.ReadAll(s.stdin)
		if err != nil {
			_, _ = fmt.Fprintf(s.stderr, "sctx: read the args from stdin: %v\n", err)
			return exitError
		}
		params.Args = raw
	default:
		params.Args = json.RawMessage(flags.Arg(1))
	}
	if params.Args != nil && !json.Valid(params.Args) {
		return misuse(s.stderr, "the args are not valid JSON")
	}
	return exchange(s, protocol.OpCall, params, *asJSON, func(w io.Writer, r protocol.CallResult) {
		render.Call(w, r, render.CallOutputBytes)
	})
}

// serveMCP runs sctx mcp: it serves the root library as three MCP tools on stdin and stdout until stdin ends.
func serveMCP(args []string, s streams, version string) int {
	if len(args) > 0 {
		return misuse(s.stderr, "mcp takes no arguments")
	}
	lib, err := root(s.home, s.getenv, s.stderr)
	if err != nil {
		_, _ = fmt.Fprintf(s.stderr, "sctx: %v\n", err)
		return exitError
	}
	// The exit errors of stdio children are not the command's result, so Close's error is dropped.
	defer func() { _ = lib.Close() }()
	if err := mcp.Serve(context.Background(), lib.Handler, s.stdin, s.stdout, version); err != nil {
		_, _ = fmt.Fprintf(s.stderr, "sctx: %v\n", err)
		return exitError
	}
	return exitOK
}

// toolFlags returns the flag set of describe or call, and the value of its --json flag.
// The flag set prints nothing, because misuse prints the usage.
func toolFlags(name string) (*flag.FlagSet, *bool) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags, flags.Bool("json", false, "print the result or the error as one line of JSON")
}

// exchange sends one request for op to the root library and prints the reply.
// With asJSON it prints the result or the error as one line on stdout, and otherwise the text of the result on stdout or of the error on stderr.
// It returns exit code 1 when the reply is an error.
// CONTRACT: encoding/json.Marshal sets the type of params, because each op has its own params type.
func exchange[T any](s streams, op string, params any, asJSON bool, text func(io.Writer, T)) int {
	lib, err := root(s.home, s.getenv, s.stderr)
	if err != nil {
		_, _ = fmt.Fprintf(s.stderr, "sctx: %v\n", err)
		return exitError
	}
	// The exit errors of stdio children are not the command's result, so Close's error is dropped.
	defer func() { _ = lib.Close() }()
	req, err := protocol.NewRequest(op, params)
	if err != nil {
		_, _ = fmt.Fprintf(s.stderr, "sctx: %v\n", err)
		return exitError
	}
	reply := lib.Handler.Handle(context.Background(), req)
	if asJSON {
		return printJSON(s.stdout, reply)
	}
	var result T
	if err := reply.Decode(&result); err != nil {
		_, _ = io.WriteString(s.stderr, "sctx: ")
		render.Error(s.stderr, asProtocolError(err))
		return exitError
	}
	text(s.stdout, result)
	return exitOK
}

// printJSON prints the result of reply, or its error, as one line of JSON, and returns exit code 1 for an error.
func printJSON(stdout io.Writer, reply protocol.Reply) int {
	var result json.RawMessage
	code := exitOK
	if err := reply.Decode(&result); err != nil {
		result, _ = json.Marshal(asProtocolError(err))
		code = exitError
	}
	var line bytes.Buffer
	if json.Compact(&line, result) != nil {
		line.Write(result)
	}
	_, _ = fmt.Fprintf(stdout, "%s\n", line.Bytes())
	return code
}

// asProtocolError returns err as a *protocol.Error, and wraps any other error in kind internal.
func asProtocolError(err error) *protocol.Error {
	var perr *protocol.Error
	if errors.As(err, &perr) {
		return perr
	}
	return &protocol.Error{Kind: protocol.KindInternal, Message: err.Error()}
}

// root returns the root library. The caller closes it, which stops its stdio mounts.
// With SCTX_URL set, the root is the library at that URL, reached with the token in SCTX_TOKEN, and config is not read.
// Otherwise the root is the library that the config of home describes.
func root(home string, getenv func(string) string, stderr io.Writer) (*library.Library, error) {
	if url := getenv("SCTX_URL"); url != "" {
		client, err := transport.NewHTTPClient(url, getenv("SCTX_TOKEN"))
		if err != nil {
			return nil, fmt.Errorf("SCTX_URL: %w", err)
		}
		return &library.Library{Handler: client}, nil
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, err
	}
	return library.Open(cfg, getenv, stderr)
}
