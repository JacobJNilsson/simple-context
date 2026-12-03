// Package secret reads secret references and removes secret values from output.
// Config never holds a secret value, only a reference of the form env:NAME or file:PATH.
package secret

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// The two reference schemes that ParseRef accepts.
const (
	schemeEnv  = "env"
	schemeFile = "file"
)

// redacted replaces every secret value in a text.
const redacted = "<redacted>"

// The reasons that ParseRef and Resolve fail with.
// None of them holds a secret value, because a refused value may be a pasted secret.
var (
	errNotReference = errors.New("a secret must be a reference of the form env:NAME or file:PATH")
	errNoReference  = errors.New("no secret reference is set")
	errUnset        = errors.New("the environment variable is not set")
	errOtherOwner   = errors.New("another user owns the file")
	errReadable     = errors.New("the group or others may read the file, so run chmod 600 on it")
	errEmpty        = errors.New("the file is empty")
)

// resolveError is a failure to resolve one reference.
type resolveError struct {
	// ref is the reference as env:NAME or file:PATH, with a leading ~ of PATH expanded.
	ref string
	err error
}

func (e *resolveError) Error() string { return "secret " + e.ref + ": " + e.err.Error() }

func (e *resolveError) Unwrap() error { return e.err }

// Ref is a reference to a secret: an environment variable or a file.
// The zero Ref means that no secret is set.
type Ref struct {
	scheme string
	target string
}

// ParseRef parses env:NAME or file:PATH and refuses any other form.
func ParseRef(s string) (Ref, error) {
	scheme, target, found := strings.Cut(s, ":")
	if !found || target == "" || (scheme != schemeEnv && scheme != schemeFile) {
		return Ref{}, errNotReference
	}
	return Ref{scheme: scheme, target: target}, nil
}

// IsZero reports whether the reference is unset.
func (r Ref) IsZero() bool {
	return r.scheme == ""
}

// Resolve returns the secret value, read with getenv or from the file.
// A leading ~ in a file path expands to getenv("HOME").
func (r Ref) Resolve(getenv func(string) string) (string, error) {
	switch r.scheme {
	case schemeEnv:
		value := getenv(r.target)
		if value == "" {
			return "", &resolveError{ref: schemeEnv + ":" + r.target, err: errUnset}
		}
		return value, nil
	case schemeFile:
		path := expandHome(r.target, getenv)
		value, err := readFile(path)
		if err != nil {
			return "", &resolveError{ref: schemeFile + ":" + path, err: err}
		}
		return value, nil
	}
	return "", errNoReference
}

func expandHome(path string, getenv func(string) string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		return filepath.Join(getenv("HOME"), path[1:])
	}
	return path
}

// readFile returns the file's content without surrounding white space.
// It refuses a file that another user owns or that the group or others can read, because another user may then know the secret.
func readFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		return "", errOtherOwner
	}
	if info.Mode().Perm()&0o044 != 0 {
		return "", errReadable
	}
	content, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return "", errEmpty
	}
	return value, nil
}

// Redact replaces each value in b with <redacted>, both as raw text and in its JSON-escaped forms.
// It replaces longer values first, so that a value that holds a shorter one is still replaced whole.
func Redact(b []byte, values []string) []byte {
	var forms []string
	for _, value := range values {
		if value != "" {
			forms = append(forms, value, jsonEscaped(value, true), jsonEscaped(value, false))
		}
	}
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	for _, form := range forms {
		b = bytes.ReplaceAll(b, []byte(form), []byte(redacted))
	}
	return b
}

// jsonEscaped returns the value as it appears inside a JSON string, with or without the escapes of <, > and &.
func jsonEscaped(value string, escapeHTML bool) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(escapeHTML)
	_ = enc.Encode(value)
	quoted := strings.TrimSuffix(buf.String(), "\n")
	return quoted[1 : len(quoted)-1]
}
