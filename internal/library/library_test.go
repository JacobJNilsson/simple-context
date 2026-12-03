package library_test

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/fakeleaf"
	"github.com/JacobJNilsson/simple-context/internal/library"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/secret"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// TestMain lets the test binary serve as a fake leaf child, when a stdio mount starts it with the command of fakeleaf.Command.
func TestMain(m *testing.M) {
	fakeleaf.ServeIfChild()
	os.Exit(m.Run())
}

// source is the source of every fake leaf tool in these tests.
var source = protocol.Source{URL: "https://example.org", License: "CC0-1.0", FetchedAt: "2026-12-03T10:15:00Z"}

// stdioMount returns an enabled stdio mount named name that runs the test binary as leaf.
// The mount passes the leaf to the child through the env secret env:TEST_LEAF, and vars holds that variable for open.
func stdioMount(t *testing.T, name string, leaf fakeleaf.Leaf) (mount config.Mount, vars map[string]string) {
	t.Helper()
	command, env := fakeleaf.Command(t, leaf)
	variable, value, _ := strings.Cut(env[0], "=")
	ref, _ := secret.ParseRef("env:TEST_LEAF")
	mount = config.Mount{
		Name:    name,
		Command: command,
		Env:     map[string]secret.Ref{variable: ref},
		Enabled: true,
		File:    filepath.Join(t.TempDir(), "config.toml"),
	}
	return mount, map[string]string{"TEST_LEAF": value}
}

// urlMount returns an enabled mount named name whose url reaches leaf on an HTTP test server until the test ends.
// The server asks for one of tokens, and asks for none when tokens is empty.
func urlMount(t *testing.T, name string, leaf fakeleaf.Leaf, tokens []string) config.Mount {
	t.Helper()
	server := httptest.NewServer(transport.HTTPHandler(leaf, tokens))
	t.Cleanup(server.Close)
	return config.Mount{Name: name, URL: server.URL + "/sctx", Enabled: true}
}

// open returns the library of cfg with the environment variables vars, and closes it when the test ends.
func open(t *testing.T, cfg config.Config, vars map[string]string) *library.Library {
	t.Helper()
	lib, err := library.Open(cfg, func(name string) string { return vars[name] }, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(); err != nil {
			t.Error(err)
		}
	})
	return lib
}

// describe returns the description of path in lib's reply, or fails the test when the reply is an error.
func describe(t *testing.T, lib *library.Library, path string) protocol.Description {
	t.Helper()
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	var d protocol.Description
	if err := lib.Handler.Handle(context.Background(), req).Decode(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOpenServesAStdioMountUnderItsName(t *testing.T) {
	leaf := fakeleaf.Leaf{Name: "hello", Tools: []fakeleaf.Tool{{Name: "echo", Title: "Echo", Source: source}}}
	mount, vars := stdioMount(t, "foods", leaf)
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{mount}}, vars)

	root := describe(t, lib, "")
	tool := describe(t, lib, "foods/echo")

	wantChildren := []protocol.Child{{Name: "foods", Kind: "library"}}
	if root.Name != "local" || !reflect.DeepEqual(root.Children, wantChildren) {
		t.Errorf("describe \"\" gives name %q and children %+v, want local and %+v", root.Name, root.Children, wantChildren)
	}
	wantVia := []string{"hello", "local"}
	if tool.ID != "foods/echo" || !reflect.DeepEqual(tool.Via, wantVia) {
		t.Errorf("describe foods/echo gives id %q and via %q, want foods/echo and %q", tool.ID, tool.Via, wantVia)
	}
}

func TestOpenServesAStdioMountAndAURLMount(t *testing.T) {
	stdio, vars := stdioMount(t, "foods", fakeleaf.Leaf{Name: "hello"})
	remote := urlMount(t, "team", fakeleaf.Leaf{Name: "remote"}, nil)
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{stdio, remote}}, vars)

	root := describe(t, lib, "")
	team := describe(t, lib, "team")

	wantChildren := []protocol.Child{{Name: "foods", Kind: "library"}, {Name: "team", Kind: "library"}}
	if !reflect.DeepEqual(root.Children, wantChildren) || team.Name != "remote" {
		t.Errorf("children = %+v and describe team gives name %q, want %+v and remote", root.Children, team.Name, wantChildren)
	}
}

func TestOpenLeavesOutADisabledMount(t *testing.T) {
	mount, vars := stdioMount(t, "foods", fakeleaf.Leaf{Name: "hello"})
	mount.Enabled = false
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{mount}}, vars)

	root := describe(t, lib, "")

	if len(root.Children) != 0 {
		t.Errorf("children = %+v, want none", root.Children)
	}
}

