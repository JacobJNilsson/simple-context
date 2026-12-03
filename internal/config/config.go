// Package config loads the layered TOML config of one library home.
// A home holds config.d/*.toml and config.toml, and a later file wins key by key.
package config

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
)

// defaultName is the library name when no file sets name.
const defaultName = "local"

// errNotSegment reports a name that is not a path segment, so it cannot appear in a tool id or in via.
var errNotSegment = errors.New("the name must match [a-z0-9][a-z0-9_-]{0,47}")

// Error reports a config file that sctx cannot read, or a key whose value breaks a rule.
type Error struct {
	// File is the last file that set Key, or the file that sctx cannot read.
	File string
	// Key is the key path, such as mounts.team.url. It is empty when the whole file fails.
	Key string
	Err error
}

func (e *Error) Error() string {
	if e.Key == "" {
		return fmt.Sprintf("config: %s: %v", e.File, e.Err)
	}
	return fmt.Sprintf("config: %s: %s: %v", e.File, e.Key, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Config is the merged config of one library home.
type Config struct {
	// Home is the folder that Load read.
	Home string
	// Name is the library's name, shown in via and by describe. It is "local" when no file sets it.
	Name string
	// Description is shown by describe, and empty when no file sets it.
	Description string
	Listen      Listen
	// Mounts holds every mount, enabled or not, sorted by name.
	Mounts []Mount
	// Files lists the config files that exist, lowest layer first.
	Files []string
}

// Listen holds where sctx serve listens. An empty address means that sctx serve does not listen there.
type Listen struct {
	// HTTP is a host and port, such as 127.0.0.1:7410.
	HTTP string
	// Unix is the path of the Unix socket.
	Unix string
	// TLSCert and TLSKey are paths to PEM files.
	TLSCert string
	TLSKey  string
}

// Mount is one library that the library mounts under Name.
type Mount struct {
	Name string
	// URL is the endpoint of a remote mount. It is empty for a stdio mount.
	URL string
	// Command is the program and arguments of a stdio mount. It is nil for a remote mount.
	Command []string
	// Dir is the working folder of a stdio mount. It is empty when no file sets it.
	Dir string
	// Enabled is false when a layer turns the mount off.
	Enabled bool
	// File is the last file that set the mount's url or command.
	File string
}

// Home returns the home folder: flag when it is set, then SCTX_HOME, then .sctx in the user's home folder.
func Home(flag string, getenv func(string) string) string {
	if flag != "" {
		return flag
	}
	if home := getenv("SCTX_HOME"); home != "" {
		return home
	}
	return filepath.Join(getenv("HOME"), ".sctx")
}

// Load reads the config files of home and checks their values.
// A missing home or missing files give the defaults: the name "local", no listeners and no mounts.
func Load(home string) (Config, error) {
	paths, err := layerFiles(home)
	if err != nil {
		return Config{}, err
	}
	merged, src, read, err := readLayers(paths)
	if err != nil {
		return Config{}, err
	}
	fc, err := decodeMerged(merged)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	c, err := build(fc, src)
	if err != nil {
		return Config{}, err
	}
	c.Home, c.Files = home, read
	return c, nil
}

// build checks the merged values and turns them into a Config.
func build(fc fileConfig, src sources) (Config, error) {
	if !protocol.ValidSegment(fc.Name) {
		return Config{}, src.fail(toml.Key{"name"}, errNotSegment)
	}
	c := Config{Name: fc.Name, Description: fc.Description, Listen: Listen(fc.Listen)}
	for _, name := range slices.Sorted(maps.Keys(fc.Mounts)) {
		c.Mounts = append(c.Mounts, buildMount(name, fc.Mounts[name], src))
	}
	return c, nil
}

func buildMount(name string, fm fileMount, src sources) Mount {
	key := toml.Key{"mounts", name}
	file := src[child(key, "command").String()]
	if src.has(child(key, "url")) {
		file = src[child(key, "url").String()]
	}
	return Mount{Name: name, URL: fm.URL, Command: fm.Command, Dir: fm.Dir, Enabled: fm.Enabled == nil || *fm.Enabled, File: file}
}

// child returns a new key path below key, so that two children of one key never share memory.
func child(key toml.Key, parts ...string) toml.Key {
	return append(slices.Clone(key), parts...)
}

// fail returns an *Error for key, which names the last file that set the key.
func (s sources) fail(key toml.Key, err error) *Error {
	return &Error{File: s[key.String()], Key: key.String(), Err: err}
}

// has reports whether a file sets key.
func (s sources) has(key toml.Key) bool {
	_, ok := s[key.String()]
	return ok
}
