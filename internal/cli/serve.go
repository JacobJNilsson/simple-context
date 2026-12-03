package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/library"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// serve runs sctx serve: it serves the library of the config of home on its listeners, or on stdin and stdout with --stdio.
// It serves until an interrupt or a terminate signal, or until stdin ends with --stdio.
func serve(args []string, s streams) int {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	stdio := flags.Bool("stdio", false, "serve on stdin and stdout")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return misuse(s.stderr, "serve takes [--stdio]")
	}
	cfg, err := config.Load(s.home)
	if err != nil {
		return fail(s.stderr, err)
	}
	lib, err := library.Open(cfg, s.getenv, s.stderr)
	if err != nil {
		return fail(s.stderr, err)
	}
	// The exit errors of stdio children are not the command's result, so Close's error is dropped.
	defer func() { _ = lib.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *stdio {
		err = transport.ServeStdio(ctx, lib.Handler, s.stdin, s.stdout)
	} else {
		err = library.Serve(ctx, lib, cfg.Listen, s.getenv, s.stderr)
	}
	if err != nil {
		return fail(s.stderr, err)
	}
	return exitOK
}

// fail prints err on stderr and returns the exit code of an error.
func fail(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintf(stderr, "sctx: %v\n", err)
	return exitError
}
