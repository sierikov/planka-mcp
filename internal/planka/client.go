// Package planka is a minimal client for the Planka v2 HTTP API.
//
// It only speaks HTTP: one method per endpoint, returning the API's own wire
// types. It knows nothing about MCP, formatting, or how results are used.
package planka

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// maxErrorBody is the most response-body bytes kept in an APIError, so a
// reverse proxy answering with a large HTML page cannot flood a tool result.
const maxErrorBody = 200

// ErrNoAPIKey is returned, before any request is made, when neither the
// context nor the client carries a Planka API key, and the client has no login.
var ErrNoAPIKey = errors.New("no Planka API key")

// APIError is a non-2xx answer from Planka.
type APIError struct {
	// Status is the HTTP status code.
	Status int
	// Body is the response body, truncated to 200 bytes.
	Body string
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("Planka API %d: %s", e.Status, e.Body)
}

// StatusCode returns the HTTP status code. It lets callers detect 401/403
// through an interface without importing this package.
func (e *APIError) StatusCode() int {
	return e.Status
}

// ctxKey is the type of the context key holding the per-request API key.
type ctxKey struct{}

// WithAPIKey returns a context that makes the client authenticate with key
// instead of its static key.
func WithAPIKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, ctxKey{}, key)
}

// uploadTimeout is the shortest time limit of a request that uploads a file.
const uploadTimeout = 5 * time.Minute

// errRemoteRedirect stands for a redirect in front of remote callers, who
// must not learn where Planka redirects to; the server's log has it.
var errRemoteRedirect = errors.New("got a redirect from Planka: the server's PLANKA_URL needs fixing, so ask its admin")

// TransportError is a request that got no answer from Planka, for a client
// that serves remote callers. Its text says what kind of failure it was but
// not Planka's address; Unwrap gives the full error, which is logged.
type TransportError struct {
	// Kind says what went wrong, such as "the connection was refused".
	Kind string
	err  error
}

// Error implements error.
func (e *TransportError) Error() string {
	return "Planka did not answer (" + e.Kind + "); try again later, or tell the server's admin if it goes on"
}

// Unwrap returns the full error.
func (e *TransportError) Unwrap() error { return e.err }

// transportKind words what made a request fail, without the address.
func transportKind(err error) string {
	var (
		dns     *net.DNSError
		netErr  net.Error
		certErr *tls.CertificateVerificationError
	)
	switch {
	case errors.Is(err, context.Canceled):
		return "the request was cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "it timed out"
	case errors.As(err, &dns):
		return "its host name could not be resolved"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "the connection was refused"
	case errors.As(err, &certErr):
		return "its TLS certificate was not accepted"
	}
	return "the connection failed"
}

// Client is an HTTP client for the Planka API.
type Client struct {
	baseURL      string
	staticKey    string
	session      *session // set by WithLogin
	httpClient   *http.Client
	uploadClient *http.Client // httpClient with a time limit of at least uploadTimeout
	remote       bool         // set by WithRemoteCallers
}

// Option configures a Client.
type Option func(*Client)

// WithStaticKey sets the API key used when the request context carries none
// (the stdio transport, where one key serves every call).
func WithStaticKey(key string) Option {
	return func(c *Client) { c.staticKey = key }
}

// WithRemoteCallers marks a client that serves callers on other machines
// (HTTP mode). They must not learn where Planka runs, so an error that would
// show its address, a connection failure or a redirect, is logged in full and
// reaches the caller without it.
func WithRemoteCallers() Option {
	return func(c *Client) { c.remote = true }
}

// WithHTTPClient replaces the default HTTP client (15 second timeout). The
// client uses a copy of h that never follows redirects, and another copy with a
// time limit of at least five minutes for uploads; h itself is left as it is.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.httpClient = h }
}

