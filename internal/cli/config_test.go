// The test in this file checks that sctx config prints the merged config of the home that --home names.
// A secret prints as <set> or <unset>, and its value never appears.
package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeConfig writes content to config.toml in a new home folder and returns the folder.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestConfigPrintsTheMergedConfig(t *testing.T) {
	home := writeConfig(t, "[mounts.team]\nurl = \"https://ctx.example.org/sctx\"\ntoken = \"env:SCTX_TEAM_TOKEN\"\n"+
		"[mounts.foods]\ncommand = [\"sctx-openfoodfacts\", \"--region\", \"se\"]\nenv = { OFF_KEY = \"env:OFF_KEY\" }\n")
	getenv := func(name string) string {
		if name == "SCTX_TEAM_TOKEN" {
			return "s3cret-team-value"
		}
		return ""
	}
	var stdout, stderr bytes.Buffer

	code := Run([]string{"--home", home, "config"}, getenv, strings.NewReader(""), &stdout, &stderr, "1.2.3")

	if code != 0 || stderr.String() != "" {
		t.Fatalf("exit code = %d, stderr = %q, want 0 and no stderr", code, stderr.String())
	}
	want, err := os.ReadFile(filepath.Join("testdata", "config.golden"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(stdout.String(), home, "<home>")
	if got != string(want) {
		t.Errorf("stdout =\n%s\nwant\n%s", got, want)
	}
}
