// Package cli parses the sctx command line and runs one command.
package cli

import (
	"fmt"
	"io"
)

// The exit codes of every sctx command.
const (
	exitOK     = 0
	exitMisuse = 2
)

const usage = `Usage: sctx <command> [arguments]

Commands:
  version, --version  Print the version.
  help, --help        Print this usage.
`

// Run runs the command that args name and returns the exit code.
// The skeleton reads neither the environment nor stdin, so getenv and stdin are unused.
func Run(args []string, _ func(string) string, _ io.Reader, stdout, stderr io.Writer, version string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return exitMisuse
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, version)
		return exitOK
	case "help", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return exitOK
	}
	_, _ = fmt.Fprintf(stderr, "sctx: unknown command %q\n%s", args[0], usage)
	return exitMisuse
}
