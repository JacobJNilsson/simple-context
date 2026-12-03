// The tests in this file check the two secret reference forms, env:NAME and file:PATH, and the redaction of secret values.
// Config refuses any other form, and Resolve refuses a file that the group or others can read.
package secret

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestParseRef(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{name: "env form parses", in: "env:SCTX_TEAM_TOKEN", wantErr: false},
		{name: "file form parses", in: "file:/home/you/.sctx/team.token", wantErr: false},
		{name: "a literal value fails", in: "s3cr3t-token", wantErr: true},
		{name: "an empty value fails", in: "", wantErr: true},
		{name: "env without a name fails", in: "env:", wantErr: true},
		{name: "file without a path fails", in: "file:", wantErr: true},
		{name: "an unknown scheme fails", in: "vault:team", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, err := ParseRef(c.in)

			if c.wantErr != errors.Is(err, errNotReference) {
				t.Fatalf("ParseRef(%q) error = %v, want errNotReference %v", c.in, err, c.wantErr)
			}
			if err == nil && ref.IsZero() {
				t.Errorf("ParseRef(%q) gave a zero Ref", c.in)
			}
		})
	}
}

func TestIsZero(t *testing.T) {
	if !(Ref{}).IsZero() {
		t.Error("Ref{}.IsZero() = false, want true")
	}
}

// writeSecretFile writes content to a new file with the given mode and returns its path.
func writeSecretFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolve(t *testing.T) {
	privateFile := writeSecretFile(t, "file-token\n", 0o600)
	groupWritableFile := writeSecretFile(t, "file-token\n", 0o620)
	env := map[string]string{"SCTX_TEAM_TOKEN": "env-token", "HOME": filepath.Dir(privateFile)}
	getenv := func(name string) string { return env[name] }
	cases := []struct {
		name string
		ref  string
		want string
	}{
		{name: "env reads the variable", ref: "env:SCTX_TEAM_TOKEN", want: "env-token"},
		{name: "file reads the file without its trailing newline", ref: "file:" + privateFile, want: "file-token"},
		{name: "file expands a leading tilde to HOME", ref: "file:~/token", want: "file-token"},
		{name: "file with mode 0620 reads, because nobody else may read it", ref: "file:" + groupWritableFile, want: "file-token"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, err := ParseRef(c.ref)
			if err != nil {
				t.Fatal(err)
			}

			got, err := ref.Resolve(getenv)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			if got != c.want {
				t.Errorf("Resolve() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestResolveFails(t *testing.T) {
	readableFile := writeSecretFile(t, "file-token\n", 0o644)
	groupReadableFile := writeSecretFile(t, "file-token\n", 0o640)
	emptyFile := writeSecretFile(t, "\n", 0o600)
	missingFile := filepath.Join(t.TempDir(), "missing")
	getenv := func(string) string { return "" }
	cases := []struct {
		name    string
		ref     string
		wantErr error
	}{
		{name: "an unset variable fails and names it", ref: "env:SCTX_UNSET", wantErr: errUnset},
		{name: "a file with mode 0644 fails and names the file", ref: "file:" + readableFile, wantErr: errReadable},
		{name: "a file with mode 0640 fails and names the file", ref: "file:" + groupReadableFile, wantErr: errReadable},
		{name: "an empty file fails and names the file", ref: "file:" + emptyFile, wantErr: errEmpty},
		{name: "a missing file fails and names the file", ref: "file:" + missingFile, wantErr: fs.ErrNotExist},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ref, err := ParseRef(c.ref)
			if err != nil {
				t.Fatal(err)
			}

			_, err = ref.Resolve(getenv)

			var secretErr *resolveError
			if !errors.As(err, &secretErr) || secretErr.ref != c.ref {
				t.Fatalf("Resolve() error = %v, want a resolveError with ref %q", err, c.ref)
			}
			if !errors.Is(err, c.wantErr) {
				t.Errorf("Resolve() error = %v, want %v", err, c.wantErr)
			}
		})
	}
}

func TestResolveZeroRefFails(t *testing.T) {
	_, err := Ref{}.Resolve(func(string) string { return "" })

	if !errors.Is(err, errNoReference) {
		t.Errorf("Ref{}.Resolve() error = %v, want errNoReference", err)
	}
}

func TestRedact(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		values []string
		want   string
	}{
		{name: "a raw value is replaced", in: `{"message":"token abc123 refused"}`, values: []string{"abc123"}, want: `{"message":"token <redacted> refused"}`},
		{name: "a JSON-escaped value is replaced", in: `{"echo":"a\"b\\c"}`, values: []string{`a"b\c`}, want: `{"echo":"<redacted>"}`},
		{name: "an HTML-escaped value is replaced", in: "{\"echo\":\"x\\u003cy\"}", values: []string{"x<y"}, want: `{"echo":"<redacted>"}`},
		{name: "a longer value wins over its prefix", in: "abc123456", values: []string{"abc", "abc123456"}, want: "<redacted>"},
		{name: "an empty value changes nothing", in: "no secrets here", values: []string{""}, want: "no secrets here"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Redact([]byte(c.in), c.values)

			if string(got) != c.want {
				t.Errorf("Redact() = %s, want %s", got, c.want)
			}
		})
	}
}
