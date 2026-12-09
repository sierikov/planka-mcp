package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/agents"
	"github.com/sierikov/planka-mcp/internal/config"
)

const (
	testURL      = "https://planka.example.com"
	testKey      = "secret-key"
	testUser     = "ann"
	testPassword = "secret-pass"
)

// keyPrompt and the others are the prompts as Run prints them.
const (
	urlPrompt      = "Planka URL: "
	methodPrompt   = "Sign in with 1) an API key or 2) your username and password? "
	keyPrompt      = "API key (Planka admins create it: Administration → Users → the user → API Key)"
	usernamePrompt = "Username or email"
	passwordPrompt = "Password"
	keepsSaved     = ", Enter keeps the saved one: "
)

// testEntry is the entry every test hands to Run.
var testEntry = agents.Entry{Command: "npx", Args: []string{"-y", "@sierikov/planka-mcp@latest"}}

// withKey and withLogin are settings that sign in each way.
var (
	withKey   = config.Config{URL: testURL, APIKey: testKey}
	withLogin = config.Config{URL: testURL, Username: testUser, Password: testPassword}
)

// fakeAgent records the entries it is asked to add.
type fakeAgent struct {
	id, name string
	detected bool
	result   agents.Result
	err      error
	added    []agents.Entry
}

func (f *fakeAgent) ID() string   { return f.id }
func (f *fakeAgent) Name() string { return f.name }
func (f *fakeAgent) Detect() bool { return f.detected }

func (f *fakeAgent) Add(_ context.Context, e agents.Entry) (agents.Result, error) {
	f.added = append(f.added, e)
	return f.result, f.err
}

// fakeVerify stands in for signing in to Planka. The first `failures` calls
// return err; later ones return acct.
type fakeVerify struct {
	acct     Account
	err      error
	failures int
	calls    []config.Config
}

func (v *fakeVerify) check(_ context.Context, c config.Config) (Account, error) {
	v.calls = append(v.calls, c)
	if len(v.calls) <= v.failures {
		return Account{}, v.err
	}
	return v.acct, nil
}

// hiddenInput stands in for the terminal's hidden prompt: each read returns
// the next answer, and counts it.
type hiddenInput struct {
	answers []string
	asked   int
}

func (h *hiddenInput) read() (string, error) {
	if h.asked >= len(h.answers) {
		return "", errors.New("the test gave no more hidden answers")
	}
	h.asked++
	return h.answers[h.asked-1], nil
}

// fixture is everything Run needs: two detected fake agents, a fake check
// that accepts any settings, and a settings file in a temp directory.
type fixture struct {
	deps   Deps
	a, b   *fakeAgent
	verify *fakeVerify
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		a:      &fakeAgent{id: "fake-a", name: "Fake A", detected: true},
		b:      &fakeAgent{id: "fake-b", name: "Fake B", detected: true},
		verify: &fakeVerify{acct: Account{Name: "Ann Example"}},
	}
	f.deps = Deps{
		ConfigPath: filepath.Join(t.TempDir(), "planka-mcp", "config.json"),
		Agents:     []agents.Agent{f.a, f.b},
		Verify:     f.verify.check,
		Entry:      testEntry,
	}
	return f
}

// hidden makes the hidden prompt answer with answers, one per read.
func (f *fixture) hidden(answers ...string) *hiddenInput {
	h := &hiddenInput{answers: answers}
	f.deps.ReadSecret = h.read
	return h
}

// run runs setup on scripted input and returns what it printed.
func (f *fixture) run(t *testing.T, input string, opts Options) (string, error) {
	t.Helper()
	var out strings.Builder
	err := Run(t.Context(), strings.NewReader(input), &out, opts, f.deps)
	return out.String(), err
}

// seed writes c as the settings that are already saved.
func (f *fixture) seed(t *testing.T, c config.Config) {
	t.Helper()
	require.NoError(t, config.Save(f.deps.ConfigPath, c))
}

// saved reads the settings file back.
func (f *fixture) saved(t *testing.T) config.Config {
	t.Helper()
	c, err := config.Load(f.deps.ConfigPath)
	require.NoError(t, err)
	return c
}

