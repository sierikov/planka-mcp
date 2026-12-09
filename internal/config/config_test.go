package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits do not apply on Windows")
	}
}

func TestPath_IsUnderTheUserConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	dir, err := os.UserConfigDir()
	require.NoError(t, err)

	p, err := Path()

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "planka-mcp", "config.json"), p)
	assert.Equal(t, home, p[:len(home)], "the test moved the config directory into a temp dir")
}

func TestSaveLoad_RoundTripWithPrivatePermissions(t *testing.T) {
	skipOnWindows(t)
	dir := filepath.Join(t.TempDir(), "sub")
	path := filepath.Join(dir, "config.json")
	in := Config{URL: "https://planka.example.com", APIKey: "key", UnsplashKey: "photos"}

	require.NoError(t, Save(path, in))

	got, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, in, got)

	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), fi.Mode().Perm())
	di, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o700), di.Mode().Perm())
}

func TestSave_TightensExistingFilePermissions(t *testing.T) {
	skipOnWindows(t)
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	require.NoError(t, os.Chmod(path, 0o644)) //nolint:gosec // G302: deliberately loose mode, to prove Save tightens it

	require.NoError(t, Save(path, Config{URL: "u", APIKey: "k"}))

	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), fi.Mode().Perm())
}

func TestSave_LeavesNoTempFilesBehind(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, Save(filepath.Join(dir, "config.json"), Config{URL: "u", APIKey: "k"}))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "config.json", entries[0].Name())
}

func TestSave_WritesOnlyTheSettingsInUse(t *testing.T) {
	tests := map[string]struct {
		in   Config
		want string
	}{
		"an API key": {
			in:   Config{URL: "https://planka.example.com", APIKey: "k"},
			want: "{\n  \"url\": \"https://planka.example.com\",\n  \"apiKey\": \"k\"\n}\n",
		},
		"a login": {
			in:   Config{URL: "https://planka.example.com", Username: "ann", Password: "pw"},
			want: "{\n  \"url\": \"https://planka.example.com\",\n  \"username\": \"ann\",\n  \"password\": \"pw\"\n}\n",
		},
		"everything": {
			in: Config{URL: "u", APIKey: "k", PublicURL: "p", UnsplashKey: "s"},
			want: "{\n  \"url\": \"u\",\n  \"apiKey\": \"k\",\n  \"publicUrl\": \"p\",\n" +
				"  \"unsplashAccessKey\": \"s\"\n}\n",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")

			require.NoError(t, Save(path, tt.in))

			raw, err := os.ReadFile(path) //nolint:gosec // G304: path is under t.TempDir()
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(raw))
		})
	}
}

func TestLoad_MissingFile(t *testing.T) {
	got, err := Load(filepath.Join(t.TempDir(), "nope.json"))

	require.NoError(t, err)
	assert.Equal(t, Config{}, got)
}

func TestLoad_InvalidJSONNamesThePathButNotTheContent(t *testing.T) {
	tests := map[string]struct {
		content, want string
	}{
		"broken":       {`{"apiKey": "s3cret-key`, "invalid JSON at byte"},
		"a stray word": {`{"password": s3cret}`, "invalid JSON at byte"},
		"a wrong type": {`{"url": "u", "password": ["s3cret"]}`, `"password" must be a string`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			require.NoError(t, os.WriteFile(path, []byte(tt.content), 0o600))

			_, err := Load(path)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "parsing "+path+": "+tt.want)
			assert.NotContains(t, err.Error(), "s3cret")
			assert.NotContains(t, err.Error(), "'s'", "not even one character of it")
		})
	}
}
