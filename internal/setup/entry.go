package setup

import (
	"github.com/sierikov/planka-mcp/internal/agents"
	"github.com/sierikov/planka-mcp/internal/update"
)

// npmPackage is the npm package that carries this server.
const npmPackage = "@sierikov/planka-mcp"

// EntryFor returns the command agents should run to start this server, for
// the binary at exe that was installed with m.
//
// An npm install gets the npx command the README gives, with @latest, so the
// agent picks up each release when it starts the server; that is also what
// the update notice asks npm users to run. Anything else (go install, a
// downloaded binary, a build of the repository) runs exe itself.
func EntryFor(m update.Method, exe string) agents.Entry {
	if m == update.MethodNPM {
		return agents.Entry{Command: "npx", Args: []string{"-y", npmPackage + "@latest"}}
	}
	return agents.Entry{Command: exe}
}
