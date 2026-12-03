package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestVersionFlag checks that a plain build prints dev and that the release ldflags set the version.
func TestVersionFlag(t *testing.T) {
	cases := []struct {
		name  string
		flags []string
		want  string
	}{
		{name: "plain build prints dev", flags: nil, want: "dev"},
		{name: "ldflags set the version", flags: []string{"-ldflags", "-X main.version=1.2.3"}, want: "1.2.3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "sctx")
			args := append([]string{"build", "-o", bin}, tc.flags...)
			if out, err := exec.CommandContext(context.Background(), "go", append(args, ".")...).CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s", err, out)
			}

			out, err := exec.CommandContext(context.Background(), bin, "--version").Output()
			if err != nil {
				t.Fatalf("sctx --version: %v", err)
			}

			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("sctx --version = %q, want %q", got, tc.want)
			}
		})
	}
}
