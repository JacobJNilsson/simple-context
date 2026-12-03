package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/config"
	"github.com/JacobJNilsson/simple-context/internal/secret"
	"github.com/JacobJNilsson/simple-context/internal/transport"
)

// endpointPath is the path at which Serve answers protocol requests. Every other path answers 404.
const endpointPath = "/sctx"

// readHeaderWait bounds how long a client may take to send its request headers, so a slow client cannot hold a connection open forever.
const readHeaderWait = 10 * time.Second

// shutdownWait is how long Serve lets open requests finish after its context ends.
const shutdownWait = 5 * time.Second

var (
	errNoListener    = errors.New("set listen.http or listen.unix, so that sctx serve has an address to listen on")
	errNoClientToken = errors.New("an http listener on a non-loopback address asks for a token, so set at least one client token")
)

// listener is one open listener of Serve, with the client tokens it asks for.
type listener struct {
	net.Listener
	// tokens is empty for a listener that asks for no token.
	tokens []string
	// useTLS is true for the http listener when listen.tls_cert is set.
	useTLS bool
}

// Serve serves lib at the path /sctx on each listener of l until ctx ends, and then returns nil.
// An http listener on a non-loopback address asks for one of the client tokens, and every other listener asks for none.
// Serve refuses to start without a listener, with a client token that does not resolve, or with a non-loopback http listener and no client token.
// It writes warnings to stderr.
func Serve(ctx context.Context, lib *Library, l config.Listen, getenv func(string) string, stderr io.Writer) error {
	if l.HTTP == "" && l.Unix == "" {
		return &KeyError{Key: "listen", Err: errNoListener}
	}
	tokens, err := resolveClientTokens(l.ClientTokens, getenv)
	if err != nil {
		return err
	}
	asksToken := l.HTTP != "" && !loopbackAddress(l.HTTP)
	if err := checkTokens(l, tokens, asksToken, stderr); err != nil {
		return err
	}
	listeners, err := listen(ctx, l, tokens, asksToken)
	if err != nil {
		return err
	}
	return serveListeners(ctx, lib, listeners, l)
}

// checkTokens refuses a listener that asks for a token when no client token is set.
// It warns on stderr about client tokens that no listener asks for, and about tokens that would cross the network without TLS.
func checkTokens(l config.Listen, tokens []string, asksToken bool, stderr io.Writer) error {
	switch {
	case asksToken && len(tokens) == 0:
		return &KeyError{Key: "listen.client_tokens", Err: errNoClientToken}
	case !asksToken && len(tokens) > 0:
		_, _ = fmt.Fprintln(stderr, "sctx: listen.client_tokens is unused, because no listener asks for a token.")
	case asksToken && l.TLSCert == "":
		_, _ = fmt.Fprintf(stderr, "sctx: listen.http %s has no TLS, so client tokens cross the network in clear text.\n", l.HTTP)
	}
	return nil
}

// resolveClientTokens returns the value of each client token, or a KeyError for the first that does not resolve.
func resolveClientTokens(refs []secret.Ref, getenv func(string) string) ([]string, error) {
	values := make([]string, 0, len(refs))
	for _, ref := range refs {
		value, err := ref.Resolve(getenv)
		if err != nil {
			return nil, &KeyError{Key: "listen.client_tokens", Err: err}
		}
		values = append(values, value)
	}
	return values, nil
}

// loopbackAddress reports whether the host of addr is a loopback host. A missing host listens on every address, so it is not loopback.
func loopbackAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && config.IsLoopback(host)
}

// listen opens the Unix listener and the http listener of l, and closes both when one fails.
// The http listener gets tokens when asksToken is true.
func listen(ctx context.Context, l config.Listen, tokens []string, asksToken bool) ([]listener, error) {
	var lc net.ListenConfig
	var listeners []listener
	closeAll := func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}
	if l.Unix != "" {
		ln, err := lc.Listen(ctx, "unix", l.Unix)
		if err == nil {
			// The mode limits the socket to the user, because the Unix listener asks for no token.
			err = os.Chmod(l.Unix, 0o600)
			listeners = append(listeners, listener{Listener: ln})
		}
		if err != nil {
			closeAll()
			return nil, &KeyError{Key: "listen.unix", Err: err}
		}
	}
	if l.HTTP != "" {
		ln, err := lc.Listen(ctx, "tcp", l.HTTP)
		if err != nil {
			closeAll()
			return nil, &KeyError{Key: "listen.http", Err: err}
		}
		http := listener{Listener: ln, useTLS: l.TLSCert != ""}
		if asksToken {
			http.tokens = tokens
		}
		listeners = append(listeners, http)
	}
	return listeners, nil
}

// serveListeners serves lib on each listener until ctx ends or one listener fails, and then shuts every server down.
// It returns the failure of the listener that failed, and nil when ctx ended.
func serveListeners(ctx context.Context, lib *Library, listeners []listener, l config.Listen) error {
	failed := make(chan error, len(listeners))
	servers := make([]*http.Server, 0, len(listeners))
	for _, ln := range listeners {
		mux := http.NewServeMux()
		mux.Handle(endpointPath, transport.HTTPHandler(lib.Handler, ln.tokens))
		server := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderWait}
		servers = append(servers, server)
		go func() {
			if ln.useTLS {
				failed <- server.ServeTLS(ln, l.TLSCert, l.TLSKey)
			} else {
				failed <- server.Serve(ln)
			}
		}()
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownWait)
	defer cancel()
	for _, server := range servers {
		_ = server.Shutdown(shutdownCtx)
	}
	return err
}
