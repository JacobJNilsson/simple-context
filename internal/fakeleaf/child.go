package fakeleaf

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// childEnv is the variable that holds the JSON Leaf that a child test binary serves.
const childEnv = "SCTX_FAKELEAF"

// ServeIfChild serves the Leaf in SCTX_FAKELEAF on stdin and stdout and exits, and returns at once when the variable is unset.
// A test package calls it first in TestMain, so Command can run the test binary as a stdio leaf.
func ServeIfChild() {
	raw, found := os.LookupEnv(childEnv)
	if !found {
		return
	}
	code := 0
	if err := serveChild(raw); err != nil {
		fmt.Fprintf(os.Stderr, "fakeleaf: %v\n", err)
		code = 1
	}
	// The child must end here, because it would run the test binary's tests if TestMain went on.
	os.Exit(code)
}

// serveChild serves the JSON Leaf in raw on stdin and stdout until stdin ends.
func serveChild(raw string) error {
	var leaf Leaf
	if err := json.Unmarshal([]byte(raw), &leaf); err != nil {
		return fmt.Errorf("%s does not hold a leaf: %w", childEnv, err)
	}
	return transport.ServeStdio(context.Background(), leaf, os.Stdin, os.Stdout)
}

// Command returns the command and the environment that run the test binary as a stdio child that serves l.
// The test package's TestMain must call ServeIfChild.
func Command(t testing.TB, l Leaf) (cmd []string, env []string) {
	t.Helper()
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The pattern matches no test, so a child that misses the variable runs no test and exits.
	return []string{binary, "-test.run=^$"}, []string{childEnv + "=" + string(raw)}
}
