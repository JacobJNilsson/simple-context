package protocol

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestParsePath checks the path rules: 1 to 8 segments of [a-z0-9][a-z0-9_-]{0,47}, at most 256 bytes, and no stray "/".
func TestParsePath(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		want     Path
		wantKind Kind
	}{
		{name: "empty", in: "", want: Path{}},
		{name: "one segment", in: "foods", want: Path{"foods"}},
		{name: "three segments", in: "team/foods/product", want: Path{"team", "foods", "product"}},
		{name: "dash and underscore", in: "a-b/c_d/0", want: Path{"a-b", "c_d", "0"}},
		{name: "segment of 48 bytes", in: strings.Repeat("a", 48), want: Path{strings.Repeat("a", 48)}},
		{name: "8 segments", in: "a/b/c/d/e/f/g/h", want: Path{"a", "b", "c", "d", "e", "f", "g", "h"}},
		{name: "upper case", in: "team/Foods", wantKind: KindBadRequest},
		{name: "empty segment", in: "team//foods", wantKind: KindBadRequest},
		{name: "leading slash", in: "/team", wantKind: KindBadRequest},
		{name: "trailing slash", in: "team/", wantKind: KindBadRequest},
		{name: "leading dash", in: "-team", wantKind: KindBadRequest},
		{name: "segment of 49 bytes", in: strings.Repeat("a", 49), wantKind: KindBadRequest},
		{name: "9 segments", in: "a/b/c/d/e/f/g/h/i", wantKind: KindTooDeep},
		{name: "257 bytes", in: strings.Repeat(strings.Repeat("a", 47)+"/", 5) + strings.Repeat("a", 17), wantKind: KindBadRequest},
		{name: "non-ASCII letter", in: "smörgås", wantKind: KindBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParsePath(tt.in)

			if tt.wantKind == "" {
				if err != nil {
					t.Fatalf("ParsePath(%q) error = %v", tt.in, err)
				}
				if !slices.Equal(got, tt.want) || got.String() != tt.in {
					t.Errorf("ParsePath(%q) = %q, want %q", tt.in, got, tt.want)
				}
				return
			}
			var pathErr *Error
			if !errors.As(err, &pathErr) || pathErr.Kind != tt.wantKind {
				t.Fatalf("ParsePath(%q) error = %v, want kind %s", tt.in, err, tt.wantKind)
			}
		})
	}
}

// TestCheckSource checks the provenance rules: an http or https URL, a license that is an SPDX id, an https URL or
// "unknown", and an RFC 3339 fetch time when the caller needs one.
func TestCheckSource(t *testing.T) {
	tests := []struct {
		name        string
		source      Source
		needFetched bool
		wantErr     bool
	}{
		{name: "SPDX id", source: Source{URL: "https://example.org", License: "ODbL-1.0"}},
		{name: "SPDX id with a plus", source: Source{URL: "http://example.org/a", License: "GPL-2.0+"}},
		{name: "https terms URL", source: Source{URL: "https://example.org", License: "https://example.org/terms"}},
		{name: "unknown license", source: Source{URL: "https://example.org", License: "unknown"}},
		{name: "fetch time", source: Source{URL: "https://example.org", License: "MIT", FetchedAt: "2026-12-03T10:15:00Z"}, needFetched: true},
		{name: "license with a space", source: Source{URL: "https://example.org", License: "MIT license"}, wantErr: true},
		{name: "http terms URL", source: Source{URL: "https://example.org", License: "http://example.org/terms"}, wantErr: true},
		{name: "missing license", source: Source{URL: "https://example.org"}, wantErr: true},
		{name: "missing URL", source: Source{License: "MIT"}, wantErr: true},
		{name: "ftp URL", source: Source{URL: "ftp://example.org", License: "MIT"}, wantErr: true},
		{name: "URL without a host", source: Source{URL: "https:///a", License: "MIT"}, wantErr: true},
		{name: "missing fetch time", source: Source{URL: "https://example.org", License: "MIT"}, needFetched: true, wantErr: true},
		{name: "fetch time without a zone", source: Source{URL: "https://example.org", License: "MIT", FetchedAt: "2026-12-03 10:15"}, needFetched: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSource(tt.source, tt.needFetched)

			if (err != nil) != tt.wantErr {
				t.Errorf("CheckSource(%+v, %v) error = %v, want error %v", tt.source, tt.needFetched, err, tt.wantErr)
			}
		})
	}
}

// TestClean checks that Clean removes control characters and then keeps at most maxRunes runes.
func TestClean(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		maxRunes int
		want     string
	}{
		{name: "plain text", in: "Food search", maxRunes: 100, want: "Food search"},
		{name: "terminal escape", in: "red\x1b[31m text", maxRunes: 100, want: "red[31m text"},
		{name: "newline and tab", in: "a\nb\tc", maxRunes: 100, want: "abc"},
		{name: "C1 control", in: "a\u0085b", maxRunes: 100, want: "ab"},
		{name: "cut at runes", in: "Kungsörnen", maxRunes: 6, want: "Kungsö"},
		{name: "control characters do not count", in: "\x00\x00abc", maxRunes: 2, want: "ab"},
		{name: "invalid UTF-8", in: "a\xffb", maxRunes: 100, want: "a�b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.in, tt.maxRunes); got != tt.want {
				t.Errorf("Clean(%q, %d) = %q, want %q", tt.in, tt.maxRunes, got, tt.want)
			}
		})
	}
}