func (f *fixture) requireNothingSaved(t *testing.T) {
	t.Helper()
	_, err := os.Stat(f.deps.ConfigPath)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

// yes is the set of options that makes setup run without a prompt.
func yes() Options {
	return Options{URL: testURL, APIKey: testKey, Yes: true}
}

func TestRun_InteractiveWithAnAPIKey(t *testing.T) {
	f := newFixture(t)

	// The URL, Enter for an API key, the key, Enter for all agents.
	out, err := f.run(t, "https://planka.example.com/\n\nsecret-key\n\n", Options{})

	require.NoError(t, err)
	assert.Equal(t, withKey, f.saved(t))
	assert.Equal(t, []config.Config{withKey}, f.verify.calls)
	assert.Contains(t, out, urlPrompt)
	assert.Contains(t, out, methodPrompt+"[1]: ")
	assert.Contains(t, out, keyPrompt+": ")
	assert.Contains(t, out, "Connected to https://planka.example.com as Ann Example.\n")
	assert.Contains(t, out, "Saved settings to "+f.deps.ConfigPath+".")
	assert.Contains(t, out, "  1. Fake A\n  2. Fake B\n")
	assert.Contains(t, out, `Add planka to all of these? Press Enter for all, or type numbers (e.g. 1,3), or "none": `)
	assert.Contains(t, out, "✓ Fake A: added.")
	assert.Contains(t, out, "✓ Fake B: added.")
	assert.Equal(t, []agents.Entry{testEntry}, f.a.added)
	assert.Equal(t, []agents.Entry{testEntry}, f.b.added)
	assert.NotContains(t, out, testKey)
	assert.NotContains(t, out, "Username")
}

func TestRun_InteractiveWithAUsernameAndPassword(t *testing.T) {
	f := newFixture(t)

	// The password keeps its spaces; only the line ending goes.
	out, err := f.run(t, "https://planka.example.com\n2\n ann \n secret pass \n\n", Options{})

	require.NoError(t, err)
	want := config.Config{URL: testURL, Username: testUser, Password: " secret pass "}
	assert.Equal(t, want, f.saved(t))
	assert.Equal(t, []config.Config{want}, f.verify.calls)
	assert.Contains(t, out, usernamePrompt+": ")
	assert.Contains(t, out, passwordPrompt+": ")
	assert.Contains(t, out, "Connected to https://planka.example.com as Ann Example.\n")
	assert.NotContains(t, out, "secret pass")
	assert.NotContains(t, out, keyPrompt)
}

func TestRun_ReadsSecretsWithReadSecret(t *testing.T) {
	t.Run("the API key", func(t *testing.T) {
		f := newFixture(t)
		f.hidden(" hidden-key \n")

		// The input has no key line: the key must come from ReadSecret.
		out, err := f.run(t, "https://planka.example.com\n1\nnone\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, config.Config{URL: testURL, APIKey: "hidden-key"}, f.saved(t))
		assert.NotContains(t, out, "hidden-key")
		assert.Contains(t, out, keyPrompt+": \n", "the prompt line ends after the hidden answer")
	})
	t.Run("the password", func(t *testing.T) {
		f := newFixture(t)
		f.hidden(" hidden pass ")

		out, err := f.run(t, "https://planka.example.com\n2\nann\nnone\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, config.Config{URL: testURL, Username: testUser, Password: " hidden pass "}, f.saved(t))
		assert.NotContains(t, out, "hidden pass")
	})
}

func TestRun_ReadSecretErrorStopsSetup(t *testing.T) {
	f := newFixture(t)
	errTerminal := errors.New("not a terminal")
	f.deps.ReadSecret = func() (string, error) { return "", errTerminal }

	_, err := f.run(t, "https://planka.example.com\n\n", Options{})

	require.ErrorIs(t, err, errTerminal)
	require.ErrorContains(t, err, "reading the API key")
	assert.Empty(t, f.verify.calls)
	f.requireNothingSaved(t)
}

func TestRun_KeepsSavedValuesOnEnter(t *testing.T) {
	t.Run("an API key", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withKey)

		// The URL, the way to sign in, the key and the agents.
		out, err := f.run(t, "\n\n\n\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, withKey, f.saved(t))
		assert.Equal(t, []config.Config{withKey}, f.verify.calls)
		assert.Contains(t, out, "Planka URL [https://planka.example.com]: ")
		assert.Contains(t, out, methodPrompt+"[1]: ")
		assert.Contains(t, out, keyPrompt+keepsSaved)
		assert.Len(t, f.a.added, 1)
		assert.NotContains(t, out, testKey)
	})
	t.Run("a login", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withLogin)

		// The URL, the way to sign in, the username, the password and the agents.
		out, err := f.run(t, "\n\n\n\n\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, withLogin, f.saved(t))
		assert.Equal(t, []config.Config{withLogin}, f.verify.calls)
		assert.Contains(t, out, methodPrompt+"[2]: ")
		assert.Contains(t, out, usernamePrompt+" [ann]: ")
		assert.Contains(t, out, passwordPrompt+keepsSaved)
		assert.NotContains(t, out, testPassword)
	})
	t.Run("a -yes run", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withLogin)

		out, err := f.run(t, "", Options{Yes: true})

		require.NoError(t, err)
		assert.Equal(t, []config.Config{withLogin}, f.verify.calls)
		assert.Equal(t, withLogin, f.saved(t))
		assert.NotContains(t, out, "Planka URL")
	})
}

