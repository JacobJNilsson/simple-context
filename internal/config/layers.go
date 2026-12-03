package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// errUnknownKey reports a key that no config setting takes, which is often a typing mistake.
var errUnknownKey = errors.New("unknown key")

// rawTable is a TOML table as the decoder gives it. A nested table is a map[string]any.
type rawTable map[string]any

// sources maps each key path that a file sets, tables included, to the last file that sets it.
// A key path is a toml.Key in its String form, such as mounts.team.token.
type sources map[string]string

// fileConfig is the shape of one config file and of the merged layers.
// A string field that holds a secret reference stays a string here, so that the check can name its key.
type fileConfig struct {
	Name        string               `toml:"name"`
	Description string               `toml:"description"`
	Listen      fileListen           `toml:"listen"`
	Mounts      map[string]fileMount `toml:"mounts"`
}

type fileListen struct {
	HTTP         string   `toml:"http"`
	Unix         string   `toml:"unix"`
	ClientTokens []string `toml:"client_tokens"`
	TLSCert      string   `toml:"tls_cert"`
	TLSKey       string   `toml:"tls_key"`
}

type fileMount struct {
	URL     string            `toml:"url"`
	Command []string          `toml:"command"`
	Dir     string            `toml:"dir"`
	Env     map[string]string `toml:"env"`
	Token   string            `toml:"token"`
	Timeout string            `toml:"timeout"`
	// Enabled is nil when no layer sets enabled, and the mount is then on.
	Enabled *bool `toml:"enabled"`
}

// layerFiles returns the .toml files of <home>/config.d in name order, then <home>/config.toml.
// A missing config.d gives none of its files. The caller skips a listed file that does not exist.
func layerFiles(home string) ([]string, error) {
	dir := filepath.Join(home, "config.d")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, &Error{File: dir, Err: err}
	}
	var paths []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".toml") {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	return append(paths, filepath.Join(home, "config.toml")), nil
}

// readLayers merges the files that exist, lowest first, and returns the merged table, its sources and the files it read.
func readLayers(paths []string) (rawTable, sources, []string, error) {
	merged, src := rawTable{}, sources{}
	var read []string
	for _, path := range paths {
		raw, err := readLayer(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		merged = mergeTables(merged, raw)
		walkKeys(raw, nil, func(key toml.Key) { src[key.String()] = path })
		read = append(read, path)
	}
	return merged, src, read, nil
}

// readLayer parses one file into a raw table.
// It also decodes the file onto a spare fileConfig, so that an unknown key or a value of the wrong type names its own file.
func readLayer(path string) (rawTable, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, &Error{File: path, Err: err}
	}
	raw := rawTable{}
	if _, err := toml.Decode(string(b), (*map[string]any)(&raw)); err != nil {
		return nil, &Error{File: path, Err: err}
	}
	var spare fileConfig
	md, err := toml.Decode(string(b), &spare)
	if err != nil {
		return nil, &Error{File: path, Err: err}
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return nil, &Error{File: path, Key: unknown[0].String(), Err: errUnknownKey}
	}
	return raw, nil
}

// mergeTables merges upper onto lower at every depth and returns a new table.
// Where both hold a table, the tables merge key by key. Any other value of upper, a list too, replaces the value of lower.
func mergeTables(lower, upper rawTable) rawTable {
	out := make(rawTable, len(lower)+len(upper))
	for k, v := range lower {
		out[k] = v
	}
	for k, v := range upper {
		low, lowTable := out[k].(map[string]any)
		up, upTable := v.(map[string]any)
		if lowTable && upTable {
			out[k] = map[string]any(mergeTables(low, up))
			continue
		}
		out[k] = v
	}
	return out
}

// walkKeys calls visit with the key path of each value below table, tables included.
func walkKeys(table rawTable, prefix toml.Key, visit func(toml.Key)) {
	for k, v := range table {
		key := child(prefix, k)
		visit(key)
		if sub, ok := v.(map[string]any); ok {
			walkKeys(sub, key, visit)
		}
	}
}

// decodeMerged decodes the merged table onto a fileConfig whose name is the default name.
func decodeMerged(merged rawTable) (fileConfig, error) {
	var text strings.Builder
	if err := toml.NewEncoder(&text).Encode(merged); err != nil {
		return fileConfig{}, err
	}
	fc := fileConfig{Name: defaultName}
	if _, err := toml.Decode(text.String(), &fc); err != nil {
		return fileConfig{}, err
	}
	return fc, nil
}
