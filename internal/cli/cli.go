// Package cli parses the sctx command line and runs one command.
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/JacobJNilsson/simple-context/internal/config"
)

// The exit codes of every sctx command.
const (
	exitOK     = 0
	exitError  = 1
	exitMisuse = 2
)

const usage = `Usage: sctx [--home <dir>] <command> [arguments]

Global flags:
  --home <dir>        Use this home folder instead of $SCTX_HOME or ~/.sctx.

Commands:
  config              Print the merged config. Secrets print as <set> or <unset>.
  version, --version  Print the version.
  help, --help        Print this usage.
`

// errNoHomeFolder reports a --home flag without a folder after it.
var errNoHomeFolder = errors.New("--home needs a folder")

// Run runs the command that args name and returns the exit code.
// No command reads stdin yet, so stdin is unused.
func Run(args []string, getenv func(string) string, _ io.Reader, stdout, stderr io.Writer, version string) int {
	home, args, err := globalFlags(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sctx: %v\n%s", err, usage)
		return exitMisuse
	}
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return exitMisuse
	}
	switch args[0] {
	case "config":
		return printConfig(args[1:], config.Home(home, getenv), getenv, stdout, stderr)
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

// globalFlags returns the folder of --home <dir> or --home=<dir>, and the arguments after the global flags.
// The folder is empty when args start with no --home flag.
func globalFlags(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", args, nil
	}
	if folder, found := strings.CutPrefix(args[0], "--home="); found {
		if folder == "" {
			return "", nil, errNoHomeFolder
		}
		return folder, args[1:], nil
	}
	if args[0] != "--home" {
		return "", args, nil
	}
	if len(args) < 2 || args[1] == "" {
		return "", nil, errNoHomeFolder
	}
	return args[1], args[2:], nil
}

// printConfig runs sctx config: it loads the config of home and prints it.
func printConfig(args []string, home string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		_, _ = fmt.Fprintf(stderr, "sctx: config takes no arguments\n%s", usage)
		return exitMisuse
	}
	c, err := config.Load(home)
	if err == nil {
		err = c.Write(stdout, getenv)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "sctx: %v\n", err)
		return exitError
	}
	return exitOK
}
