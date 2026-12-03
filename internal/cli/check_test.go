// The test in this file checks that sctx check runs the conformance suite against a URL or a command after --.
// It prints one line per check, and any failed check exits 1.
package cli

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// helloLeaf returns a fake leaf named hello with the one tool echo. With badSource every source carries a license that is not valid.
func helloLeaf(badSource bool) fakeleaf.Leaf {
	return fakeleaf.Leaf{Name: "hello", BadSource: badSource, Tools: []fakeleaf.Tool{{
		Name:    "echo",
		Title:   "Echo",
		Summary: "Returns the text it gets.",
		Content: json.RawMessage(`"hi"`),
		Source:  protocol.Source{URL: "https://example.org/echo", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"},
	}}}
}

// leafCommand returns the command that runs the test binary as a stdio child that serves l.
// The env program passes the leaf to the child, because a stdio child inherits no variable of sctx.
func leafCommand(t *testing.T, l fakeleaf.Leaf) []string {
	t.Helper()
	command, env := fakeleaf.Command(t, l)
	return append([]string{"env", env[0]}, command...)
}

// wantSharedChecks is the output of the checks that every target runs, when each passes.
const wantSharedChecks = "ok   describe-root\nok   children\nok   search-all\nok   describe-tools\n" +
	"ok   not-found\nok   unknown-op\nok   unknown-version\nok   unknown-fields\n"

func TestCheck(t *testing.T) {
	server := httptest.NewServer(transport.HTTPHandler(helloLeaf(false), []string{"s3cret-client-token"}))
	t.Cleanup(server.Close)
	getenv := func(name string) string {
		if name == "TEST_TOKEN" {
			return "s3cret-client-token"
		}
		return ""
	}
	cases := []struct {
		name         string
		args         []string
		wantCode     int
		wantStdout   string
		wantInStdout string
		wantStderr   string
	}{
		{
			name:       "a correct command passes every check, pipelining and call included",
			args:       append([]string{"check", "--call", "echo", "--args", `{"text":"hi"}`, "--"}, leafCommand(t, helloLeaf(false))...),
			wantCode:   0,
			wantStdout: wantSharedChecks + "ok   pipelining\nok   call\n",
		},
		{
			name:         "a command with a bad source exits 1 and names the failed check",
			args:         append([]string{"check", "--"}, leafCommand(t, helloLeaf(true))...),
			wantCode:     1,
			wantInStdout: "FAIL describe-tools: ",
		},
		{
			name:       "a URL with the token from --token-env passes every check but pipelining",
			args:       []string{"check", "--token-env", "TEST_TOKEN", server.URL},
			wantCode:   0,
			wantStdout: wantSharedChecks,
		},
		{
			name:         "the stderr lines of a command start with the base name of its program",
			args:         []string{"check", "--", "/bin/sh", "-c", "echo broken >&2"},
			wantCode:     1,
			wantInStdout: "FAIL describe-root: ",
			wantStderr:   "[sh] broken\n",
		},
		{
			name:       "no target is misuse",
			args:       []string{"check"},
			wantCode:   2,
			wantStderr: "sctx: check takes [--token-env <name>] [--call <tool> --args <json>] (<url> | -- <command> [args...])\n" + wantUsage,
		},
		{
			name:       "--args without --call is misuse",
			args:       []string{"check", "--args", "{}", server.URL},
			wantCode:   2,
			wantStderr: "sctx: --args needs --call\n" + wantUsage,
		},
		{
			name:       "--token-env with a command target is misuse",
			args:       []string{"check", "--token-env", "TEST_TOKEN", "--", "env"},
			wantCode:   2,
			wantStderr: "sctx: --token-env needs a URL target\n" + wantUsage,
		},
		{
			name:       "--args that are not JSON is misuse",
			args:       []string{"check", "--call", "echo", "--args", "{text", server.URL},
			wantCode:   2,
			wantStderr: "sctx: the args are not valid JSON\n" + wantUsage,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(tc.args, getenv, strings.NewReader(""), &stdout, &stderr, "1.2.3")

			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d, stdout = %q, stderr = %q", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if tc.wantInStdout == "" && stdout.String() != tc.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if !strings.Contains(stdout.String(), tc.wantInStdout) {
				t.Errorf("stdout = %q, want it to hold %q", stdout.String(), tc.wantInStdout)
			}
			if stderr.String() != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}
