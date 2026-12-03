// The tests in this file check how Load layers the TOML files of a library home and which values it refuses.
// Each refused value gives an *Error that names the key and the file that set it.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
		"config.d/20-b.toml": "description = \"from b\"\n[mounts.team]\nurl = \"https://b.example.org/sctx\"\n[listen]\nunix = \"/run/b.sock\"\n",
		"config.d/10-a.toml": "name = \"from-a\"\ndescription = \"from a\"\n[mounts.team]\nurl = \"https://a.example.org/sctx\"\n[listen]\nhttp = \"127.0.0.1:7410\"\n",
		"config.d/notes.txt": "this file is not TOML and Load skips it",
		"config.toml":        "[mounts.team]\nurl = \"https://top.example.org/sctx\"\n",
	})

	c, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}

	// The name and listen.http come from 10-a, and the description and listen.unix from 20-b.
	// The url comes from config.toml, which sctx reads last.
	want := Config{
		Home:        home,
		Name:        "from-a",
		Description: "from b",
		Listen:      Listen{HTTP: "127.0.0.1:7410", Unix: "/run/b.sock"},
		Mounts: []Mount{{
			Name:    "team",
			URL:     "https://top.example.org/sctx",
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
