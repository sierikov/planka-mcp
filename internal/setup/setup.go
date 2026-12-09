// Package setup is the flow behind "planka-mcp setup". It checks the Planka
// URL and the API key or the username and password, saves them to the
// settings file once, and adds this server to every AI agent found on the
// machine.
package setup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/sierikov/planka-mcp/internal/agents"
	"github.com/sierikov/planka-mcp/internal/config"
)

// maxAttempts is how many times an interactive run asks for the URL and the
// sign-in before it gives up on a connection that keeps failing.
const maxAttempts = 3

// goos is the operating system, which decides whether XDG_CONFIG_HOME moves
// the settings file. Tests change it.
var goos = runtime.GOOS

// noAgents is the -agents value, and the answer to the agent prompt, that
// skips adding the server to any agent.
const noAgents = "none"

// errInputEnded is the error when the input runs out before every question is
// answered. Running out is not the same as pressing Enter: only -yes takes the
// defaults without answers.
var errInputEnded = errors.New("input ended before setup finished; " +
	"pass -yes to accept the defaults, and -agents to choose which agents to change")

// Account is what Planka says about the user setup signed in as.
type Account struct {
	// Name is the user's name in Planka, or the username when that is empty.
	Name string
}

// Options are the command-line choices that decide which questions Run asks.
type Options struct {
	// URL comes from -url. "" means ask, or keep the saved value.
	URL string
	// APIKey comes from -api-key and Username from -username; either one
	// skips the question of how to sign in. The password is never a flag.
	APIKey, Username string
	// Agents is the value of -agents: agent IDs, or "none". Empty means ask.
	Agents []string
	// Yes is -yes: never prompt, take the flags, the saved settings and the
	// defaults.
	Yes bool
}

// Deps is everything Run reaches outside itself, so tests can fake it.
type Deps struct {
	// ConfigPath is the settings file to read and write.
	ConfigPath string
	// Agents are all the agents this server can be added to, detected or not.
	Agents []agents.Agent
	// Verify signs in to Planka with the URL and the API key or the username
	// and password of c. See [VerifyWith].
	Verify func(ctx context.Context, c config.Config) (Account, error)
	// Entry is the command every agent is told to run.
	Entry agents.Entry
	// ReadSecret reads the API key and the password without echoing them. Run
	// ends the prompt line itself once it returns. Nil reads a plain line from
	// the input instead.
	ReadSecret func() (string, error)
	// Getenv reads an environment variable. Run uses it to warn when
	// XDG_CONFIG_HOME moves the settings file away from where apps started
	// outside the shell will look. Nil skips that warning.
	Getenv func(string) string
}

// Run asks for what the flags in opts leave open, checks the connection, saves
// the settings and adds the server to the chosen agents. Prompts and results
// go to out and answers are read from in. The API key and the password are
// never written to out.
//
// Settings that are already saved are the defaults: pressing Enter at a prompt
// keeps them. A saved key or password is offered only for the URL it was saved
// with, so it is never sent to another address.
func Run(ctx context.Context, in io.Reader, out io.Writer, opts Options, deps Deps) error {
	s := &session{in: bufio.NewReader(in), out: out, opts: opts, deps: deps}

	// A typo in -agents is reported before anything is asked or checked.
	if err := s.checkAgentIDs(); err != nil {
		return err
	}
	saved, err := config.Load(deps.ConfigPath)
	if err != nil {
		return err
	}
	cfg, err := s.connect(ctx, saved)
	if err != nil {
		return err
	}
	// Setup does not ask for these, so it keeps what was written by hand. The
	// public URL is the address of the saved Planka, so it goes when that does.
	cfg.UnsplashKey = saved.UnsplashKey
	if sameURL(cfg.URL, saved.URL) {
		cfg.PublicURL = saved.PublicURL
	}

	if err := config.Save(deps.ConfigPath, cfg); err != nil {
		return err
	}
	s.printf("Saved settings to %s.\n", deps.ConfigPath)
	s.warnXDGConfigHome()

	chosen, err := s.chooseAgents()
	if err != nil {
		return err
	}
	return s.addAll(ctx, chosen)
}