// NewClient creates a client for the Planka instance at baseURL.
func NewClient(baseURL string, opts ...Option) *Client {
	c := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	// Following a redirect would turn a POST, PATCH or DELETE into a GET that
	// looks like success, and would send X-Api-Key to whatever host the
	// redirect names. do reports a redirect as an error instead.
	h := *c.httpClient
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.httpClient = &h
	// An upload may take minutes on a slow link, and Planka makes thumbnails
	// of images before it answers.
	u := h
	if u.Timeout > 0 && u.Timeout < uploadTimeout {
		u.Timeout = uploadTimeout
	}
	c.uploadClient = &u
	return c
}

// pathParam escapes a caller-supplied ID for safe use in URL paths.
// Prevents path traversal (e.g. "../../admin") by percent-encoding slashes.
func pathParam(id string) string {
	return url.PathEscape(id)
}

// credential is how one request authenticates: an API key in X-Api-Key, or a
// login session token in "Authorization: Bearer".
type credential struct {
	header, value string
	session       bool
}

// credential picks the context key, then the static key, then the login session
// (logging in if needed).
func (c *Client) credential(ctx context.Context) (credential, error) {
	if key, ok := ctx.Value(ctxKey{}).(string); ok && key != "" {
		return credential{header: "X-Api-Key", value: key}, nil
	}
	if c.staticKey != "" {
		return credential{header: "X-Api-Key", value: c.staticKey}, nil
	}
	if c.session != nil {
		token, err := c.sessionToken(ctx)
		if err != nil {
			return credential{}, err
		}
		return credential{header: "Authorization", value: "Bearer " + token, session: true}, nil
	}
	return credential{}, ErrNoAPIKey
}

// truncate cuts s to at most maxErrorBody bytes without splitting a rune.
func truncate(s string) string {
	if len(s) <= maxErrorBody {
		return s
	}
	cut := maxErrorBody
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// rawBody is a request body sent as it is, such as a multipart form. The bytes
// stay in memory, so do can send them again after a re-login. An upload gets
// the longer time limit of uploadClient.
type rawBody struct {
	contentType string
	data        []byte
	upload      bool
}

// newRequest builds an authenticated request. A body is sent as JSON, unless
// it is a rawBody.
func (c *Client) newRequest(ctx context.Context, cred credential, method, path string, query url.Values, body any) (*http.Request, error) {
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}

	reqBody := io.Reader(http.NoBody)
	var contentType string
	switch b := body.(type) {
	case nil:
	case rawBody:
		reqBody, contentType = bytes.NewReader(b.data), b.contentType
	default:
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encoding request: %w", err)
		}
		reqBody, contentType = bytes.NewReader(encoded), "application/json"
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), reqBody)
	if err != nil {
		return nil, err
	}
	if cred.header != "" {
		req.Header.Set(cred.header, cred.value)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}

// do sends a request with an optional JSON body and decodes a JSON response
// into out when out is non-nil. Any 2xx status is success; a 3xx is an error
// that names the redirect target, and anything else is an *APIError. It fails
// with ErrNoAPIKey, before any request, when there is no key and no login.
//
// With a login, a 401 means the session expired or was revoked: do logs in again
// and repeats the request once. Planka did not apply a request it answered 401,
// so repeating a write is safe.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	return c.authorized(ctx, func(cred credential) error {
		return c.send(ctx, cred, method, path, query, body, out)
	})
}

// authorized runs one request with the request's credential, as do describes:
// a 401 to a login session logs in again and runs it once more. request must
// return Planka's *APIError unwrapped.
func (c *Client) authorized(ctx context.Context, request func(credential) error) error {
	cred, err := c.credential(ctx)
	if err != nil {
		return err
	}
	err = request(cred)
	if apiErr, ok := err.(*APIError); cred.session && ok && apiErr.Status == http.StatusUnauthorized { //nolint:errorlint // request returns *APIError unwrapped
		c.dropSession(strings.TrimPrefix(cred.value, "Bearer "))
		if cred, err = c.credential(ctx); err != nil {
			return err
		}
		err = request(cred)
		if apiErr, ok := err.(*APIError); ok && apiErr.Status == http.StatusUnauthorized { //nolint:errorlint // request returns *APIError unwrapped
			return errSessionRejected
		}
	}
	return err
}

