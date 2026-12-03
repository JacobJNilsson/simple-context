// The tests in this file check the printout of sctx config.
// A secret prints as <set> when it resolves and as <unset> when it does not, and its value never appears.
package config

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritePrintsSecretsAsSetOrUnset(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.d/50-team.toml": "[mounts.team]\nurl = \"https://ctx.example.org/sctx\"\ntoken = \"env:TEAM_TOKEN\"\ntimeout = \"30s\"\n",
		"config.toml": "description = \"The root library.\"\n" +
			"[listen]\nhttp = \"0.0.0.0:7410\"\nclient_tokens = [\"env:TEAM_TOKEN\", \"env:NO_SUCH_TOKEN\"]\n" +
			"[mounts.foods]\ncommand = [\"adapter\", \"--region\", \"se\"]\ndir = \"/srv/adapters\"\nenabled = false\n" +
			"env = { OFF_KEY = \"env:NO_SUCH_KEY\", \"OFF.USER\" = \"env:TEAM_TOKEN\" }\n",
	})
	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	getenv := func(name string) string {
		if name == "TEAM_TOKEN" {
			return "s3cret-team-value"
		}
		return ""
	}
	var out bytes.Buffer

	err = c.Write(&out, getenv)
	if err != nil {
		t.Fatal(err)
	}

	want := "# Home: " + home + "\n" +
		"# Files, lowest first:\n" +
		"# - " + filepath.Join(home, "config.d", "50-team.toml") + "\n" +
		"# - " + filepath.Join(home, "config.toml") + "\n" +
		"name = \"local\"\n" +
		"description = \"The root library.\"\n" +
		"\n[listen]\n" +
		"http = \"0.0.0.0:7410\"\n" +
		"client_tokens = [<set>, <unset>]\n" +
		"\n[mounts.foods]\n" +
		"command = [\"adapter\", \"--region\", \"se\"]\n" +
		"dir = \"/srv/adapters\"\n" +
		"env.\"OFF.USER\" = <set>\n" +
		"env.OFF_KEY = <unset>\n" +
		"enabled = false\n" +
		"\n[mounts.team]\n" +
		"url = \"https://ctx.example.org/sctx\"\n" +
		"token = <set>\n" +
		"timeout = \"30s\"\n"
	if out.String() != want {
		t.Errorf("Write() printed\n%s\nwant\n%s", out.String(), want)
	}
	if strings.Contains(out.String(), "s3cret-team-value") {
		t.Errorf("Write() printed the secret value")
	}
}

func TestWriteWithoutFilesPrintsTheDefaults(t *testing.T) {
	home := filepath.Join(t.TempDir(), "absent")
	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	err = c.Write(&out, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}

	want := "# Home: " + home + "\n# Files, lowest first: none\nname = \"local\"\n"
	if out.String() != want {
		t.Errorf("Write() printed %q, want %q", out.String(), want)
	}
}