func TestRun_SwitchesTheWayOfSigningIn(t *testing.T) {
	t.Run("from a key to a login", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withKey)

		_, err := f.run(t, "\n2\nann\nsecret-pass\nnone\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, withLogin, f.saved(t), "the key is not kept beside the login")
	})
	t.Run("from a login to a key", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withLogin)

		out, err := f.run(t, "\n1\nsecret-key\nnone\n", Options{})

		require.NoError(t, err)
		assert.Equal(t, withKey, f.saved(t), "the login is not kept beside the key")
		assert.NotContains(t, out, keepsSaved, "there is no saved key to keep")
	})
}

// A saved key or password belongs to the Planka it was saved for: it is never
// offered for, or sent to, another address.
func TestRun_SavedSecretsStayWithTheirURL(t *testing.T) {
	t.Run("an API key", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withKey)

		out, err := f.run(t, "https://other.example.com\n\n\n", Options{})

		require.EqualError(t, err, "an API key is required")
		assert.NotContains(t, out, keepsSaved)
		assert.Empty(t, f.verify.calls)
		assert.Equal(t, withKey, f.saved(t), "nothing changed")
	})
	t.Run("a password", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withLogin)

		out, err := f.run(t, "https://other.example.com\n\n\n\n", Options{})

		require.EqualError(t, err, "a password is required")
		assert.Contains(t, out, usernamePrompt+" [ann]: ", "a username is no secret")
		assert.NotContains(t, out, keepsSaved)
		assert.Empty(t, f.verify.calls)
	})
	t.Run("a password, for another username", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withLogin)

		out, err := f.run(t, "\n\nbob\n\n", Options{})

		require.EqualError(t, err, "a password is required")
		assert.NotContains(t, out, keepsSaved)
		assert.Empty(t, f.verify.calls)
	})
	t.Run("a -yes run with another URL", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withKey)

		_, err := f.run(t, "", Options{URL: "https://other.example.com", Yes: true})

		require.EqualError(t, err, "an API key is required")
		assert.Empty(t, f.verify.calls)
	})
	t.Run("the same URL with another case and a slash", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, withKey)

		_, err := f.run(t, "", Options{URL: "HTTPS://Planka.Example.com/", Yes: true})

		require.NoError(t, err)
		assert.Equal(t, []config.Config{{URL: "HTTPS://Planka.Example.com", APIKey: testKey}}, f.verify.calls)
	})
}

func TestRun_KeepsHandWrittenSettings(t *testing.T) {
	handWritten := config.Config{URL: testURL, APIKey: testKey, PublicURL: "https://boards.example.com", UnsplashKey: "photos"}

	t.Run("for the same Planka", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, handWritten)

		_, err := f.run(t, "", Options{Yes: true})

		require.NoError(t, err)
		assert.Equal(t, handWritten, f.saved(t))
	})
	t.Run("for another Planka the public URL goes", func(t *testing.T) {
		f := newFixture(t)
		f.seed(t, handWritten)

		_, err := f.run(t, "", Options{URL: "https://other.example.com", APIKey: "other-key", Yes: true})

		require.NoError(t, err)
		assert.Equal(t, config.Config{URL: "https://other.example.com", APIKey: "other-key", UnsplashKey: "photos"}, f.saved(t))
	})
}

