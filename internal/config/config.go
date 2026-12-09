// Package config reads and writes the settings file that "planka-mcp setup"
// saves: the Planka URL and how to sign in to it. The command layers the
// environment variables and flags on top.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sierikov/planka-mcp/internal/atomicfile"
)

const (
	appDir   = "planka-mcp"
	fileName = "config.json"

	dirMode  = 0o700
	fileMode = 0o600
)

// Config is the content of the settings file. It signs in with an API key or
// with a username and password; setup saves one or the other.
type Config struct {
	// URL is the base URL of the Planka instance.
	URL string `json:"url"`
	// APIKey is a Planka API key.
	APIKey string `json:"apiKey,omitempty"`
	// Username and Password log in instead of an API key.
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// PublicURL is the address people open Planka at, for card links, when it
	// differs from URL. Setup never asks for it; it keeps one written by hand
	// while the URL stays the same.
	PublicURL string `json:"publicUrl,omitempty"`
	// UnsplashKey is an Unsplash access key, for photo backgrounds. Setup never
	// asks for it and keeps one written by hand.
	UnsplashKey string `json:"unsplashAccessKey,omitempty"`
}

// Path returns the location of the settings file: planka-mcp/config.json
// under the user config directory (os.UserConfigDir).
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return PathIn(dir), nil
}

// PathIn returns where the settings file lives under the config directory
// dir.
func PathIn(dir string) string {
	return filepath.Join(dir, appDir, fileName)
}

// Load reads the settings file at path. A missing file is not an error: it
// gives the zero Config, as there is nothing saved yet.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("reading %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		// The decoder's message may quote the file, which holds secrets, so
		// only its position is kept.
		return Config{}, fmt.Errorf("parsing %s: %s", path, syntaxPosition(err))
	}
	return c, nil
}

// syntaxPosition describes where err, a JSON decoding error, happened,
// without quoting the input.
func syntaxPosition(err error) string {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Sprintf("invalid JSON at byte %d", syntax.Offset)
	}
	var typ *json.UnmarshalTypeError
	if errors.As(err, &typ) {
		return fmt.Sprintf("%q must be a %s", typ.Field, typ.Type)
	}
	return "invalid JSON"
}

// Save writes c to path, creating the directory when needed. The file is
// private to the user (0600) and replaced atomically, so a reader never sees
// a half-written file. A symlink at path is kept: the file it points to is
// written.
func Save(path string, c Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(c, "", "  ") //nolint:gosec // G117: keeping the key or password is this file's job; it is private to the user (0600)
	if err != nil {
		return fmt.Errorf("encoding settings: %w", err)
	}
	data = append(data, '\n')
	if err := atomicfile.Write(path, data, fileMode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
