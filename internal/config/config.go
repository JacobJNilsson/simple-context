// Package config loads the layered TOML config of one library home.
// A home holds config.d/*.toml and config.toml, and a later file wins key by key.
package config

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/JacobJNilsson/simple-context/internal/protocol"
	"github.com/JacobJNilsson/simple-context/internal/secret"
)

// defaultName is the library name when no file sets name.
const defaultName = "local"

// The reasons that Load refuses a value with.
var (
	errNotSegment    = errors.New("the name must match [a-z0-9][a-z0-9_-]{0,47}")
	errURLAndCommand = errors.New("a mount sets exactly one of url and command")
	errEmptyCommand  = errors.New("command must name a program")
	errURLScheme     = errors.New("url must be an http, https or unix URL")
	errURLHost       = errors.New("an http or https url must name a host")
	errURLSocket     = errors.New("a unix url must name a socket path")
	errTokenOverHTTP = errors.New("a token travels over http only to a loopback host, so use https or a unix url")
	errTimeout       = errors.New("timeout must be a duration above 0, such as 30s")
	errTLSPair       = errors.New("tls_cert and tls_key must be set together")
	errTooManyMounts = fmt.Errorf("a library has at most %d mounts", protocol.MaxMounts)
)

// Error reports a config file that sctx cannot read, or a key whose value breaks a rule.
type Error struct {
	// File is the last file that set Key, or the file that sctx cannot read.
	File string
	// Key is the key path, such as mounts.team.token. It is empty when the whole file fails.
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
	// TLSCert and TLSKey are paths to PEM files. Both are set or both are empty.
	TLSCert string
	TLSKey  string
	// ClientTokens are the tokens that an http listener on a non-loopback address accepts.
	ClientTokens []secret.Ref
}

// Mount is one library that the library mounts under Name.
// Exactly one of URL and Command is set.
type Mount struct {
	Name string
	// URL is the endpoint of a remote mount, with the scheme http, https or unix.
	URL string
	// Command is the program and arguments of a stdio mount.
	Command []string
	// Dir is the working folder of a stdio mount. It is empty when no file sets it.
	Dir string
	// Env maps a variable name of a stdio mount to the secret it holds. It is nil when no file sets env.
	Env map[string]secret.Ref
	// Token is sent to the mount as a bearer token. It is the zero Ref when no file sets token.
	Token secret.Ref
	// Timeout caps the timeout of each request to the mount. It is 0 when no file sets timeout.
	Timeout time.Duration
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
	listen, err := buildListen(fc.Listen, src)
	if err != nil {
		return Config{}, err
	}
	if len(fc.Mounts) > protocol.MaxMounts {
		return Config{}, src.fail(toml.Key{"mounts"}, errTooManyMounts)
	}
	c := Config{Name: fc.Name, Description: fc.Description, Listen: listen}
	for _, name := range slices.Sorted(maps.Keys(fc.Mounts)) {
		m, err := buildMount(name, fc.Mounts[name], src)
		if err != nil {
			return Config{}, err
		}
		c.Mounts = append(c.Mounts, m)
	}
	return c, nil
}

func buildListen(fl fileListen, src sources) (Listen, error) {
	if (fl.TLSCert == "") != (fl.TLSKey == "") {
		key := toml.Key{"listen", "tls_cert"}
		if fl.TLSCert == "" {
			key = toml.Key{"listen", "tls_key"}
		}
		return Listen{}, src.fail(key, errTLSPair)
	}
	l := Listen{HTTP: fl.HTTP, Unix: expandHome(fl.Unix), TLSCert: expandHome(fl.TLSCert), TLSKey: expandHome(fl.TLSKey)}
	for _, s := range fl.ClientTokens {
		ref, err := secret.ParseRef(s)
		if err != nil {
			return Listen{}, src.fail(toml.Key{"listen", "client_tokens"}, err)
		}
		l.ClientTokens = append(l.ClientTokens, ref)
	}
	return l, nil
}

