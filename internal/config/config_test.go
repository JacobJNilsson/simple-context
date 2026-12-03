// The tests in this file check how Load layers the TOML files of a library home and which values it refuses.
// Each refused value gives an *Error that names the key and the file that set it.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/JacobJNilsson/simple-context/internal/secret"
)

// writeHome writes each file to a new home folder and returns the folder.
// A key of files is a path relative to the home, such as config.d/10-team.toml.
func writeHome(t *testing.T, files map[string]string) string {
	t.Helper()
	home := t.TempDir()
	for name, content := range files {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestHome(t *testing.T) {
	cases := []struct {
		name string
		flag string
		env  map[string]string
		want string
	}{
		{name: "the flag wins over SCTX_HOME", flag: "/flag", env: map[string]string{"SCTX_HOME": "/env", "HOME": "/home/you"}, want: "/flag"},
		{name: "SCTX_HOME wins over the default", flag: "", env: map[string]string{"SCTX_HOME": "/env", "HOME": "/home/you"}, want: "/env"},
		{name: "the default is .sctx in the user's home", flag: "", env: map[string]string{"HOME": "/home/you"}, want: "/home/you/.sctx"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Home(c.flag, func(key string) string { return c.env[key] })

			if got != c.want {
				t.Errorf("Home(%q) = %q, want %q", c.flag, got, c.want)
			}
		})
	}
}

func TestLoadMissingHomeGivesDefaults(t *testing.T) {
	home := filepath.Join(t.TempDir(), "absent")

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	want := Config{Home: home, Name: "local"}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("Load() = %+v, want %+v", c, want)
	}
}

func TestLoadMergesLayersKeyByKey(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.d/20-b.toml": "description = \"from b\"\n[mounts.team]\nurl = \"https://b.example.org/sctx\"\ntimeout = \"20s\"\n",
		"config.d/10-a.toml": "name = \"from-a\"\ndescription = \"from a\"\n[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntoken = \"env:TEAM_TOKEN\"\n",
		"config.d/notes.txt": "this file is not TOML and Load skips it",
		"config.toml":        "[mounts.team]\nurl = \"https://top.example.org/sctx\"\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	// The name and the token come from 10-a, and the description and the timeout from 20-b.
	// The url comes from config.toml, which sctx reads last.
	token, err := secret.ParseRef("env:TEAM_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Home:        home,
		Name:        "from-a",
		Description: "from b",
		Mounts: []Mount{{
			Name:    "team",
			URL:     "https://top.example.org/sctx",
			Token:   token,
			Timeout: 20 * time.Second,
			Enabled: true,
			File:    filepath.Join(home, "config.toml"),
		}},
		Files: []string{
			filepath.Join(home, "config.d", "10-a.toml"),
			filepath.Join(home, "config.d", "20-b.toml"),
			filepath.Join(home, "config.toml"),
		},
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("Load() = %+v, want %+v", c, want)
	}
}

func TestLoadListReplacesEarlierList(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.d/10-a.toml": "[mounts.foods]\ncommand = [\"adapter\", \"--region\", \"se\"]\n",
		"config.toml":        "[mounts.foods]\ncommand = [\"other\"]\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(c.Mounts[0].Command, []string{"other"}) {
		t.Errorf("Command = %q, want [other]", c.Mounts[0].Command)
	}
}

func TestLoadLaterLayerTurnsMountOff(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.d/10-team.toml": "[mounts.team]\nurl = \"https://ctx.example.org/sctx\"\n",
		"config.toml":           "[mounts.team]\nenabled = false\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	if len(c.Mounts) != 1 || c.Mounts[0].Enabled {
		t.Errorf("Mounts = %+v, want team with Enabled false", c.Mounts)
	}
}

func TestLoadSortsMountsByName(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.toml": "[mounts.zeta]\nurl = \"https://z.example.org/sctx\"\n[mounts.alpha]\nurl = \"https://a.example.org/sctx\"\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	if c.Mounts[0].Name != "alpha" || c.Mounts[1].Name != "zeta" {
		t.Errorf("mount names = %q, %q, want alpha, zeta", c.Mounts[0].Name, c.Mounts[1].Name)
	}
}