func TestRun_FlagsReplaceSavedValues(t *testing.T) {
	f := newFixture(t)
	f.seed(t, config.Config{URL: "https://old.example.com", APIKey: "old-key"})

	// Enter at the agents.
	out, err := f.run(t, "\n", Options{URL: " https://new.example.com// ", APIKey: " new-key "})

	require.NoError(t, err)
	assert.Equal(t, config.Config{URL: "https://new.example.com", APIKey: "new-key"}, f.saved(t))
	assert.NotContains(t, out, "Planka URL")
	assert.NotContains(t, out, "Sign in with")
	assert.NotContains(t, out, "API key")
}

func TestRun_UsernameFlagAsksForThePasswordOnly(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, "secret-pass\nnone\n", Options{URL: testURL, Username: testUser})

	require.NoError(t, err)
	assert.Equal(t, withLogin, f.saved(t))
	assert.NotContains(t, out, "Sign in with")
	assert.NotContains(t, out, usernamePrompt)
	assert.Contains(t, out, passwordPrompt+": ")
}

func TestRun_MethodPromptRejectsAnUnknownAnswer(t *testing.T) {
	f := newFixture(t)

	_, err := f.run(t, "https://planka.example.com\nkey\n", Options{})

	require.EqualError(t, err, `unexpected answer "key": type 1 or 2`)
	assert.Empty(t, f.verify.calls)
	f.requireNothingSaved(t)
}

func TestRun_BadURL(t *testing.T) {
	for _, bad := range []string{"planka.example.com", "ftp://planka.example.com", "https://"} {
		t.Run(bad, func(t *testing.T) {
			f := newFixture(t)
			opts := yes()
			opts.URL = bad

			_, err := f.run(t, "", opts)

			require.ErrorContains(t, err, "is not an http(s) URL: use the address you open Planka at, such as https://planka.example.com")
			assert.Empty(t, f.verify.calls)
			f.requireNothingSaved(t)
		})
	}
}

func TestRun_YesNeedsEverything(t *testing.T) {
	tests := map[string]struct {
		opts Options
		want string
	}{
		"no URL":                     {Options{APIKey: testKey, Yes: true}, "a Planka URL is required"},
		"no key":                     {Options{URL: testURL, Yes: true}, "an API key is required"},
		"a username but no password": {Options{URL: testURL, Username: testUser, Yes: true}, "a password is required: run setup without -yes to type it"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			_, err := f.run(t, "", tt.opts)

			require.EqualError(t, err, tt.want)
			assert.Empty(t, f.verify.calls)
			f.requireNothingSaved(t)
		})
	}
}

func TestRun_VerifyFailsThreeTimesInteractive(t *testing.T) {
	f := newFixture(t)
	f.verify.err = errors.New("Planka rejected the API key (HTTP 401)")
	f.verify.failures = 99
	// Attempt 1 types everything, attempt 2 keeps the URL and the way to sign
	// in and types another key, attempt 3 changes everything.
	input := "https://planka.example.com\n\nfirst-key\n" + "\n\nsecond-key\n" + "https://other.example.com\n2\nbob\npw\n"

	out, err := f.run(t, input, Options{})

	require.EqualError(t, err, "could not connect after 3 attempts")
	assert.Equal(t, []config.Config{
		{URL: testURL, APIKey: "first-key"},
		{URL: testURL, APIKey: "second-key"},
		{URL: "https://other.example.com", Username: "bob", Password: "pw"},
	}, f.verify.calls)
	assert.Equal(t, 3, strings.Count(out, "Could not connect: Planka rejected the API key (HTTP 401)\n"))
	assert.Contains(t, out, "Planka URL [https://planka.example.com]: ")
	// Nothing is saved, so a failed key is never offered as the saved one.
	assert.NotContains(t, out, keepsSaved)
	f.requireNothingSaved(t)
	assert.Empty(t, f.a.added)
}