// session is one run of setup: the reader the answers come from, the writer
// everything is printed to, and the choices that steer the flow.
type session struct {
	in   *bufio.Reader
	out  io.Writer
	opts Options
	deps Deps
}

// printf writes to the output. A failed write is ignored: there is nowhere
// left to report it, and setup's real work does not depend on it.
func (s *session) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(s.out, format, args...)
}

// readLine reads one line of input without the spaces around it.
func (s *session) readLine() (string, error) {
	line, err := s.readRawLine()
	return strings.TrimSpace(line), err
}

// readRawLine reads one line of input as it is, with its line ending. A last
// line with no line ending still counts as an answer; input that has already
// ended gives errInputEnded.
func (s *session) readRawLine() (string, error) {
	line, err := s.in.ReadString('\n')
	if errors.Is(err, io.EOF) && line == "" {
		return "", errInputEnded
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("reading your answer: %w", err)
	}
	return line, nil
}

// ask prints prompt and reads the answer.
func (s *session) ask(prompt string) (string, error) {
	s.printf("%s", prompt)
	return s.readLine()
}

// connect gets the URL and the sign-in, from flags, prompts or the saved
// settings, and checks them with Planka. An interactive run that fails asks
// again, up to maxAttempts times in all; a -yes run fails at once. On a retry,
// Enter keeps the URL, the way of signing in and the username just tried,
// which the prompts show, but never the key or password that just failed:
// Enter there keeps the saved one. The returned settings hold the URL and the
// sign-in only.
func (s *session) connect(ctx context.Context, saved config.Config) (config.Config, error) {
	// prev holds the defaults the prompts show: no secrets, and a username
	// only when the last sign-in used one.
	prev := config.Config{URL: normalizeURL(saved.URL), Username: saved.Username}
	for attempt := 1; ; attempt++ {
		cur, err := s.askSettings(saved, prev)
		if err != nil {
			return config.Config{}, err
		}
		acct, err := s.deps.Verify(ctx, cur)
		if err == nil {
			s.printf("Connected to %s as %s.\n", cur.URL, acct.Name)
			return cur, nil
		}
		err = withoutSecrets(err, cur)
		if s.opts.Yes {
			return config.Config{}, fmt.Errorf("could not connect: %w", err)
		}
		s.printf("Could not connect: %v\n", err)
		if attempt == maxAttempts {
			// The reason was printed just above.
			return config.Config{}, fmt.Errorf("could not connect after %d attempts", attempt)
		}
		// Whatever the flags said has been tried: ask from here on.
		s.opts.URL, s.opts.APIKey, s.opts.Username = "", "", ""
		prev = config.Config{URL: cur.URL, Username: cur.Username}
	}
}

// askSettings asks for the URL, then how to sign in and the key or the
// username and password. prev holds the defaults for the URL, the way of
// signing in and the username; the saved key or password is the default only
// when the URL, and for a password the username, is the saved one.
func (s *session) askSettings(saved, prev config.Config) (config.Config, error) {
	u, err := s.askURL(s.opts.URL, prev.URL)
	if err != nil {
		return config.Config{}, err
	}
	keep := config.Config{}
	if sameURL(u, saved.URL) {
		keep = saved
	}
	byPassword, err := s.askMethod(prev.Username != "")
	if err != nil {
		return config.Config{}, err
	}
	if !byPassword {
		key, err := s.askAPIKey(keep.APIKey)
		return config.Config{URL: u, APIKey: key}, err
	}
	username, err := s.askUsername(prev.Username)
	if err != nil {
		return config.Config{}, err
	}
	if username != keep.Username {
		keep.Password = ""
	}
	password, err := s.askPassword(keep.Password)
	return config.Config{URL: u, Username: username, Password: password}, err
}

