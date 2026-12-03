package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sync"

	"github.com/JacobJNilsson/simple-context/internal/check"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

const checkUsage = "check takes [--token-env <name>] [--call <tool> --args <json>] (<url> | -- <command> [args...])"

// checkTarget is the library that sctx check runs the suite against.
type checkTarget struct {
	handler protocol.Handler
	// pipelined is check.Options.Pipelined for a command target, and nil for a URL target.
	pipelined func(context.Context, []protocol.Request) ([]protocol.Reply, error)
	// close stops the stdio child of a command target, and does nothing for a URL target.
	close func()
}

// checkArgs are the parsed arguments of sctx check.
type checkArgs struct {
	// url is the URL target, and empty for a command target.
	url string
	// command is the command target after --, and nil for a URL target.
	command []string
	// tokenEnv names the variable that holds the bearer token for a URL target, and empty sends no token.
	tokenEnv string
	callTool string
	// callArgs are the args of the call check, and nil sends none.
	callArgs json.RawMessage
}

// runCheck runs sctx check: it runs the conformance suite against the URL or the command after -- in args.
// It prints one line per check on stdout and returns exit code 1 when a check fails.
func runCheck(args []string, s streams) int {
	parsed, reason := parseCheckArgs(args)
	if reason != "" {
		return misuse(s.stderr, reason)
	}
	token := ""
	if parsed.tokenEnv != "" {
		token = s.getenv(parsed.tokenEnv)
	}
	target, err := openTarget(parsed.url, parsed.command, token, s.stderr)
	if err != nil {
		_, _ = fmt.Fprintf(s.stderr, "sctx: %v\n", err)
		return exitError
	}
	defer target.close()
	opts := check.Options{CallTool: parsed.callTool, CallArgs: parsed.callArgs, Pipelined: target.pipelined}
	return printResults(s.stdout, check.Run(context.Background(), target.handler, opts))
}

// parseCheckArgs returns the parsed arguments of sctx check, or the reason that they are misuse.
func parseCheckArgs(args []string) (checkArgs, string) {
	var parsed checkArgs
	if i := slices.Index(args, "--"); i >= 0 {
		args, parsed.command = args[:i], args[i+1:]
	}
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&parsed.tokenEnv, "token-env", "", "the variable that holds the bearer token for a URL")
	flags.StringVar(&parsed.callTool, "call", "", "the tool that the call check calls")
	callArgs := flags.String("args", "", "the args JSON of the call check")
	if err := flags.Parse(args); err != nil || !oneTarget(flags.NArg(), parsed.command) {
		return parsed, checkUsage
	}
	parsed.url = flags.Arg(0)
	switch {
	case *callArgs == "":
	case parsed.callTool == "":
		return parsed, "--args needs --call"
	case !json.Valid([]byte(*callArgs)):
		return parsed, "the args are not valid JSON"
	default:
		parsed.callArgs = json.RawMessage(*callArgs)
	}
	if parsed.command != nil && parsed.tokenEnv != "" {
		return parsed, "--token-env needs a URL target"
	}
	return parsed, ""
}

// oneTarget reports whether the arguments name exactly one target: one URL argument, or a command after -- and no URL.
func oneTarget(urlArgs int, command []string) bool {
	if command != nil {
		return urlArgs == 0 && len(command) > 0
	}
	return urlArgs == 1
}

// openTarget returns a stdio client for command when it is not nil, and an HTTP client for url with token otherwise.
func openTarget(url string, command []string, token string, stderr io.Writer) (checkTarget, error) {
	if command == nil {
		client, err := transport.NewHTTPClient(url, token)
		return checkTarget{handler: client, close: func() {}}, err
	}
	client := transport.NewStdioClient(transport.StdioMount{Command: command, Stderr: stderr, Name: filepath.Base(command[0])})
	return checkTarget{
		handler:   client,
		pipelined: pipelined(client),
		// The exit error of the child is not a check result, so Close's error is dropped.
		close: func() { _ = client.Close() },
	}, nil
}

// pipelined returns a check.Options.Pipelined that sends each request through client from its own goroutine.
// No request waits for the reply to another before it is sent.
func pipelined(client *transport.StdioClient) func(context.Context, []protocol.Request) ([]protocol.Reply, error) {
	return func(ctx context.Context, reqs []protocol.Request) ([]protocol.Reply, error) {
		replies := make([]protocol.Reply, len(reqs))
		var wg sync.WaitGroup
		for i, req := range reqs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				replies[i] = client.Handle(ctx, req)
			}()
		}
		wg.Wait()
		return replies, nil
	}
}

// printResults prints "ok   <name>" or "FAIL <name>: <reason>" for each result, and returns exit code 1 when any failed.
func printResults(stdout io.Writer, results []check.Result) int {
	code := exitOK
	for _, r := range results {
		if r.Err != nil {
			_, _ = fmt.Fprintf(stdout, "FAIL %s: %v\n", r.Name, r.Err)
			code = exitError
			continue
		}
		_, _ = fmt.Fprintf(stdout, "ok   %s\n", r.Name)
	}
	return code
}
