package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/config"
)

// noSettings stands for a machine where planka-mcp setup never ran.
func noSettings() (config.Config, error) { return config.Config{}, nil }

// settings returns a reader of a settings file that holds c.
func settings(c config.Config) func() (config.Config, error) {
	return func() (config.Config, error) { return c, nil }
}

// TestLoadConfigSettingsFile: in stdio mode the settings file fills in what the environment and
// the flags leave unset, as long as its URL is the one in use.
func TestLoadConfigSettingsFile(t *testing.T) {
	const fileURL = "https://planka.example.com"
	key := config.Config{URL: fileURL, APIKey: "file-key"}
	login := config.Config{URL: fileURL, Username: "ann", Password: " file pass "}
	tests := map[string]struct {
		args    []string
		env     map[string]string
		file    config.Config
		want    Config
		wantErr string
	}{
		"the file alone, with a key": {
			file: key,
			want: Config{URL: fileURL, PublicURL: fileURL, APIKey: "file-key", Transport: "stdio", Addr: ":8080"},
		},
		"the file alone, with a login": {
			file: login,
			want: Config{URL: fileURL, PublicURL: fileURL, Username: "ann", Password: " file pass ", Transport: "stdio", Addr: ":8080"},
		},
		"the same URL in the environment": {
			env:  map[string]string{"PLANKA_URL": "https://Planka.example.com/"},
			file: key,
			want: Config{URL: "https://Planka.example.com/", PublicURL: "https://Planka.example.com/", APIKey: "file-key", Transport: "stdio", Addr: ":8080"},
		},
		"a key in the environment beats the file's login": {
			env:  map[string]string{"PLANKA_API_KEY": "env-key"},
			file: login,
			want: Config{URL: fileURL, PublicURL: fileURL, APIKey: "env-key", Transport: "stdio", Addr: ":8080"},
		},
		"a login in the environment beats the file's key": {
			env:  map[string]string{"PLANKA_USERNAME": "bob", "PLANKA_PASSWORD": "env-pass"},
			file: key,
			want: Config{URL: fileURL, PublicURL: fileURL, Username: "bob", Password: "env-pass", Transport: "stdio", Addr: ":8080"},
		},
		"credentials are not mixed": {
			env:     map[string]string{"PLANKA_PASSWORD": "env-pass"},
			file:    login,
			wantErr: "PLANKA_USERNAME and PLANKA_PASSWORD go together",
		},
		"the file's public URL and Unsplash key": {
			file: config.Config{URL: fileURL, APIKey: "file-key", PublicURL: "https://boards.example.com", UnsplashKey: "photos"},
			want: Config{
				URL: fileURL, PublicURL: "https://boards.example.com", APIKey: "file-key", UnsplashKey: "photos",
				Transport: "stdio", Addr: ":8080",
			},
		},
		"the environment beats the file's public URL and Unsplash key": {
			env:  map[string]string{"PLANKA_PUBLIC_URL": "https://env.example.com", "UNSPLASH_ACCESS_KEY": "env-photos"},
			file: config.Config{URL: fileURL, APIKey: "file-key", PublicURL: "https://boards.example.com", UnsplashKey: "photos"},
			want: Config{
				URL: fileURL, PublicURL: "https://env.example.com", APIKey: "file-key", UnsplashKey: "env-photos",
				Transport: "stdio", Addr: ":8080",
			},
		},
		"another URL with its own key leaves the file out": {
			env:  map[string]string{"PLANKA_URL": "https://other.example.com", "PLANKA_API_KEY": "env-key"},
			file: config.Config{URL: fileURL, APIKey: "file-key", PublicURL: "https://boards.example.com", UnsplashKey: "photos"},
			want: Config{URL: "https://other.example.com", PublicURL: "https://other.example.com", APIKey: "env-key", Transport: "stdio", Addr: ":8080"},
		},
		"another URL never gets the file's key": {
			args:    []string{"-url", "https://other.example.com"},
			file:    key,
			wantErr: "the settings planka-mcp setup saved are for https://planka.example.com, but PLANKA_URL (or -url) is https://other.example.com",
		},
		"another URL never gets the file's password": {
			env:     map[string]string{"PLANKA_URL": "https://other.example.com"},
			file:    login,
			wantErr: "the settings planka-mcp setup saved are for https://planka.example.com",
		},
		"no file and no environment": {
			wantErr: `PLANKA_URL is required (or pass -url, or run "planka-mcp setup")`,
		},
		"a URL without credentials": {
			env:     map[string]string{"PLANKA_URL": fileURL},
			wantErr: `stdio mode needs PLANKA_API_KEY, or PLANKA_USERNAME and PLANKA_PASSWORD, or the settings "planka-mcp setup" saves`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := loadConfig(tt.args, env(tt.env), settings(tt.file))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.NotContains(t, err.Error(), "file-key")
				assert.NotContains(t, err.Error(), "file pass")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestLoadConfigHTTPNeverReadsTheSettingsFile: http mode takes each client's own key, so a key or
// password saved for stdio must never reach it, and a broken file must not stop it.
func TestLoadConfigHTTPNeverReadsTheSettingsFile(t *testing.T) {
	read := func() (config.Config, error) {
		t.Error("http mode read the settings file")
		return config.Config{URL: "https://planka.example.com", APIKey: "file-key"}, nil
	}
	for name, args := range map[string][]string{
		"from the environment": nil,
		"from a flag":          {"-transport", "http"},
	} {
		t.Run(name, func(t *testing.T) {
			e := map[string]string{"PLANKA_URL": "http://planka:1337"}
			if args == nil {
				e["PLANKA_MCP_TRANSPORT"] = "http"
			}

			got, err := loadConfig(args, env(e), read)

			require.NoError(t, err)
			assert.Equal(t, Config{URL: "http://planka:1337", PublicURL: "http://planka:1337", Transport: "http", Addr: ":8080"}, got)
		})
	}

	_, err := loadConfig(nil, env(map[string]string{"PLANKA_MCP_TRANSPORT": "http"}), read)
	require.EqualError(t, err, "PLANKA_URL is required (or pass -url)", "http mode does not point at setup")
}

func TestLoadConfigReportsABrokenSettingsFile(t *testing.T) {
	broken := func() (config.Config, error) {
		return config.Config{}, errors.New("parsing config.json: invalid JSON at byte 3")
	}

	_, err := loadConfig(nil, env(map[string]string{"PLANKA_URL": "http://p", "PLANKA_API_KEY": "k"}), broken)

	require.EqualError(t, err, "parsing config.json: invalid JSON at byte 3")
}

// TestSavedSettings reads the file setup writes, from the user config directory, which the test
// moves into a temp dir.
func TestSavedSettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))

	got, err := savedSettings()
	require.NoError(t, err)
	assert.Equal(t, config.Config{}, got, "no file is no settings")

	path, err := config.Path()
	require.NoError(t, err)
	require.Equal(t, home, path[:len(home)], "the settings file is in the temp dir")
	want := config.Config{URL: "https://planka.example.com", APIKey: "k"}
	require.NoError(t, config.Save(path, want))

	got, err = savedSettings()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