// TestMountTimeoutCapsTheForwardedTimeout checks that a mount's timeout caps the timeout_ms that the mount gets.
// The leaf answers after 1 s, which is within the 10 s default of describe, so only the mount's timeout of 100 ms gives kind timeout.
// The leaf's delay stays below the 2 s that Close waits, so the child exits by itself.
func TestMountTimeoutCapsTheForwardedTimeout(t *testing.T) {
	leaf := fakeleaf.Leaf{Name: "slow", Delay: time.Second, Tools: []fakeleaf.Tool{{Name: "t", Source: source}}}
	mount, vars := stdioMount(t, "slow", leaf)
	mount.Timeout = 100 * time.Millisecond
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{mount}}, vars)
	req, err := protocol.NewRequest(protocol.OpDescribe, protocol.DescribeParams{Path: "slow/t"})
	if err != nil {
		t.Fatal(err)
	}

	reply := lib.Handler.Handle(context.Background(), req)

	if reply.OK || reply.Error.Kind != protocol.KindTimeout || reply.Error.Path != "slow" {
		t.Errorf("reply = %+v, want kind timeout with path slow", reply.Error)
	}
}

func TestOpenRefusesAMountItCannotBuild(t *testing.T) {
	unset, _ := secret.ParseRef("env:TEST_UNSET")
	tests := []struct {
		name  string
		mount config.Mount
		// wantKey is the config key that the error must name.
		wantKey string
	}{
		{
			name:    "env secret that does not resolve",
			mount:   config.Mount{Name: "foods", Command: []string{"true"}, Env: map[string]secret.Ref{"KEY": unset}, Enabled: true},
			wantKey: "mounts.foods.env.KEY",
		},
		{
			name:    "url mount with a token that does not resolve",
			mount:   config.Mount{Name: "team", URL: "https://ctx.example.org/sctx", Token: unset, Enabled: true},
			wantKey: "mounts.team.token",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := library.Open(config.Config{Name: "local", Mounts: []config.Mount{tt.mount}}, func(string) string { return "" }, io.Discard)

			var keyErr *library.KeyError
			if !errors.As(err, &keyErr) || keyErr.Key != tt.wantKey {
				t.Errorf("Open error = %v, want a KeyError for %s", err, tt.wantKey)
			}
		})
	}
}

// TestReplyRedactsAnEnvSecret checks that the value of a mount's env secret never reaches a reply, even when the child echoes it.
// The leaf's tool title equals the secret's value, as a child that echoes its key would send it.
func TestReplyRedactsAnEnvSecret(t *testing.T) {
	const key = "s3cret-key"
	leaf := fakeleaf.Leaf{Name: "hello", Tools: []fakeleaf.Tool{{Name: "echo", Title: key, Source: source}}}
	mount, vars := stdioMount(t, "foods", leaf)
	mount.Env["API_KEY"], _ = secret.ParseRef("env:TEST_KEY")
	vars["TEST_KEY"] = key
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{mount}}, vars)

	tool := describe(t, lib, "foods/echo")

	if tool.Title != "<redacted>" {
		t.Errorf("title = %q, want <redacted>", tool.Title)
	}
}

// TestReplyRedactsAClientToken checks that a client token that resolves never reaches a reply, even when a mount echoes it.
func TestReplyRedactsAClientToken(t *testing.T) {
	const token = "c1ient-t0ken"
	leaf := fakeleaf.Leaf{Name: "hello", Tools: []fakeleaf.Tool{{Name: "echo", Title: token, Source: source}}}
	mount, vars := stdioMount(t, "foods", leaf)
	ref, _ := secret.ParseRef("env:TEST_CLIENT_TOKEN")
	vars["TEST_CLIENT_TOKEN"] = token
	cfg := config.Config{Name: "local", Listen: config.Listen{ClientTokens: []secret.Ref{ref}}, Mounts: []config.Mount{mount}}
	lib := open(t, cfg, vars)

	tool := describe(t, lib, "foods/echo")

	if tool.Title != "<redacted>" {
		t.Errorf("title = %q, want <redacted>", tool.Title)
	}
}

// TestReplyRedactsATokenOfAURLMount checks that a URL mount gets its token, and that the token never reaches a reply.
// The mount serves over HTTP and asks for the token, and its tool title equals the token, as a mount that echoes it would send it.
func TestReplyRedactsATokenOfAURLMount(t *testing.T) {
	const token = "m0unt-t0ken"
	leaf := fakeleaf.Leaf{Name: "remote", Tools: []fakeleaf.Tool{{Name: "echo", Title: token, Source: source}}}
	mount := urlMount(t, "team", leaf, []string{token})
	mount.Token, _ = secret.ParseRef("env:TEST_TOKEN")
	lib := open(t, config.Config{Name: "local", Mounts: []config.Mount{mount}}, map[string]string{"TEST_TOKEN": token})

	tool := describe(t, lib, "team/echo")

	if tool.Title != "<redacted>" {
		t.Errorf("title = %q, want <redacted>", tool.Title)
	}
}