func TestRun_RetryKeepsTheUsernameButNotThePassword(t *testing.T) {
	f := newFixture(t)
	f.verify.err = errors.New("Planka rejected the username or password")
	f.verify.failures = 1
	// Attempt 1 fails; attempt 2 presses Enter at the URL, the way to sign in
	// and the username, and types the password again.
	input := "https://planka.example.com\n2\nann\nwrong\n" + "\n\n\nsecret-pass\n" + "none\n"

	out, err := f.run(t, input, Options{})

	require.NoError(t, err)
	assert.Equal(t, []config.Config{
		{URL: testURL, Username: testUser, Password: "wrong"},
		withLogin,
	}, f.verify.calls)
	assert.Contains(t, out, methodPrompt+"[2]: ")
	assert.Contains(t, out, usernamePrompt+" [ann]: ")
	assert.NotContains(t, out, keepsSaved, "the password that failed is not offered")
	assert.Equal(t, withLogin, f.saved(t))
}

func TestRun_RetryFallsBackToTheSavedKey(t *testing.T) {
	f := newFixture(t)
	f.seed(t, withKey)
	f.verify.err = errors.New("Planka rejected the API key (HTTP 401)")
	f.verify.failures = 1
	// Attempt 1 keeps the URL and types a key that fails; attempt 2 presses
	// Enter at every prompt.
	input := "\n\ntyped-key\n" + "\n\n\n" + "none\n"

	out, err := f.run(t, input, Options{})

	require.NoError(t, err)
	assert.Equal(t, []config.Config{{URL: testURL, APIKey: "typed-key"}, withKey}, f.verify.calls)
	assert.Equal(t, 2, strings.Count(out, keyPrompt+keepsSaved))
	assert.Equal(t, withKey, f.saved(t))
}

func TestRun_RetryAsksWhatTheFlagsGave(t *testing.T) {
	f := newFixture(t)
	f.verify.err = errors.New("Planka rejected the API key (HTTP 401)")
	f.verify.failures = 1

	out, err := f.run(t, "\n\nright-key\nnone\n", Options{URL: testURL, APIKey: "wrong-key"})

	require.NoError(t, err)
	assert.Equal(t, []config.Config{{URL: testURL, APIKey: "wrong-key"}, {URL: testURL, APIKey: "right-key"}}, f.verify.calls)
	assert.Contains(t, out, "Planka URL [https://planka.example.com]: ")
}

func TestRun_YesDoesNotRetryAFailedCheck(t *testing.T) {
	f := newFixture(t)
	errDown := errors.New("connection refused")
	f.verify.err = errDown
	f.verify.failures = 99

	out, err := f.run(t, "", yes())

	require.ErrorIs(t, err, errDown)
	assert.Len(t, f.verify.calls, 1)
	assert.NotContains(t, out, "Planka URL")
	f.requireNothingSaved(t)
}

func TestRun_NeverPrintsTheSecrets(t *testing.T) {
	tests := map[string]struct {
		opts   Options
		input  string
		secret string
	}{
		"interactive, a key": {
			opts: Options{URL: testURL, APIKey: testKey},
			// Attempts 2 and 3 press Enter at the URL and the way to sign in.
			input:  strings.Repeat("\n\n"+testKey+"\n", 2),
			secret: testKey,
		},
		"interactive, a login": {
			opts: Options{URL: testURL, Username: testUser},
			// Attempts 2 and 3 press Enter at the URL, the way to sign in and the
			// username.
			input:  testPassword + "\n" + strings.Repeat("\n\n\n"+testPassword+"\n", 2),
			secret: testPassword,
		},
		"yes": {opts: yes(), secret: testKey},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			// Like a server or proxy that echoes the credentials back.
			f.deps.Verify = func(_ context.Context, c config.Config) (Account, error) {
				return Account{}, errors.New("server rejected " + c.APIKey + c.Password)
			}

			out, err := f.run(t, tt.input, tt.opts)

			require.Error(t, err)
			assert.Contains(t, out+err.Error(), "server rejected ***")
			assert.NotContains(t, out, tt.secret)
			assert.NotContains(t, err.Error(), tt.secret)
		})
	}
}

func TestRun_AgentsGetTheCommandOnly(t *testing.T) {
	for name, opts := range map[string]Options{
		"a key":   yes(),
		"a login": {URL: testURL, Username: testUser, Agents: []string{"fake-a", "fake-b"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			_, err := f.run(t, testPassword+"\n", opts)

			require.NoError(t, err)
			for _, a := range []*fakeAgent{f.a, f.b} {
				assert.Equal(t, []agents.Entry{testEntry}, a.added, "agents get the command only, never a secret")
			}
		})
	}
}