// askURL returns the URL: the flag, else the answer to the prompt, else def.
// A -yes run never prompts.
func (s *session) askURL(flag, def string) (string, error) {
	v := flag
	if v == "" && !s.opts.Yes {
		prompt := "Planka URL: "
		if def != "" {
			prompt = "Planka URL [" + def + "]: "
		}
		var err error
		if v, err = s.ask(prompt); err != nil {
			return "", err
		}
	}
	v = normalizeURL(v)
	if v == "" {
		v = def
	}
	if v == "" {
		return "", errors.New("a Planka URL is required")
	}
	if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not an http(s) URL: use the address you open Planka at, such as https://planka.example.com", v)
	}
	return v, nil
}

// askMethod reports whether to sign in with a username and password rather
// than an API key: as a flag says, else as the prompt is answered. def is the
// answer Enter gives, and the one a -yes run takes.
func (s *session) askMethod(def bool) (bool, error) {
	switch {
	case s.opts.APIKey != "":
		return false, nil
	case s.opts.Username != "":
		return true, nil
	case s.opts.Yes:
		return def, nil
	}
	choice := "[1]"
	if def {
		choice = "[2]"
	}
	answer, err := s.ask("Sign in with 1) an API key or 2) your username and password? " + choice + ": ")
	if err != nil {
		return false, err
	}
	switch answer {
	case "":
		return def, nil
	case "1":
		return false, nil
	case "2":
		return true, nil
	default:
		return false, fmt.Errorf("unexpected answer %q: type 1 or 2", answer)
	}
}

// askAPIKey returns the API key: the flag, else the hidden answer to the
// prompt, else def. A -yes run never prompts. The key is never printed.
func (s *session) askAPIKey(def string) (string, error) {
	prompt := "API key (Planka admins create it: Administration → Users → the user → API Key)"
	v, err := s.askSecret(s.opts.APIKey, def, prompt, "the API key")
	if v = strings.TrimSpace(v); err == nil && v == "" {
		err = errors.New("an API key is required")
	}
	return v, err
}

// askUsername returns the username: the flag, else the answer to the prompt,
// else def. A -yes run never prompts.
func (s *session) askUsername(def string) (string, error) {
	v := s.opts.Username
	if v == "" && !s.opts.Yes {
		prompt := "Username or email: "
		if def != "" {
			prompt = "Username or email [" + def + "]: "
		}
		var err error
		if v, err = s.ask(prompt); err != nil {
			return "", err
		}
	}
	if v = strings.TrimSpace(v); v == "" {
		v = def
	}
	if v == "" {
		return "", errors.New("a username is required")
	}
	return v, nil
}

// askPassword returns the password: the hidden answer to the prompt, else
// def. No flag takes it, and a -yes run never prompts, so there it is def. It
// is never printed.
func (s *session) askPassword(def string) (string, error) {
	v, err := s.askSecret("", def, "Password", "the password")
	if err == nil && v == "" {
		if s.opts.Yes {
			return "", errors.New("a password is required: run setup without -yes to type it")
		}
		return "", errors.New("a password is required")
	}
	return v, err
}

// askSecret returns flag, else the hidden answer to prompt, else def. A -yes
// run never prompts. what names the answer in an error. An answer keeps its
// spaces, which a password may have; only the line ending is dropped.
func (s *session) askSecret(flag, def, prompt, what string) (string, error) {
	v := flag
	if v == "" && !s.opts.Yes {
		if def != "" {
			prompt += ", Enter keeps the saved one"
		}
		var err error
		if v, err = s.readHidden(prompt+": ", what); err != nil {
			return "", err
		}
	}
	if v = strings.TrimRight(v, "\r\n"); strings.TrimSpace(v) == "" {
		v = def
	}
	return v, nil
}

// readHidden prints prompt and reads the answer with ReadSecret when that is
// set, so the terminal does not echo it. what names the answer in an error.
func (s *session) readHidden(prompt, what string) (string, error) {
	s.printf("%s", prompt)
	if s.deps.ReadSecret == nil {
		// Not trimmed: a password may start or end with spaces.
		return s.readRawLine()
	}
	answer, err := s.deps.ReadSecret()
	// The Enter key was not echoed, so end the prompt line here.
	s.printf("\n")
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", what, err)
	}
	return answer, nil
}

