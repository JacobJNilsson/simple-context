// Package transport carries the sctx protocol over stdio and HTTP.
package transport

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// unixEndpoint is the URL that the client posts to over a Unix socket, which ignores the host.
const unixEndpoint = "http://unix/sctx"

// errRedirect stops a redirect, so a token never follows a redirect to another host.
var errRedirect = errors.New("the library answered with a redirect, and sctx follows no redirect")

// HTTPClient sends requests to one library at an http, https or unix URL.
type HTTPClient struct {
	endpoint string
	// shownURL is the URL without userinfo, query and fragment, so errors can name it without a secret.
	shownURL string
	// token is the library's bearer token, and is empty when the library asks for none.
	token  string
	client *http.Client
}

// NewHTTPClient returns a client for the library at rawURL that sends token, when it is not empty, as a bearer token.
func NewHTTPClient(rawURL, token string) (*HTTPClient, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("the library URL does not parse")
	}
	shown := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
	c := &HTTPClient{endpoint: rawURL, shownURL: shown, token: token, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
	}}
	switch {
	case (u.Scheme == "http" || u.Scheme == "https") && u.Host != "":
		return c, nil
	case u.Scheme == "unix" && u.Host == "" && u.Path != "":
		c.endpoint = unixEndpoint
		c.client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", u.Path)
		}}
		return c, nil
	default:
		return nil, fmt.Errorf("the library URL %s needs the scheme http, https or unix, and a host or a socket path", c.shownURL)
	}
}

// Handle posts req to the library and returns its reply, or an error reply when no reply envelope arrives in time.
func (c *HTTPClient) Handle(ctx context.Context, req protocol.Request) protocol.Reply {
	ctx, cancel := context.WithTimeout(ctx, protocol.Timeout(req))
	defer cancel()
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.Failure(req, c.failure(protocol.KindInternal, err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return protocol.Failure(req, c.failure(protocol.KindInternal, err))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.client.Do(httpReq)
	if err != nil {
		return protocol.Failure(req, c.failure(reachKind(err), err))
	}
	defer func() { _ = resp.Body.Close() }()
	return c.readReply(req, resp)
}

// readReply returns the reply envelope in resp's body, or an error reply when the body holds none.
func (c *HTTPClient) readReply(req protocol.Request, resp *http.Response) protocol.Reply {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxReplyBytes+1))
	if err != nil {
		return protocol.Failure(req, c.failure(reachKind(err), err))
	}
	if len(raw) > protocol.MaxReplyBytes {
		err := fmt.Errorf("the reply is larger than %d bytes", protocol.MaxReplyBytes)
		return protocol.Failure(req, c.failure(protocol.KindTooLarge, err))
	}
	var reply protocol.Reply
	if json.Unmarshal(raw, &reply) == nil && reply.Version != "" {
		return reply
	}
	if resp.StatusCode != http.StatusOK {
		return protocol.Failure(req, c.failure(protocol.KindUnavailable, errors.New("the library answered "+resp.Status)))
	}
	return protocol.Failure(req, c.failure(protocol.KindBadReply, errors.New("the reply is not a reply envelope")))
}

// failure returns a protocol error whose message names the URL without the parts that may hold a secret.
func (c *HTTPClient) failure(kind protocol.Kind, err error) *protocol.Error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return &protocol.Error{Kind: kind, Message: "post " + c.shownURL + ": " + err.Error()}
}

// reachKind returns timeout when the deadline passed, and unavailable for any other failure to reach the library.
func reachKind(err error) protocol.Kind {
	if errors.Is(err, context.DeadlineExceeded) {
		return protocol.KindTimeout
	}
	return protocol.KindUnavailable
}

// HTTPHandler serves h at any path, as SPEC.md's table of HTTP status codes says.
// It asks for a bearer token that matches one of tokens, and asks for none when tokens is empty.
// CONTRACT: net/http.Server and net/http.ServeMux take an http.Handler, and callers mount the result there.
func HTTPHandler(h protocol.Handler, tokens []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeFailure(w, http.StatusMethodNotAllowed, protocol.KindBadRequest, "the method must be POST")
			return
		}
		if len(tokens) > 0 && !validToken(r.Header.Get("Authorization"), tokens) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeFailure(w, http.StatusUnauthorized, protocol.KindUnauthorized, "the bearer token is missing or wrong")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxRequestBytes))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			message := fmt.Sprintf("the request is larger than %d bytes", protocol.MaxRequestBytes)
			writeFailure(w, http.StatusRequestEntityTooLarge, protocol.KindTooLarge, message)
			return
		}
		req, ok := decodeRequest(raw)
		if err != nil || !ok {
			writeFailure(w, http.StatusBadRequest, protocol.KindBadRequest, "the body must be a JSON request envelope")
			return
		}
		writeReply(w, http.StatusOK, h.Handle(r.Context(), req))
	})
}

// decodeRequest returns the request envelope in raw, and false when raw is not a JSON object that decodes as one.
func decodeRequest(raw []byte) (protocol.Request, bool) {
	var req protocol.Request
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || json.Unmarshal(raw, &req) != nil {
		return protocol.Request{}, false
	}
	return req, true
}

// validToken reports whether the Authorization header holds a bearer token from tokens.
// It compares every token in constant time, so the time of a check does not reveal how much of a token matched.
func validToken(header string, tokens []string) bool {
	got, found := strings.CutPrefix(header, "Bearer ")
	valid := false
	for _, token := range tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
			valid = true
		}
	}
	return found && valid
}

// writeFailure writes an error reply with the id "", because the handler failed before it read the request's id.
func writeFailure(w http.ResponseWriter, status int, kind protocol.Kind, message string) {
	writeReply(w, status, protocol.Failure(protocol.Request{}, &protocol.Error{Kind: kind, Message: message}))
}

func writeReply(w http.ResponseWriter, status int, reply protocol.Reply) {
	body, err := json.Marshal(reply)
	if err != nil {
		writeFailure(w, http.StatusInternalServerError, protocol.KindInternal, "encode the reply: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
