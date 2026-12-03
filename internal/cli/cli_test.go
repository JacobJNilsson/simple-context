package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// wantUsage is the usage that help prints on stdout and that misuse prints on stderr.
const wantUsage = `Usage: sctx [--home <dir>] <command> [arguments]

Global flags:
  --home <dir>        Use this home folder instead of $SCTX_HOME or ~/.sctx.

Commands:
  config              Print the merged config. Secrets print as <set> or <unset>.
  version, --version  Print the version.
  help, --help        Print this usage.
`

// TestRun checks the exit code and the output of each command, and of each misuse.
func TestRun(t *testing.T) {
	badHome := writeConfig(t, "name = \"Local\"\n")
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "version prints the version", args: []string{"version"}, wantCode: 0, wantStdout: "1.2.3\n"},
		{name: "--version prints the version", args: []string{"--version"}, wantCode: 0, wantStdout: "1.2.3\n"},
		{name: "help prints the usage", args: []string{"help"}, wantCode: 0, wantStdout: wantUsage},
		{name: "--help prints the usage", args: []string{"--help"}, wantCode: 0, wantStdout: wantUsage},
		{name: "no command is misuse", args: nil, wantCode: 2, wantStderr: wantUsage},
		{
			name:       "an unknown command is misuse",
			args:       []string{"frobnicate"},
			wantCode:   2,
			wantStderr: "sctx: unknown command \"frobnicate\"\n" + wantUsage,
		},
		{
			name:       "a config that does not load exits 1",
			args:       []string{"--home", badHome, "config"},
			wantCode:   1,
			wantStderr: "sctx: config: " + filepath.Join(badHome, "config.toml") + ": name: the name must match [a-z0-9][a-z0-9_-]{0,47}\n",
		},
		{
			name:       "an argument after config is misuse",
			args:       []string{"--home=" + badHome, "config", "extra"},
			wantCode:   2,
			wantStderr: "sctx: config takes no arguments\n" + wantUsage,
		},
		{name: "--home without a folder is misuse", args: []string{"--home"}, wantCode: 2, wantStderr: "sctx: --home needs a folder\n" + wantUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer

			code := Run(tc.args, func(string) string { return "" }, strings.NewReader(""), &stdout, &stderr, "1.2.3")

			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d", code, tc.wantCode)
			}
			if stdout.String() != tc.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if stderr.String() != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}
