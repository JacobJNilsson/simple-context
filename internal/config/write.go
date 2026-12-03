package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/JacobJNilsson/simple-context/internal/secret"
)

// bareKey matches a TOML key that needs no quotes.
var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// printer writes the lines of the printout and keeps the first write error, so that each line needs no error check.
type printer struct {
	w      io.Writer
	getenv func(string) string
	err    error
}

// Write prints the merged config in TOML form, with the home and the files it came from as comments.
// A secret prints as <set> when it resolves with getenv and as <unset> otherwise, so its value never appears.
func (c Config) Write(w io.Writer, getenv func(string) string) error {
	p := &printer{w: w, getenv: getenv}
	p.line("# Home: %s", c.Home)
	if len(c.Files) == 0 {
		p.line("# Files, lowest first: none")
	} else {
		p.line("# Files, lowest first:")
	}
	for _, file := range c.Files {
		p.line("# - %s", file)
	}
	p.line("name = %s", quote(c.Name))
	p.text("description", c.Description)
	p.listen(c.Listen)
	for _, m := range c.Mounts {
		p.mount(m)
	}
	return p.err
}

// listen prints the [listen] table, or nothing when no listen key is set.
func (p *printer) listen(l Listen) {
	if l.HTTP == "" && l.Unix == "" && l.TLSCert == "" && len(l.ClientTokens) == 0 {
		return
	}
	p.line("\n[listen]")
	p.text("unix", l.Unix)
	p.text("http", l.HTTP)
	if len(l.ClientTokens) > 0 {
		states := make([]string, len(l.ClientTokens))
		for i, ref := range l.ClientTokens {
			states[i] = p.state(ref)
		}
		p.line("client_tokens = [%s]", strings.Join(states, ", "))
	}
	p.text("tls_cert", l.TLSCert)
	p.text("tls_key", l.TLSKey)
}

func (p *printer) mount(m Mount) {
	p.line("\n[mounts.%s]", m.Name)
	p.text("url", m.URL)
	if len(m.Command) > 0 {
		words := make([]string, len(m.Command))
		for i, word := range m.Command {
			words[i] = quote(word)
		}
		p.line("command = [%s]", strings.Join(words, ", "))
	}
	p.text("dir", m.Dir)
	if !m.Token.IsZero() {
		p.line("token = %s", p.state(m.Token))
	}
	if m.Timeout > 0 {
		p.line("timeout = %s", quote(m.Timeout.String()))
	}
	for _, name := range slices.Sorted(maps.Keys(m.Env)) {
		p.line("env.%s = %s", key(name), p.state(m.Env[name]))
	}
	if !m.Enabled {
		p.line("enabled = false")
	}
}

// text prints a string key, or nothing when the value is empty.
func (p *printer) text(name, value string) {
	if value != "" {
		p.line("%s = %s", name, quote(value))
	}
}

// state returns <set> when ref resolves and <unset> when it does not.
func (p *printer) state(ref secret.Ref) string {
	if _, err := ref.Resolve(p.getenv); err != nil {
		return "<unset>"
	}
	return "<set>"
}

func (p *printer) line(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format+"\n", args...)
	}
}

// quote returns s as a TOML basic string. Every escape that a JSON string uses is valid in a TOML basic string.
func quote(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// key returns name as a TOML key, quoted when it holds a rune that a bare key does not allow.
func key(name string) string {
	if bareKey.MatchString(name) {
		return name
	}
	return quote(name)
}