func TestLoadExpandsTilde(t *testing.T) {
	t.Setenv("HOME", "/home/you")
	home := writeHome(t, map[string]string{
		"config.toml": "[listen]\nunix = \"~/.sctx/sctx.sock\"\ntls_cert = \"~/tls/cert.pem\"\ntls_key = \"~/tls/key.pem\"\n" +
			"[mounts.foods]\ncommand = [\"adapter\"]\ndir = \"~/adapters\"\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	got := []string{c.Listen.Unix, c.Listen.TLSCert, c.Listen.TLSKey, c.Mounts[0].Dir}
	want := []string{"/home/you/.sctx/sctx.sock", "/home/you/tls/cert.pem", "/home/you/tls/key.pem", "/home/you/adapters"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
}

func TestLoadReadsListenAndSecrets(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.toml": "[listen]\nhttp = \"0.0.0.0:7410\"\nclient_tokens = [\"env:A\", \"file:/run/b.token\"]\n" +
			"[mounts.foods]\ncommand = [\"adapter\"]\nenv = { OFF_KEY = \"env:OFF_KEY\" }\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	if c.Listen.HTTP != "0.0.0.0:7410" || len(c.Listen.ClientTokens) != 2 {
		t.Errorf("Listen = %+v, want http 0.0.0.0:7410 and two client tokens", c.Listen)
	}
	if ref, ok := c.Mounts[0].Env["OFF_KEY"]; !ok || ref.IsZero() {
		t.Errorf("Env = %+v, want a reference for OFF_KEY", c.Mounts[0].Env)
	}
}

func TestLoadRefusesBadConfig(t *testing.T) {
	// Each row writes one file. wantKey is empty when the whole file fails.
	cases := []struct {
		name    string
		file    string
		config  string
		wantKey string
	}{
		{name: "an unknown top-level key", file: "config.toml", config: "title = \"local\"\n", wantKey: "title"},
		{name: "an unknown mount key", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntokn = \"env:T\"\n", wantKey: "mounts.team.tokn"},
		{name: "an unknown key in config.d", file: "config.d/10-team.toml", config: "[listen]\nport = 7410\n", wantKey: "listen.port"},
		{name: "a name that is not a segment", file: "config.toml", config: "name = \"Local\"\n", wantKey: "name"},
		{name: "a file that does not parse", file: "config.toml", config: "name = \n", wantKey: ""},
		{name: "a mount name that is not a segment", file: "config.toml", config: "[mounts.Team]\nurl = \"https://a.example.org/sctx\"\n", wantKey: "mounts.Team"},
		{name: "a mount with url and command", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ncommand = [\"adapter\"]\n", wantKey: "mounts.team"},
		{name: "a mount with neither url nor command", file: "config.toml", config: "[mounts.team]\nenabled = true\n", wantKey: "mounts.team"},
		{name: "an empty command", file: "config.toml", config: "[mounts.team]\ncommand = []\n", wantKey: "mounts.team.command"},
		{name: "a url with another scheme", file: "config.toml", config: "[mounts.team]\nurl = \"ftp://a.example.org/sctx\"\n", wantKey: "mounts.team.url"},
		{name: "an http url without a host", file: "config.toml", config: "[mounts.team]\nurl = \"https:///sctx\"\n", wantKey: "mounts.team.url"},
		{name: "a unix url without a path", file: "config.toml", config: "[mounts.team]\nurl = \"unix://\"\n", wantKey: "mounts.team.url"},
		{name: "a token on a non-loopback http url", file: "config.toml", config: "[mounts.team]\nurl = \"http://example.org/sctx\"\ntoken = \"env:T\"\n", wantKey: "mounts.team.token"},
		{name: "a literal token", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntoken = \"s3cr3t\"\n", wantKey: "mounts.team.token"},
		{name: "a literal client token", file: "config.toml", config: "[listen]\nclient_tokens = [\"env:A\", \"s3cr3t\"]\n", wantKey: "listen.client_tokens"},
		{name: "a literal env value", file: "config.toml", config: "[mounts.foods]\ncommand = [\"adapter\"]\nenv = { OFF_KEY = \"s3cr3t\" }\n", wantKey: "mounts.foods.env.OFF_KEY"},
		{name: "a timeout that does not parse", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntimeout = \"soon\"\n", wantKey: "mounts.team.timeout"},
		{name: "an empty token", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntoken = \"\"\n", wantKey: "mounts.team.token"},
		{name: "an empty timeout", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntimeout = \"\"\n", wantKey: "mounts.team.timeout"},
		{name: "a timeout of zero", file: "config.toml", config: "[mounts.team]\nurl = \"https://a.example.org/sctx\"\ntimeout = \"0s\"\n", wantKey: "mounts.team.timeout"},
		{name: "a tls_cert without a tls_key", file: "config.toml", config: "[listen]\ntls_cert = \"/tls/cert.pem\"\n", wantKey: "listen.tls_cert"},
		{name: "a tls_key without a tls_cert", file: "config.toml", config: "[listen]\ntls_key = \"/tls/key.pem\"\n", wantKey: "listen.tls_key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := writeHome(t, map[string]string{c.file: c.config})

			_, err := Load(home)

			var configErr *Error
			if !errors.As(err, &configErr) {
				t.Fatalf("Load() error = %v, want an *Error", err)
			}
			if configErr.Key != c.wantKey || configErr.File != filepath.Join(home, c.file) {
				t.Errorf("error key, file = %q, %q, want %q in %s", configErr.Key, configErr.File, c.wantKey, c.file)
			}
		})
	}
}

func TestLoadAllowsTokenOnLoopbackHTTP(t *testing.T) {
	for _, url := range []string{"http://localhost:7410/sctx", "http://127.0.0.2:7410/sctx", "http://[::1]:7410/sctx"} {
		t.Run(url, func(t *testing.T) {
			home := writeHome(t, map[string]string{"config.toml": "[mounts.team]\nurl = \"" + url + "\"\ntoken = \"env:T\"\n"})

			_, err := Load(home)
			if err != nil {
				t.Errorf("Load() error = %v, want nil", err)
			}
		})
	}
}

func TestLoadNamesTheLayerThatSetTheBadValue(t *testing.T) {
	home := writeHome(t, map[string]string{
		"config.d/10-team.toml": "[mounts.team]\nurl = \"http://example.org/sctx\"\n",
		"config.toml":           "[mounts.team]\ntoken = \"env:T\"\n",
	})

	_, err := Load(home)

	var configErr *Error
	if !errors.As(err, &configErr) {
		t.Fatalf("Load() error = %v, want an *Error", err)
	}
	if configErr.Key != "mounts.team.token" || configErr.File != filepath.Join(home, "config.toml") {
		t.Errorf("error key, file = %q, %q, want mounts.team.token in config.toml", configErr.Key, configErr.File)
	}
}

func TestLoadRefusesMoreThan64Mounts(t *testing.T) {
	var text string
	for i := range 65 {
		text += "[mounts.m" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "]\ncommand = [\"adapter\"]\n"
	}
	home := writeHome(t, map[string]string{"config.toml": text})

	_, err := Load(home)

	var configErr *Error
	if !errors.As(err, &configErr) || configErr.Key != "mounts" {
		t.Errorf("Load() error = %v, want an *Error for the key mounts", err)
	}
}