func TestRun_YesWithFlags(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, "", yes())

	require.NoError(t, err)
	assert.Equal(t, withKey, f.saved(t))
	assert.Equal(t, []agents.Entry{testEntry}, f.a.added)
	assert.Equal(t, []agents.Entry{testEntry}, f.b.added)
	for _, prompt := range []string{"Planka URL", "Sign in with", "API key", "Username", "Password", "Press Enter", "1. Fake A"} {
		assert.NotContains(t, out, prompt)
	}
	assert.Contains(t, out, "Connected to https://planka.example.com as Ann Example.\n")
	assert.Contains(t, out, "Saved settings to ")
}

func TestRun_InteractiveAgentChoice(t *testing.T) {
	tests := []struct {
		answer     string
		wantA      int
		wantB      int
		wantErrMsg string
	}{
		{answer: "", wantA: 1, wantB: 1},
		{answer: "1", wantA: 1},
		{answer: "2", wantB: 1},
		{answer: "2,1", wantA: 1, wantB: 1},
		{answer: " 1 , 2 ", wantA: 1, wantB: 1},
		{answer: "1 2", wantA: 1, wantB: 1},
		{answer: "1,1", wantA: 1},
		{answer: "none"},
		{answer: "NONE"},
		{answer: "3", wantErrMsg: `invalid choice "3"`},
		{answer: "0", wantErrMsg: `invalid choice "0"`},
		{answer: "x", wantErrMsg: `invalid choice "x"`},
		{answer: ",", wantErrMsg: `invalid choice ","`},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.answer), func(t *testing.T) {
			f := newFixture(t)
			// Fake C is not installed, so it is never listed and 3 is out of range.
			f.deps.Agents = append(f.deps.Agents, &fakeAgent{id: "fake-c", name: "Fake C"})

			out, err := f.run(t, tt.answer+"\n", Options{URL: testURL, APIKey: testKey})

			assert.Contains(t, out, "  1. Fake A\n  2. Fake B\nAdd planka to all of these?")
			assert.NotContains(t, out, "Fake C")
			if tt.wantErrMsg != "" {
				require.ErrorContains(t, err, tt.wantErrMsg)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, f.a.added, tt.wantA)
			assert.Len(t, f.b.added, tt.wantB)
		})
	}
}

func TestRun_AgentsFlagPicksByID(t *testing.T) {
	f := newFixture(t)
	opts := yes()
	opts.Agents = []string{"fake-b"}

	out, err := f.run(t, "", opts)

	require.NoError(t, err)
	assert.Empty(t, f.a.added)
	assert.Equal(t, []agents.Entry{testEntry}, f.b.added)
	assert.Contains(t, out, "✓ Fake B: added.")
	assert.NotContains(t, out, "Fake A")
}

func TestRun_AgentsFlagBeatsThePromptWhenInteractive(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, "", Options{URL: testURL, APIKey: testKey, Agents: []string{"fake-a", "fake-a"}})

	require.NoError(t, err)
	assert.NotContains(t, out, "Press Enter")
	assert.Len(t, f.a.added, 1)
	assert.Empty(t, f.b.added)
}

func TestRun_AgentsFlagUndetected(t *testing.T) {
	f := newFixture(t)
	f.b.detected = false
	opts := yes()

	opts.Agents = []string{"fake-b"}
	_, err := f.run(t, "", opts)
	require.EqualError(t, err, "Fake B was not found on this machine")

	// One bad ID stops the whole step: the good one is not added either.
	opts.Agents = []string{"fake-a", "fake-b"}
	_, err = f.run(t, "", opts)
	require.EqualError(t, err, "Fake B was not found on this machine")

	assert.Empty(t, f.a.added)
	assert.Empty(t, f.b.added)
}

func TestRun_AgentsNone(t *testing.T) {
	f := newFixture(t)
	opts := yes()
	opts.Agents = []string{"none"}

	out, err := f.run(t, "", opts)

	require.NoError(t, err)
	assert.Empty(t, f.a.added)
	assert.Empty(t, f.b.added)
	assert.NotContains(t, out, "No supported agents found")
	assert.Equal(t, withKey, f.saved(t))
}

