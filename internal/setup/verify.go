package setup

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/sierikov/planka-mcp/internal/config"
	"github.com/sierikov/planka-mcp/internal/planka"
)

// maxErrorLen caps how much of a failed check's error is shown, in bytes,
// since a server or proxy may answer with a whole HTML page.
const maxErrorLen = 300

// errKeyRejected is Planka refusing the API key.
var errKeyRejected = errors.New("the API key was rejected by Planka (HTTP 401): check that you copied all of it, " +
	"and that no newer key has replaced it")

// settingsAdvice rewords the advice in the client's errors, which names the
// server's environment variables, for someone who typed the values into setup.
var settingsAdvice = strings.NewReplacer(
	": check PLANKA_USERNAME and PLANKA_PASSWORD", "",
	" (PLANKA_API_KEY)", "",
	"set PLANKA_URL to ", "use this URL: ",
	"check PLANKA_URL", "check the URL",
)

// VerifyWith signs in to Planka at c.URL the way the server does, with c's
// username and password or else its API key, and reads who that is (GET
// /api/users/me). A login is logged out again afterwards, so the check leaves
// no session behind. It is the Verify that setup uses outside tests. Its
// errors never contain the key or the password and are cut to maxErrorLen.
func VerifyWith(ctx context.Context, c config.Config) (Account, error) {
	auth := planka.WithStaticKey(c.APIKey)
	if c.Username != "" {
		auth = planka.WithLogin(c.Username, c.Password)
	}
	client := planka.NewClient(c.URL, auth)
	user, err := client.Me(ctx)
	// Ending the session is tidying up: the check has its answer either way.
	_ = client.Logout(ctx)
	if err != nil {
		return Account{}, shorten(withoutSecrets(explain(err, c), c))
	}
	return Account{Name: cmp.Or(user.Name, user.Username)}, nil
}

// explain words err, from signing in as c, for the person running setup.
func explain(err error, c config.Config) error {
	var apiErr *planka.APIError
	if c.Username == "" && errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		return errKeyRejected
	}
	if msg := settingsAdvice.Replace(err.Error()); msg != err.Error() {
		return errors.New(msg)
	}
	return err
}

// shorten cuts the message of err to maxErrorLen bytes plus "…", on a
// character boundary. A short error comes back unchanged. Mask the secrets
// first, so the cut cannot leave part of one behind.
func shorten(err error) error {
	msg := err.Error()
	if len(msg) <= maxErrorLen {
		return err
	}
	cut := maxErrorLen
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return errors.New(msg[:cut] + "…")
}
