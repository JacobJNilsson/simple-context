// Package library builds the library that a config describes.
package library

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/router"
	"github.com/JacobJNilsson/simple-context/internal/secret"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// KeyError is a failure of Open that one config key caused.
type KeyError struct {
	// Key is the config key, such as mounts.foods.env.OFF_KEY.
	Key string
	Err error
}

func (e *KeyError) Error() string { return e.Key + ": " + e.Err.Error() }

func (e *KeyError) Unwrap() error { return e.Err }

// Library is the root library of one config, with a client for each enabled mount.
type Library struct {
	// Handler answers the requests of an agent or a listener.
	Handler protocol.Handler
	// clients holds the stdio client of each enabled stdio mount, so Close can stop its child.
	clients []*transport.StdioClient
}

// Open builds the library of cfg. It reads secret references with getenv and writes the stderr of stdio mounts to stderr.
// It starts no child process, because a stdio mount starts at its first request.
// It fails when a mount's secret does not resolve, or when a mount's url gives no client.
func Open(cfg config.Config, getenv func(string) string, stderr io.Writer) (*Library, error) {
	lib := &Library{}
	mounts := make(map[string]protocol.Handler)
	secrets := heldClientTokens(cfg.Listen.ClientTokens, getenv)
	for _, m := range cfg.Mounts {
		if !m.Enabled {
			continue
		}
		mount, values, err := lib.openMount(m, getenv, stderr)
		if err != nil {
			_ = lib.Close()
			return nil, err
		}
		secrets = append(secrets, values...)
		mounts[m.Name] = capTimeout(mount, m.Timeout)
	}
	r, err := router.New(cfg.Name, mounts, router.Options{Description: cfg.Description, Secrets: secrets})
	if err != nil {
		_ = lib.Close()
		return nil, err
	}
	lib.Handler = r
	return lib, nil
}

// Close stops the child of each stdio mount and returns their exit errors.
func (l *Library) Close() error {
	var errs []error
	for _, client := range l.clients {
		errs = append(errs, client.Close())
	}
	return errors.Join(errs...)
}

// openMount returns the client of m and the secret values that the client holds, for redaction.
// A stdio client joins lib's clients, so Close stops its child.
func (l *Library) openMount(m config.Mount, getenv func(string) string, stderr io.Writer) (protocol.Handler, []string, error) {
	if m.URL != "" {
		return openURLMount(m, getenv)
	}
	env, values, err := resolveEnv(m, getenv)
	if err != nil {
		return nil, nil, err
	}
	client := transport.NewStdioClient(transport.StdioMount{Command: m.Command, Dir: workDir(m), Env: env, Stderr: stderr, Name: m.Name})
	l.clients = append(l.clients, client)
	return client, values, nil
}

// openURLMount returns the HTTP client of m and its resolved token, which is absent when m has no token.
func openURLMount(m config.Mount, getenv func(string) string) (*transport.HTTPClient, []string, error) {
	var token string
	var values []string
	if !m.Token.IsZero() {
		resolved, err := m.Token.Resolve(getenv)
		if err != nil {
			return nil, nil, &KeyError{Key: "mounts." + m.Name + ".token", Err: err}
		}
		token, values = resolved, []string{resolved}
	}
	client, err := transport.NewHTTPClient(m.URL, token)
	if err != nil {
		return nil, nil, &KeyError{Key: "mounts." + m.Name + ".url", Err: err}
	}
	return client, values, nil
}

// heldClientTokens returns the client tokens that resolve, so the router can redact them.
// A token that does not resolve holds no value, so it has nothing to redact.
func heldClientTokens(refs []secret.Ref, getenv func(string) string) []string {
	var values []string
	for _, ref := range refs {
		if value, err := ref.Resolve(getenv); err == nil {
			values = append(values, value)
		}
	}
	return values
}

// resolveEnv returns the env entries of m as KEY=value, in key order, and the resolved values for redaction.
func resolveEnv(m config.Mount, getenv func(string) string) (env, values []string, err error) {
	keys := make([]string, 0, len(m.Env))
	for key := range m.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value, err := m.Env[key].Resolve(getenv)
		if err != nil {
			return nil, nil, &KeyError{Key: "mounts." + m.Name + ".env." + key, Err: err}
		}
		env = append(env, key+"="+value)
		values = append(values, value)
	}
	return env, values, nil
}

// workDir returns the working folder of m's child: its dir, or the folder of the config file that defined m.
func workDir(m config.Mount) string {
	if m.Dir != "" {
		return m.Dir
	}
	return filepath.Dir(m.File)
}

// capTimeout returns mount with each request's timeout_ms cut to limit, and mount itself when limit is 0.
func capTimeout(mount protocol.Handler, limit time.Duration) protocol.Handler {
	if limit <= 0 {
		return mount
	}
	return protocol.HandlerFunc(func(ctx context.Context, req protocol.Request) protocol.Reply {
		if protocol.Timeout(req) > limit {
			// A timeout_ms of 0 means the op's default, so a limit under 1 ms still sends 1 ms.
			req.TimeoutMS = max(limit.Milliseconds(), 1)
		}
		return mount.Handle(ctx, req)
	})
}