// warnXDGConfigHome says so when XDG_CONFIG_HOME puts the settings file
// somewhere other than $HOME/.config. Apps started outside the user's shell,
// such as desktop apps, may not have that variable and would look in the
// default place instead. macOS and Windows keep the settings in a fixed
// folder, and without Getenv or a home directory there is nothing to compare.
func (s *session) warnXDGConfigHome() {
	if goos == "windows" || goos == "darwin" || s.deps.Getenv == nil {
		return
	}
	xdg, home := s.deps.Getenv("XDG_CONFIG_HOME"), s.deps.Getenv("HOME")
	if xdg == "" || home == "" {
		return
	}
	def := filepath.Join(home, ".config")
	if filepath.Clean(xdg) == def {
		return
	}
	s.printf("Note: settings are under XDG_CONFIG_HOME (%s). Apps started outside your shell, "+
		"such as Claude Desktop or Cursor, may not see that variable and will look in %s instead. "+
		"If one says Planka is not configured, unset XDG_CONFIG_HOME and run setup again.\n",
		xdg, config.PathIn(def))
}

// chooseAgents decides which agents to add the server to: the ones named by
// -agents; else, when none is found, nobody (with a hint for adding it by
// hand); else everything found for a -yes run; else the ones picked at the
// prompt.
func (s *session) chooseAgents() ([]agents.Agent, error) {
	var detected []agents.Agent
	for _, a := range s.deps.Agents {
		if a.Detect() {
			detected = append(detected, a)
		}
	}
	switch {
	case len(s.opts.Agents) > 0:
		return s.agentsByID(detected)
	case len(detected) == 0:
		s.printManualEntry()
		return nil, nil
	case s.opts.Yes:
		return detected, nil
	default:
		return s.pickAgents(detected)
	}
}

// checkAgentIDs fails on an -agents ID that names no agent this server knows.
// Whether the agent is installed is checked later, by agentsByID.
func (s *session) checkAgentIDs() error {
	if s.agentsNone() {
		return nil
	}
	for _, id := range s.opts.Agents {
		if _, ok := s.agentByID(id); !ok {
			return s.unknownAgent(id)
		}
	}
	return nil
}

// agentsNone reports whether -agents is "none".
func (s *session) agentsNone() bool {
	return len(s.opts.Agents) == 1 && s.opts.Agents[0] == noAgents
}

func (s *session) unknownAgent(id string) error {
	return fmt.Errorf("unknown agent %q; known: %s", id, strings.Join(s.agentIDs(), ", "))
}

// agentsByID resolves the -agents IDs. Every ID must name an agent that is
// installed, or nothing is chosen.
func (s *session) agentsByID(detected []agents.Agent) ([]agents.Agent, error) {
	if s.agentsNone() {
		return nil, nil
	}
	var chosen []agents.Agent
	for _, id := range s.opts.Agents {
		a, _ := s.agentByID(id) // checkAgentIDs has rejected unknown IDs
		if !slices.ContainsFunc(detected, func(d agents.Agent) bool { return d.ID() == id }) {
			return nil, fmt.Errorf("%s was not found on this machine", a.Name())
		}
		if !slices.ContainsFunc(chosen, func(c agents.Agent) bool { return c.ID() == id }) {
			chosen = append(chosen, a)
		}
	}
	return chosen, nil
}

func (s *session) agentByID(id string) (agents.Agent, bool) {
	i := slices.IndexFunc(s.deps.Agents, func(a agents.Agent) bool { return a.ID() == id })
	if i < 0 {
		return nil, false
	}
	return s.deps.Agents[i], true
}

func (s *session) agentIDs() []string {
	ids := make([]string, len(s.deps.Agents))
	for i, a := range s.deps.Agents {
		ids[i] = a.ID()
	}
	return ids
}

