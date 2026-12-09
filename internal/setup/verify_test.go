package setup

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/config"
	"github.com/sierikov/planka-mcp/internal/planka/plankatest"
)

func TestVerifyWith_APIKey(t *testing.T) {
	srv := plankatest.NewServer(t, map[string]any{
		"GET /api/users/me": plankatest.Fixture(t, "users_me"),
	})

	t.Run("accepted", func(t *testing.T) {
		got, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, APIKey: plankatest.APIKey})

		require.NoError(t, err)
		assert.Equal(t, Account{Name: "Admin"}, got)
		assert.Equal(t, plankatest.APIKey, srv.Last().APIKey)
	})
	t.Run("rejected", func(t *testing.T) {
		_, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, APIKey: "wrong-key"})

		require.EqualError(t, err, "the API key was rejected by Planka (HTTP 401): check that you copied all of it, "+
			"and that no newer key has replaced it")
	})
}

func TestVerifyWith_NameFallsBackToTheUsername(t *testing.T) {
	srv := plankatest.NewServer(t, map[string]any{
		"GET /api/users/me": map[string]any{"item": map[string]any{"id": "1", "name": "", "username": "ann"}},
	})

	got, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, APIKey: plankatest.APIKey})

	require.NoError(t, err)
	assert.Equal(t, Account{Name: "ann"}, got)
}

// A login is checked the way the server signs in, and the session the check
// opened is ended again.
func TestVerifyWith_LoginLogsOutAgain(t *testing.T) {
	srv := plankatest.NewServer(t, map[string]any{
		"GET /api/users/me": plankatest.Fixture(t, "users_me"),
	}, plankatest.WithLogin("ann", "s3cret pass"))

	got, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, Username: "ann", Password: "s3cret pass"})

	require.NoError(t, err)
	assert.Equal(t, Account{Name: "Admin"}, got)
	reqs := srv.Requests()
	calls := make([]string, 0, len(reqs))
	for _, r := range reqs {
		calls = append(calls, r.Method+" "+r.Path)
		assert.Empty(t, r.APIKey, "a login never sends X-Api-Key")
	}
	assert.Equal(t, []string{"POST /api/access-tokens", "GET /api/users/me", "DELETE /api/access-tokens/me"}, calls)
}

// The client's own explanations of a refused login come through, without the
// advice about the server's environment variables, which setup does not use.
func TestVerifyWith_LoginRefusals(t *testing.T) {
	forbidden := func(message string) plankatest.Reply {
		return plankatest.Reply{Status: http.StatusForbidden, Body: map[string]any{"code": "E_FORBIDDEN", "message": message}}
	}
	tests := map[string]struct {
		reply plankatest.Reply
		want  string
	}{
		"wrong credentials": {
			reply: plankatest.Reply{Status: http.StatusUnauthorized, Body: map[string]any{"code": "E_UNAUTHORIZED", "message": "Invalid credentials"}},
			want:  "Planka rejected the username or password",
		},
		"terms not accepted": {
			reply: forbidden("Terms acceptance required"),
			want:  "Planka wants this account to accept its terms first: log in once in the browser, then try again",
		},
		"two-factor account": {
			reply: forbidden("TOTP verification required"),
			want:  "this Planka account uses two-factor authentication, which password login cannot complete: ask a Planka admin for an API key",
		},
		"single sign-on account": {
			reply: forbidden("Use single sign-on"),
			want:  "this Planka account signs in with single sign-on, so it has no password: ask a Planka admin for an API key",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			srv := plankatest.NewServer(t, map[string]any{"POST /api/access-tokens": tt.reply})

			_, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, Username: "ann", Password: "s3cret"})

			require.EqualError(t, err, tt.want)
			assert.Len(t, srv.Requests(), 1, "nothing is asked after a refused login")
		})
	}
}

func TestVerifyWith_RedirectIsReportedAndNotFollowed(t *testing.T) {
	var targetRequests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { targetRequests.Add(1) }))
	t.Cleanup(target.Close)
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL+r.URL.Path)
		w.WriteHeader(http.StatusMovedPermanently)
	}))
	t.Cleanup(redirecting.Close)

	for name, c := range map[string]config.Config{
		"an API key": {URL: redirecting.URL, APIKey: "secret-key"},
		"a login":    {URL: redirecting.URL, Username: "ann", Password: "secret-pass"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := VerifyWith(t.Context(), c)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "so Planka is at another address: use this URL: "+target.URL)
			assert.NotContains(t, err.Error(), "PLANKA_URL")
			assert.Zero(t, targetRequests.Load(), "the target is never asked, so it never sees a secret")
		})
	}
}

func TestVerifyWith_ShortensLongErrorsWithoutLeakingSecrets(t *testing.T) {
	const key = "secret-key-0123456789"
	page := strings.Repeat("not found. ", 128)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		// Like a proxy that echoes the credentials back, with the key across the
		// client's 200-byte cut of a body: "Planka API 404: " is 16 bytes.
		_, _ = io.WriteString(w, page[:190]+key+page[190:])
	}))
	t.Cleanup(srv.Close)

	_, err := VerifyWith(t.Context(), config.Config{URL: srv.URL, APIKey: key})

	require.Error(t, err)
	msg := err.Error()
	assert.LessOrEqual(t, len(msg), maxErrorLen+len("…"))
	assert.True(t, strings.HasPrefix(msg, "Planka API 404: not found. "), msg)
	assert.True(t, utf8.ValidString(msg))
	assert.NotContains(t, msg, key[:10], "no part of the key survives the cut")
}

func TestShorten(t *testing.T) {
	short := assert.AnError
	assert.Equal(t, short, shorten(short), "a short error comes back as it is")

	long := strings.Repeat("é", maxErrorLen) // 2 bytes each, so the cut lands inside one
	got := shorten(&textError{long}).Error()

	assert.True(t, utf8.ValidString(got))
	assert.True(t, strings.HasSuffix(got, "…"))
	assert.LessOrEqual(t, len(got), maxErrorLen+len("…"))
}

type textError struct{ msg string }

func (e *textError) Error() string { return e.msg }

func TestVerifyWith_NothingListening(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()

	_, err := VerifyWith(t.Context(), config.Config{URL: addr, APIKey: "secret-key"})

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret-key")
}
