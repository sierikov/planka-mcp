package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"github.com/sierikov/planka-mcp/internal/agents"
	"github.com/sierikov/planka-mcp/internal/config"
	"github.com/sierikov/planka-mcp/internal/setup"
	"github.com/sierikov/planka-mcp/internal/update"
)

// Exit codes of the setup command.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
	// exitInterrupted is the shell's code for a process stopped by Ctrl-C
	// (128 + SIGINT).
	exitInterrupted = 130
)

// setupUsage introduces the flags of the setup command.
const setupUsage = `usage: planka-mcp setup [flags]

Signs in to Planka with an API key or a username and password, saves the URL
and the sign-in to the settings file, and adds this server to the AI agents
found on this machine. It asks for whatever the flags leave out. No flag takes
the password: a flag shows in the process list.

flags:
`

// savedSettings reads the settings file that planka-mcp setup saves. A missing file is no
// settings, and so is a settings location that cannot be worked out (no home directory): the
// environment can still configure the server.
func savedSettings() (config.Config, error) {
	path, err := config.Path()
	if err != nil {
		return config.Config{}, nil
	}
	return config.Load(path)
}

// runSetup runs the setup command and returns its exit code. Prompts and results go to stdout,
// errors to stderr.
func runSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newSetupFlagSet()
	opts, err := parseSetupFlags(flags, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		printSetupUsage(stdout, flags)
		return exitOK
	case err != nil:
		_, _ = fmt.Fprintf(stderr, "error: %v\n\n", err)
		printSetupUsage(stderr, flags)
		return exitUsage
	}

	deps, err := setupDeps(stdin, stderr)
	if err == nil {
		err = setup.Run(ctx, stdin, stdout, opts, deps)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return exitError
	}
	if checker, ok := newChecker(buildVersion(), os.Getenv); ok {
		reportUpdate(ctx, stdout, checker)
	}
	return exitOK
}

// newSetupFlagSet returns the flag set of the setup command. It prints nothing itself: runSetup
// reports parse errors and the usage.
func newSetupFlagSet() *flag.FlagSet {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	return flags
}

// printSetupUsage prints the usage of the setup command, with the flags that parseSetupFlags
// defined on flags, and where the settings file is.
func printSetupUsage(w io.Writer, flags *flag.FlagSet) {
	_, _ = fmt.Fprint(w, setupUsage)
	flags.SetOutput(w)
	flags.PrintDefaults()
	if path, err := config.Path(); err == nil {
		_, _ = fmt.Fprintf(w, "\nThe settings file is %s.\n", path)
	}
}

// parseSetupFlags defines the flags of the setup command on flags and parses args into the
// options for setup.Run.
func parseSetupFlags(flags *flag.FlagSet, args []string) (setup.Options, error) {
	var (
		opts     setup.Options
		agentIDs string
	)
	flags.StringVar(&opts.URL, "url", "", "Planka `URL`, the address you open Planka at")
	flags.StringVar(&opts.APIKey, "api-key", "",
		"sign in with this API `key`; other programs on this machine can see it in the process list, so the prompt is safer")
	flags.StringVar(&opts.Username, "username", "",
		"sign in with this `username` (or email) and a password, which setup asks for")
	flags.StringVar(&agentIDs, "agents", "",
		"agents to add this server to, as a comma-separated `list` of IDs ("+strings.Join(agentIDList(), ", ")+"), or none")
	flags.BoolVar(&opts.Yes, "yes", false, "never ask: use the flags, the saved settings and the defaults")

	if err := flags.Parse(args); err != nil {
		return setup.Options{}, err
	}
	if flags.NArg() > 0 {
		// The value is never shown: a misplaced key or password may be among them.
		return setup.Options{}, fmt.Errorf("setup takes only flags (got %d extra argument(s))", flags.NArg())
	}
	if opts.APIKey != "" && opts.Username != "" {
		return setup.Options{}, errors.New("-api-key and -username are two ways to sign in: pass one of them")
	}
	opts.Agents = splitList(agentIDs)
	return opts, nil
}

// agentIDList lists the IDs of the agents setup knows, for the help text.
func agentIDList() []string {
	all := agents.All(agents.Env{Getenv: func(string) string { return "" }})
	ids := make([]string, len(all))
	for i, a := range all {
		ids[i] = a.ID()
	}
	return ids
}

// splitList splits a comma-separated list into its trimmed, non-empty parts. It returns nil when
// there are none.
func splitList(s string) []string {
	var out []string
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// setupDeps wires the setup flow to this machine: the real settings file, the real agents, Planka,
// the command that agents will run, and the process environment. stderr receives the line break
// when Ctrl-C stops a hidden prompt.
func setupDeps(stdin io.Reader, stderr io.Writer) (setup.Deps, error) {
	cfgPath, err := config.Path()
	if err != nil {
		return setup.Deps{}, fmt.Errorf("finding the settings location: %w", err)
	}
	env, err := agents.DefaultEnv()
	if err != nil {
		return setup.Deps{}, err
	}
	exe, method, err := detectInstall()
	if err != nil {
		return setup.Deps{}, fmt.Errorf("locating this program: %w", err)
	}
	return setup.Deps{
		ConfigPath: cfgPath,
		Agents:     agents.All(env),
		Verify:     setup.VerifyWith,
		Entry:      setup.EntryFor(method, exe),
		ReadSecret: secretReader(stdin, stderr),
		Getenv:     os.Getenv,
	}, nil
}

// secretReader returns the function that reads the API key and the password without echoing
// them, or nil when stdin is not a terminal. A pipe or a file has nothing to hide, and setup reads
// them as plain lines from the same buffered reader as its other answers; reading around that
// buffer would lose input.
//
// The terminal does not echo while a secret is read. Ctrl-C at that prompt would leave it so, so
// the reader catches the interrupt itself: it restores the terminal, ends the prompt line on
// stderr and exits with exitInterrupted.
func secretReader(stdin io.Reader, stderr io.Writer) func() (string, error) {
	f, ok := stdin.(*os.File)
	if !ok {
		return nil
	}
	fd := int(f.Fd())
	if !term.IsTerminal(fd) {
		return nil
	}
	return func() (string, error) {
		state, err := term.GetState(fd)
		if err != nil {
			return "", err
		}
		interrupts := make(chan os.Signal, 1)
		signal.Notify(interrupts, os.Interrupt)
		done := make(chan struct{})
		go func() {
			select {
			case <-interrupts:
				_ = term.Restore(fd, state)
				_, _ = fmt.Fprintln(stderr)
				os.Exit(exitInterrupted)
			case <-done:
			}
		}()
		secret, err := term.ReadPassword(fd)
		signal.Stop(interrupts)
		close(done)
		return string(secret), err
	}
}

// detectInstall locates the running binary, with symlinks resolved, and works out how it was
// installed. It fails when the executable cannot be located.
func detectInstall() (string, update.Method, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", "", err
	}
	home, _ := os.UserHomeDir() // without a home directory, GOBIN or GOPATH may still say
	return exe, update.DetectMethod(exe, update.GoBin(os.Getenv, home)), nil
}
