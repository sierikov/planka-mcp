//go:build e2e

package e2e

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// homeEnv is the environment of a planka-mcp that lives in home: its settings file is under home,
// it finds no AI agent there or on its PATH, and it does not check for updates. Setup run in it
// cannot touch the settings or the agents of the machine running the tests.
func homeEnv(home string) []string {
	return serverEnv(
		"HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"AppData="+filepath.Join(home, "AppData"), "PATH="+filepath.Join(home, "bin"),
		"PLANKA_MCP_NO_UPDATE_CHECK=1",
	)
}

// runSetup runs `planka-mcp setup` in home with args, answering its questions with input, and
// returns what it printed and its exit code.
func runSetup(t *testing.T, home, input string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), env.binary, append([]string{"setup"}, args...)...) //nolint:gosec // the binary TestMain built
	cmd.Env = homeEnv(home)
	cmd.Stdin = strings.NewReader(input)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut

	err := cmd.Run()

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else {
		require.NoError(t, err)
	}
	return out.String(), errOut.String(), code
}

// savedPath is the settings file setup reported saving, which must be under home.
func savedPath(t *testing.T, home, stdout string) string {
	t.Helper()
	_, rest, ok := strings.Cut(stdout, "Saved settings to ")
	require.True(t, ok, stdout)
	path, _, ok := strings.Cut(rest, ".json.\n")
	require.True(t, ok, stdout)
	path += ".json"
	require.True(t, strings.HasPrefix(path, home), "setup saved %s, outside the test's home %s", path, home)
	return path
}

// TestSetupWithALoginThenServe signs in with a username and password the way a user types them,
// then starts the server with no PLANKA_* variables at all: it reads what setup saved.
func TestSetupWithALoginThenServe(t *testing.T) {
	p := requirePlanka(t)
	id := unique(t)
	project := p.newProject(t, "e2e-"+id)
	board := p.newBoard(t, project, "Setup "+id, "Open")
	userID, username, password := p.newLoginUser(t, id)
	p.addMember(t, board, userID)
	p.acceptTerms(t, username, password)
	home := t.TempDir()

	stdout, stderr, code := runSetup(t, home, env.url+"\n2\n"+username+"\n"+password+"\n", "-agents", "none")

	require.Zero(t, code, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.Contains(t, stdout, "Connected to "+env.url+" as E2E pw "+id+".\n")
	assert.NotContains(t, stdout+stderr, password)
	path := savedPath(t, home, stdout)
	fi, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), fi.Mode().Perm())

	cmd := exec.CommandContext(t.Context(), env.binary) //nolint:gosec // the binary TestMain built
	cmd.Env = homeEnv(home)
	cmd.Stderr = os.Stderr
	user := connect(t, &mcp.CommandTransport{Command: cmd})

	boards := callInto[[]projectBoards](t, user, "list_boards", map[string]any{"query": id})
	assert.Equal(t, []string{board.ID}, boardIDs(boards), "the server signed in as the user setup saved")
}

// TestSetupWithAnAPIKey checks a key given as flags, with -yes, as a script would.
func TestSetupWithAnAPIKey(t *testing.T) {
	p := requirePlanka(t)
	id := unique(t)
	_, key := p.newUser(t, id)
	home := t.TempDir()

	stdout, stderr, code := runSetup(t, home, "", "-url", env.url, "-api-key", key, "-agents", "none", "-yes")

	require.Zero(t, code, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.Contains(t, stdout, "Connected to "+env.url+" as E2E "+id+".\n")
	assert.NotContains(t, stdout+stderr, key)
	savedPath(t, home, stdout)
}

// TestSetupBeforeTermsAreAccepted: setup signs in the way the server does, so it reports a new
// account that has not accepted Planka's terms yet the same way, and saves nothing.
func TestSetupBeforeTermsAreAccepted(t *testing.T) {
	p := requirePlanka(t)
	_, username, password := p.newLoginUser(t, unique(t))
	home := t.TempDir()

	stdout, stderr, code := runSetup(t, home, password+"\n", "-url", env.url, "-username", username, "-agents", "none")

	assert.Equal(t, 1, code, "stdout: %s\nstderr: %s", stdout, stderr)
	assert.Contains(t, stdout, "Could not connect: Planka wants this account to accept its terms first: "+
		"log in once in the browser, then try again\n")
	assert.NotContains(t, stdout, "Saved settings")
	assert.NotContains(t, stdout+stderr, password)
}

// TestSetupWithAWrongPassword: the refusal names the username and password, not the server's
// environment variables, which setup does not use.
func TestSetupWithAWrongPassword(t *testing.T) {
	p := requirePlanka(t)
	_, username, _ := p.newLoginUser(t, unique(t))
	home := t.TempDir()

	stdout, _, code := runSetup(t, home, "not-the-password\n", "-url", env.url, "-username", username, "-agents", "none")

	assert.Equal(t, 1, code)
	assert.Contains(t, stdout, "Could not connect: Planka rejected the username or password\n")
	assert.NotContains(t, stdout, "not-the-password")
}
