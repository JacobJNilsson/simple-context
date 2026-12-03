// Command sctx lets an agent search, describe and call tools in a tree of context libraries.
package main

import (
	"os"

	"github.com/JacobJNilsson/simple-context/internal/cli"
)

// version is the release version. The release build sets it with -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr, version))
}
