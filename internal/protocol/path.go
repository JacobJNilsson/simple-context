package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Path is a tool or library id split into its segments, from the library that got the request. An empty Path names that library.
type Path []string

// String returns the path with its segments joined by "/".
func (p Path) String() string {
	return strings.Join(p, "/")
}

// segmentPattern holds lower case only, so two ids never differ only in case.
var segmentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// ValidSegment reports whether s is a valid path segment, which is also the form of a library name.
func ValidSegment(s string) bool {
	return segmentPattern.MatchString(s)
}

// ParsePath splits s into a Path, or returns an *Error of kind too_deep or bad_request when s breaks a path rule.
// The empty string gives an empty Path.
func ParsePath(s string) (Path, error) {
	if s == "" {
		return Path{}, nil
	}
	segments := strings.Split(s, "/")
	if len(segments) > MaxPathSegments {
		return nil, &Error{Kind: KindTooDeep, Message: fmt.Sprintf("the path has more than %d segments", MaxPathSegments)}
	}
	if len(s) > MaxPathBytes {
		return nil, &Error{Kind: KindBadRequest, Message: fmt.Sprintf("the path is longer than %d bytes", MaxPathBytes)}
	}
	for i, segment := range segments {
		if !ValidSegment(segment) {
			return nil, &Error{Kind: KindBadRequest, Message: fmt.Sprintf("path segment %d does not match [a-z0-9][a-z0-9_-]{0,47}", i+1)}
		}
	}
	return segments, nil
}

// spdxPattern matches an SPDX license id such as ODbL-1.0, GPL-2.0+ or LicenseRef-custom.
var spdxPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+-]*$`)

// CheckSource returns an error when s lacks an http or https URL or a valid license.
// It also needs an RFC 3339 fetch time when needFetched is true, which holds for a call result and not for a tool description.
func CheckSource(s Source, needFetched bool) error {
	if !isWebURL(s.URL, "http", "https") {
		return errors.New("source.url must be an http or https URL")
	}
	if s.License != LicenseUnknown && !spdxPattern.MatchString(s.License) && !isWebURL(s.License, "https") {
		return fmt.Errorf("source.license must be an SPDX id, an https URL or %q", LicenseUnknown)
	}
	if !needFetched {
		return nil
	}
	if _, err := time.Parse(time.RFC3339, s.FetchedAt); err != nil {
		return errors.New("source.fetched_at must be an RFC 3339 time")
	}
	return nil
}

// isWebURL reports whether s is an absolute URL with a host and one of schemes.
func isWebURL(s string, schemes ...string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Host != "" && slices.Contains(schemes, u.Scheme)
}

// Clean returns s without control characters and cut to at most maxRunes runes.
// It keeps a mount's text from writing terminal escape codes into the output of the CLI.
func Clean(s string, maxRunes int) string {
	var b strings.Builder
	runes := 0
	for _, r := range s {
		if runes == maxRunes {
			break
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		runes++
	}
	return b.String()
}