func TestRun_NoAgentsDetectedPrintsManualEntry(t *testing.T) {
	tests := []struct {
		name  string
		entry agents.Entry
		want  string
	}{
		{
			name:  "npx",
			entry: testEntry,
			want:  `No supported agents found. Add this server to your agent by hand: command npx, args ["-y","@sierikov/planka-mcp@latest"].`,
		},
		{
			name:  "no args",
			entry: agents.Entry{Command: "/home/me/go/bin/planka-mcp"},
			want:  `No supported agents found. Add this server to your agent by hand: command /home/me/go/bin/planka-mcp, args [].`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.a.detected, f.b.detected = false, false
			f.deps.Entry = tt.entry

			// Interactive: the agent prompt must not appear when there is nothing to pick.
			out, err := f.run(t, "", Options{URL: testURL, APIKey: testKey})

			require.NoError(t, err)
			assert.Contains(t, out, tt.want)
			assert.NotContains(t, out, "Press Enter for all")
			assert.Empty(t, f.a.added)
			assert.Empty(t, f.b.added)
		})
	}
}

func TestRun_OneAgentFailsOthersContinue(t *testing.T) {
	tests := []struct {
		name         string
		aErr, bErr   error
		wantErr      string
		wantOutLines []string
	}{
		{
			name:         "first fails",
			aErr:         errors.New("boom"),
			wantErr:      "setup finished with errors for: Fake A",
			wantOutLines: []string{"✗ Fake A: boom", "✓ Fake B: added."},
		},
		{
			name:         "both fail",
			aErr:         errors.New("boom"),
			bErr:         errors.New("bang"),
			wantErr:      "setup finished with errors for: Fake A, Fake B",
			wantOutLines: []string{"✗ Fake A: boom", "✗ Fake B: bang"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.a.err, f.b.err = tt.aErr, tt.bErr

			out, err := f.run(t, "", yes())

			require.EqualError(t, err, tt.wantErr)
			for _, line := range tt.wantOutLines {
				assert.Contains(t, out, line)
			}
			assert.Len(t, f.a.added, 1)
			assert.Len(t, f.b.added, 1)
			// The settings are saved before the agents are touched.
			assert.Equal(t, testURL, f.saved(t).URL)
		})
	}
}

func TestRun_ReportsRestartHintAndBackup(t *testing.T) {
	f := newFixture(t)
	f.a.result = agents.Result{Backup: "/home/me/a.json.bak-1", Restart: "Quit and reopen Fake A."}
	f.b.result = agents.Result{Restart: "Restart Fake B."}

	out, err := f.run(t, "", yes())

	require.NoError(t, err)
	assert.Contains(t, out, "✓ Fake A: added. Quit and reopen Fake A. (backup: /home/me/a.json.bak-1)\n")
	assert.Contains(t, out, "✓ Fake B: added. Restart Fake B.\n")
}

func TestRun_CorruptSettingsFileIsAnError(t *testing.T) {
	f := newFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(f.deps.ConfigPath), 0o700))
	require.NoError(t, os.WriteFile(f.deps.ConfigPath, []byte("{not json"), 0o600))

	_, err := f.run(t, "", yes())

	require.ErrorContains(t, err, "parsing "+f.deps.ConfigPath)
	assert.Empty(t, f.verify.calls)
	assert.Empty(t, f.a.added)
}

func TestRun_EndOfInputAborts(t *testing.T) {
	const wantErr = "input ended before setup finished; " +
		"pass -yes to accept the defaults, and -agents to choose which agents to change"
	tests := []struct {
		name  string
		saved config.Config
		input string
	}{
		{"no input at all", withKey, ""},
		{"input ends at the way to sign in", withKey, "\n"},
		{"input ends at the key", withKey, "\n\n"},
		{"input ends at the username", withLogin, "\n\n"},
		{"input ends at the password", withLogin, "\n\n\n"},
		{"input ends at the agent prompt", withKey, "\n\n\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.seed(t, tt.saved)

			_, err := f.run(t, tt.input, Options{})

			require.EqualError(t, err, wantErr)
			assert.Empty(t, f.a.added)
			assert.Empty(t, f.b.added)
		})
	}
}