// pickAgents lists the detected agents and reads which of them to add the
// server to.
func (s *session) pickAgents(detected []agents.Agent) ([]agents.Agent, error) {
	for i, a := range detected {
		s.printf("  %d. %s\n", i+1, a.Name())
	}
	answer, err := s.ask(`Add ` + agents.ServerName + ` to all of these? Press Enter for all, or type numbers (e.g. 1,3), or "none": `)
	if err != nil {
		return nil, err
	}
	return parseChoice(answer, detected)
}

// parseChoice turns the answer to the agent prompt into agents: Enter picks
// all of them, "none" picks nobody, and numbers (split by commas or spaces)
// pick from the list, each at most once.
func parseChoice(answer string, detected []agents.Agent) ([]agents.Agent, error) {
	switch strings.ToLower(answer) {
	case "":
		return detected, nil
	case noAgents:
		return nil, nil
	}
	fields := strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(fields) == 0 {
		return nil, invalidChoice(answer, len(detected))
	}
	var chosen []agents.Agent
	picked := make([]bool, len(detected))
	for _, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 || n > len(detected) {
			return nil, invalidChoice(field, len(detected))
		}
		if !picked[n-1] {
			picked[n-1] = true
			chosen = append(chosen, detected[n-1])
		}
	}
	return chosen, nil
}

func invalidChoice(answer string, count int) error {
	return fmt.Errorf("invalid choice %q: type numbers from 1 to %d, or %q", answer, count, noAgents)
}

// printManualEntry tells the user how to add the server to an agent that
// setup does not know.
func (s *session) printManualEntry() {
	e := s.deps.Entry
	args := e.Args
	if args == nil {
		args = []string{} // encode as [], not null
	}
	encoded, _ := json.Marshal(args) // a slice of strings always encodes
	s.printf("No supported agents found. Add this server to your agent by hand: command %s, args %s.\n", e.Command, encoded)
}

// addAll adds the server to each chosen agent. A failure is printed and the
// rest still run; the returned error names the agents that failed.
func (s *session) addAll(ctx context.Context, chosen []agents.Agent) error {
	var failed []string
	for _, a := range chosen {
		res, err := a.Add(ctx, s.deps.Entry)
		if err != nil {
			s.printf("✗ %s: %v\n", a.Name(), err)
			failed = append(failed, a.Name())
			continue
		}
		s.printf("%s\n", addedLine(a.Name(), res))
	}
	if len(failed) > 0 {
		return fmt.Errorf("setup finished with errors for: %s", strings.Join(failed, ", "))
	}
	return nil
}

// addedLine reports a successful add: the agent, how to restart it and where
// the backup of its old configuration went.
func addedLine(name string, res agents.Result) string {
	line := "✓ " + name + ": added."
	if res.Restart != "" {
		line += " " + res.Restart
	}
	if res.Backup != "" {
		line += " (backup: " + res.Backup + ")"
	}
	return line
}

// normalizeURL trims spaces and trailing slashes.
func normalizeURL(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

// sameURL reports whether a and b name the same Planka, ignoring case and
// trailing slashes. An empty URL is the same as no other.
func sameURL(a, b string) bool {
	a, b = normalizeURL(a), normalizeURL(b)
	return a != "" && strings.EqualFold(a, b)
}

// minPartialSecret is the shortest start of a secret that withoutSecrets
// masks at the end of a message.
const minPartialSecret = 3

// withoutSecrets returns err with every occurrence of the API key and the
// password of c in its message masked, so a server or proxy that echoes the
// credentials back cannot put them on the screen. The Planka client cuts a
// long answer short, which may leave the start of a secret at the end of the
// message: that is masked too. An error that mentions neither comes back
// unchanged.
func withoutSecrets(err error, c config.Config) error {
	msg := err.Error()
	for _, secret := range []string{c.APIKey, c.Password} {
		if secret == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "***")
		for n := len(secret) - 1; n >= minPartialSecret; n-- {
			if rest, ok := strings.CutSuffix(msg, secret[:n]); ok {
				msg = rest + "***"
				break
			}
		}
	}
	if msg == err.Error() {
		return err
	}
	return errors.New(msg)
}