// send makes one request with cred and handles its answer as do describes.
func (c *Client) send(ctx context.Context, cred credential, method, path string, query url.Values, body, out any) error {
	req, err := c.newRequest(ctx, cred, method, path, query, body)
	if err != nil {
		return err
	}
	h := c.httpClient
	if b, ok := body.(rawBody); ok && b.upload {
		h = c.uploadClient
	}
	a, err := c.exchange(h, req, 0)
	if err != nil {
		return err
	}
	if !a.ok() {
		return &APIError{Status: a.status, Body: truncate(string(a.body))}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(a.body, out); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	return nil
}

// answer is what Planka answered a request with.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// ok says the status is a success.
func (a *answer) ok() bool {
	return a.status >= http.StatusOK && a.status < http.StatusMultipleChoices
}

// exchange sends req through h and reads the answer, whatever its status. A
// redirect is an error: following it would send the credentials to wherever it
// points. With limit > 0, a successful answer longer than limit bytes is a
// *FileTooLargeError, told from Content-Length without reading it when Planka
// sends one.
func (c *Client) exchange(h *http.Client, req *http.Request, limit int64) (*answer, error) {
	resp, err := h.Do(req)
	if err != nil {
		return nil, c.unreachable(fmt.Errorf("request failed: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		return nil, c.redirected(req, resp)
	}
	a := &answer{status: resp.StatusCode, header: resp.Header}
	r := io.Reader(resp.Body)
	if limit > 0 {
		if a.ok() && resp.ContentLength > limit {
			return nil, &FileTooLargeError{Limit: limit}
		}
		r = io.LimitReader(resp.Body, limit+1)
	}
	if a.body, err = io.ReadAll(r); err != nil {
		return nil, c.unreachable(fmt.Errorf("reading response: %w", err))
	}
	if limit > 0 && a.ok() && int64(len(a.body)) > limit {
		return nil, &FileTooLargeError{Limit: limit}
	}
	return a, nil
}

// redirected is the error for a 3xx answer, which the client never follows:
// the redirect explained for a local caller, and without Planka's address for
// remote ones.
func (c *Client) redirected(req *http.Request, resp *http.Response) error {
	err := redirectError(req, resp)
	if c.remote {
		slog.Default().Warn("Planka answered with a redirect", "error", err)
		return errRemoteRedirect
	}
	return err
}

// unreachable is err, a request that got no answer: as it is for a local
// caller, who configured the address, and as a TransportError for remote ones.
func (c *Client) unreachable(err error) error {
	if !c.remote {
		return err
	}
	slog.Default().Warn("Planka request failed", "error", err)
	return &TransportError{Kind: transportKind(err), err: err}
}

// redirectError explains a 3xx answer, which the client never follows. When
// the target is the same API path on another base URL (http to https, another
// host, a path prefix), it names that base as the PLANKA_URL to use.
func redirectError(req *http.Request, resp *http.Response) error {
	loc, err := resp.Location()
	if err != nil {
		return fmt.Errorf("got a redirect (HTTP %d) without a target from Planka: check PLANKA_URL", resp.StatusCode)
	}
	target := loc.String()
	base := "that address"
	if prefix, ok := strings.CutSuffix(loc.Path, req.URL.Path); ok && loc.RawQuery == req.URL.RawQuery {
		b := *loc
		b.Path, b.RawPath, b.RawQuery, b.Fragment = prefix, "", "", ""
		base = b.String()
	}
	return fmt.Errorf("got redirected to %s (HTTP %d), so Planka is at another address: set PLANKA_URL to %s", target, resp.StatusCode, base)
}
