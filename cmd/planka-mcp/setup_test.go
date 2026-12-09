package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// These runs all end before setup reads or writes anything: they never reach the settings file
// or the agents of the machine running the tests.

func TestRunSetupHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		var stdout, stderr strings.Builder

		code := runSetup(t.Context(), []string{arg}, strings.NewReader(""), &stdout, &stderr)

		assert.Equal(t, exitOK, code)
		assert.Empty(t, stderr.String())
		out := stdout.String()
		assert.True(t, strings.HasPrefix(out, setupUsage), out)
		for _, flag := range []string{"-url", "-api-key", "-username", "-agents", "-yes"} {
			assert.Contains(t, out, "\n  "+flag, flag)
		}
		assert.Contains(t, out, "claude-desktop, claude-code, codex, opencode, hermes, antigravity, gemini, cursor")
		assert.Contains(t, out, "The settings file is ")
	}
}

func TestRunSetupRejectsABadCommandLine(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"an unknown flag": {[]string{"-nope"}, "error: flag provided but not defined: -nope"},
		"an extra argument": {
			[]string{"-url", "https://planka.example.com", "s3cret"},
			"error: setup takes only flags (got 1 extra argument(s))",
		},
		"two ways to sign in": {
			[]string{"-api-key", "k", "-username", "ann"},
			"error: -api-key and -username are two ways to sign in: pass one of them",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr strings.Builder

			code := runSetup(t.Context(), tt.args, strings.NewReader(""), &stdout, &stderr)

			assert.Equal(t, exitUsage, code)
			assert.Empty(t, stdout.String())
			assert.True(t, strings.HasPrefix(stderr.String(), tt.want+"\n\n"+setupUsage), stderr.String())
			assert.NotContains(t, stderr.String(), "s3cret", "a misplaced secret is never shown")
		})
	}
}

func TestSplitList(t *testing.T) {
	tests := map[string][]string{
		"":                       nil,
		" , ,":                   nil,
		"none":                   {"none"},
		" claude-code , ,codex,": {"claude-code", "codex"},
	}
	for in, want := range tests {
		assert.Equal(t, want, splitList(in), "%q", in)
	}
}