func buildMount(name string, fm fileMount, src sources) (Mount, error) {
	key := toml.Key{"mounts", name}
	if !protocol.ValidSegment(name) {
		return Mount{}, src.fail(key, errNotSegment)
	}
	file, err := checkTarget(key, fm, src)
	if err != nil {
		return Mount{}, err
	}
	m := Mount{Name: name, URL: fm.URL, Command: fm.Command, Dir: expandHome(fm.Dir), Enabled: fm.Enabled == nil || *fm.Enabled, File: file}
	if err := parseMountSecrets(&m, fm, key, src); err != nil {
		return Mount{}, err
	}
	if timeoutKey := child(key, "timeout"); src.has(timeoutKey) {
		if m.Timeout, err = parseTimeout(fm.Timeout); err != nil {
			return Mount{}, src.fail(timeoutKey, err)
		}
	}
	return m, nil
}

// checkTarget checks that the mount sets exactly one valid url or command, and returns the last file that set it.
func checkTarget(key toml.Key, fm fileMount, src sources) (string, error) {
	urlKey, commandKey := child(key, "url"), child(key, "command")
	hasURL, hasCommand := src.has(urlKey), src.has(commandKey)
	switch {
	case hasURL == hasCommand:
		return "", src.fail(key, errURLAndCommand)
	case hasCommand && len(fm.Command) == 0:
		return "", src.fail(commandKey, errEmptyCommand)
	case hasCommand:
		return src[commandKey.String()], nil
	}
	if err := checkURL(fm.URL, src.has(child(key, "token"))); err != nil {
		return "", src.fail(urlErrorKey(key, err), err)
	}
	return src[urlKey.String()], nil
}

// parseTimeout returns the duration of a mount's timeout, which must be above 0.
func parseTimeout(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, errTimeout
	}
	return d, nil
}

// child returns a new key path below key, so that two children of one key never share memory.
func child(key toml.Key, parts ...string) toml.Key {
	return append(slices.Clone(key), parts...)
}

// parseMountSecrets sets the mount's token and env from their secret references.
func parseMountSecrets(m *Mount, fm fileMount, key toml.Key, src sources) error {
	if tokenKey := child(key, "token"); src.has(tokenKey) {
		ref, err := secret.ParseRef(fm.Token)
		if err != nil {
			return src.fail(tokenKey, err)
		}
		m.Token = ref
	}
	for _, name := range slices.Sorted(maps.Keys(fm.Env)) {
		ref, err := secret.ParseRef(fm.Env[name])
		if err != nil {
			return src.fail(child(key, "env", name), err)
		}
		if m.Env == nil {
			m.Env = map[string]secret.Ref{}
		}
		m.Env[name] = ref
	}
	return nil
}

// checkURL checks a mount's url. A token on an http url needs a loopback host, so that the token never crosses a network in clear text.
func checkURL(raw string, hasToken bool) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errURLScheme
	}
	switch u.Scheme {
	case "unix":
		if u.Path == "" {
			return errURLSocket
		}
	case "http", "https":
		if u.Hostname() == "" {
			return errURLHost
		}
		if u.Scheme == "http" && hasToken && !IsLoopback(u.Hostname()) {
			return errTokenOverHTTP
		}
	default:
		return errURLScheme
	}
	return nil
}

// urlErrorKey returns the key that a checkURL error belongs to: token for a token over http, and url otherwise.
func urlErrorKey(mount toml.Key, err error) toml.Key {
	if errors.Is(err, errTokenOverHTTP) {
		return child(mount, "token")
	}
	return child(mount, "url")
}

// IsLoopback reports whether host is localhost or an address in 127.0.0.0/8 or ::1.
func IsLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// expandHome replaces a leading ~ in path with the user's home folder.
// The path stays as it is when the home folder is unknown.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(userHome, path[1:])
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
