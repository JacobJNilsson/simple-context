package cli

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// TestSCTXURLNamesTheRoot checks that SCTX_URL and SCTX_TOKEN pick the root library, and that the config is not read.
// The home's config does not load, so a command that read it would exit 1.
func TestSCTXURLNamesTheRoot(t *testing.T) {
	leaf := fakeleaf.Leaf{Name: "remote"}
	server := httptest.NewServer(transport.HTTPHandler(leaf, []string{"t0ken"}))
	t.Cleanup(server.Close)
	badHome := writeConfig(t, "name = \"Local\"\n")
	env := map[string]string{"SCTX_URL": server.URL + "/sctx", "SCTX_TOKEN": "t0ken"}
	var stdout, stderr bytes.Buffer

	code := Run([]string{"--home", badHome, "describe"}, func(name string) string { return env[name] }, nil, &stdout, &stderr, "1.2.3")

	if code != exitOK || stdout.String() != "library remote, protocol 1\n" {
		t.Errorf("exit code %d, stdout %q, stderr %q, want 0 and the root of the remote library", code, stdout.String(), stderr.String())
	}
}