func TestRun_LastLineWithoutNewlineIsAnAnswer(t *testing.T) {
	f := newFixture(t)

	out, err := f.run(t, "https://planka.example.com\n1\nsecret-key\n2", Options{})

	require.NoError(t, err)
	assert.Equal(t, withKey, f.saved(t))
	assert.Empty(t, f.a.added)
	assert.Equal(t, []agents.Entry{testEntry}, f.b.added)
	assert.Contains(t, out, "✓ Fake B: added.")
}

func TestRun_WarnsAboutANonDefaultXDGConfigHome(t *testing.T) {
	const home = "/home/me"
	note := "Note: settings are under XDG_CONFIG_HOME (/data/xdg). Apps started outside your shell, " +
		"such as Claude Desktop or Cursor, may not see that variable and will look in " +
		filepath.Join(home, ".config", "planka-mcp", "config.json") + " instead. " +
		"If one says Planka is not configured, unset XDG_CONFIG_HOME and run setup again.\n"
	nonDefault := map[string]string{"HOME": home, "XDG_CONFIG_HOME": "/data/xdg"}
	tests := []struct {
		name  string
		goos  string
		env   map[string]string
		warns bool
	}{
		{"non-default XDG_CONFIG_HOME", "linux", nonDefault, true},
		{"XDG_CONFIG_HOME unset", "linux", map[string]string{"HOME": home}, false},
		{"XDG_CONFIG_HOME is the default", "linux", map[string]string{"HOME": home, "XDG_CONFIG_HOME": home + "/.config"}, false},
		{"XDG_CONFIG_HOME is the default with a trailing slash", "linux", map[string]string{"HOME": home, "XDG_CONFIG_HOME": home + "/.config/"}, false},
		{"macOS does not use it", "darwin", nonDefault, false},
		{"Windows does not use it", "windows", nonDefault, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setGOOS(t, tt.goos)
			f := newFixture(t)
			f.deps.Getenv = func(key string) string { return tt.env[key] }

			out, err := f.run(t, "", yes())

			require.NoError(t, err)
			if tt.warns {
				assert.Contains(t, out, "Saved settings to "+f.deps.ConfigPath+".\n"+note)
			} else {
				assert.NotContains(t, out, "Note: settings are under")
			}
		})
	}

	t.Run("no Getenv", func(t *testing.T) {
		setGOOS(t, "linux")
		f := newFixture(t)

		out, err := f.run(t, "", yes())

		require.NoError(t, err)
		assert.NotContains(t, out, "Note: settings are under")
	})
}

// setGOOS makes setup act as on the operating system system for the rest of
// the test.
func setGOOS(t *testing.T, system string) {
	t.Helper()
	old := goos
	goos = system
	t.Cleanup(func() { goos = old })
}

func TestRun_UnknownAgentIDFailsBeforeConnecting(t *testing.T) {
	for name, opts := range map[string]Options{
		"yes":         {Agents: []string{"bogus"}, Yes: true, URL: testURL, APIKey: testKey},
		"interactive": {Agents: []string{"fake-a", "bogus"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			out, err := f.run(t, "", opts)

			require.EqualError(t, err, `unknown agent "bogus"; known: fake-a, fake-b`)
			assert.Empty(t, out, "nothing is asked")
			assert.Empty(t, f.verify.calls)
			f.requireNothingSaved(t)
		})
	}
}

func TestWithoutSecrets(t *testing.T) {
	c := config.Config{APIKey: "key-0123456789", Password: "pass-word"}
	tests := map[string]struct{ in, want string }{
		"no secret":                     {"connection refused", "connection refused"},
		"the key":                       {"echo: key-0123456789!", "echo: ***!"},
		"the password, twice":           {"pass-word pass-word", "*** ***"},
		"the start of the key, cut off": {"Planka API 404: echo key-012", "Planka API 404: echo ***"},
		"too short a start to tell":     {"Planka API 404: ke", "Planka API 404: ke"},
		"a start in the middle":         {"key-012 is a prefix", "key-012 is a prefix"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.EqualError(t, withoutSecrets(errors.New(tt.in), c), tt.want)
		})
	}

	err := errors.New("unchanged")
	assert.Same(t, err, withoutSecrets(err, c), "an error without secrets comes back as it is")
}
