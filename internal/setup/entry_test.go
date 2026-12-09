package setup

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sierikov/planka-mcp/internal/agents"
	"github.com/sierikov/planka-mcp/internal/update"
)

func TestEntryFor_NPMRunsTheLatestRelease(t *testing.T) {
	exe := "/home/me/.npm/_npx/1/node_modules/@sierikov/planka-mcp-linux-x64/bin/planka-mcp"

	got := EntryFor(update.MethodNPM, exe)

	assert.Equal(t, agents.Entry{Command: "npx", Args: []string{"-y", "@sierikov/planka-mcp@latest"}}, got)
}

func TestEntryFor_GoAndUnknownUseExe(t *testing.T) {
	tests := []struct {
		name   string
		method update.Method
		exe    string
	}{
		{"go install", update.MethodGo, "/home/me/go/bin/planka-mcp"},
		{"unknown", update.MethodUnknown, "/usr/local/bin/planka-mcp"},
		{"windows download", update.MethodUnknown, `C:\Tools\planka-mcp.exe`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EntryFor(tt.method, tt.exe)

			assert.Equal(t, tt.exe, got.Command)
			assert.Empty(t, got.Args)
		})
	}
}
