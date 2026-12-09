# Developing planka-mcp

How to build, test and release planka-mcp. To install and use it, see the [README](README.md).

## Requirements

Go 1.26 (go.mod pins the patch release with its `toolchain` line), [golangci-lint](https://golangci-lint.run) at the version `.github/workflows/go.yml` pins (CI runs that one, and Renovate moves it), `goimports` (for `make fmt`), `jq` and `zip` (for `make dist`), Node.js with npm (for `make npm-test`), and Docker (for the image and the end-to-end tests).

## Layout

```text
cmd/planka-mcp        entry point, config, stdio and HTTP transports, the setup command
internal/planka       Planka HTTP client and wire types
internal/service      name and card resolution, search, write rules
internal/tools        MCP tool definitions, compact output, error text
internal/setup        the planka-mcp setup flow: prompts, sign-in check, choice of agents
internal/agents       adds the server to each AI agent's MCP configuration, with a backup
internal/config       the settings file setup saves (planka-mcp/config.json)
internal/atomicfile   atomic file replacement, through symlinks
e2e                   end-to-end tests against a real Planka (build tag e2e)
```

The layers are enforced with `depguard` in `.golangci.yml`: `internal/planka` and `internal/service` do not import the MCP SDK, and `internal/tools` does not import `internal/planka` outside tests. `internal/setup` signs in through `internal/planka` and imports neither the services, the tools nor the MCP SDK; `internal/agents`, `internal/config`, `internal/atomicfile` and `internal/update` import none of those layers.

The tests of `internal/agents` and `internal/setup` work in temp directories with fake agents and a fake environment, so they never read or change the agent configurations, or the settings file, of the machine they run on.

## Make targets

| Command | What it does |
|---|---|
| `make build` | Build `./planka-mcp` (`make build VERSION=1.2.3` sets the version) |
| `make test` | Run the unit and wiring tests |
| `make lint`, `make fmt`, `make vet` | Linters and formatting |
| `make check` | `fmt`, `vet`, `lint` and `test`: run this before sending a change |
| `make mocks` | Regenerate the mockery mocks (`go tool mockery`) |
| `make toolsnaps` | Rewrite the tool snapshots after a deliberate change to a tool |
| `make planka-up` / `make planka-down` | Start / remove (with volumes) a local Planka v2 at http://localhost:3333 (`PLANKA_VERSION`, `PLANKA_PORT` and `COMPOSE_PROJECT` pick another) |
| `make e2e` | Run the end-to-end tests against that Planka |
| `make fixtures` | Re-capture the recorded Planka responses (see below) |
| `make mcpb` | Build `planka-mcp.mcpb` for the current platform |
| `make dist` | Build every release file into `dist/`, as the release workflow does (`make dist VERSION=0.1.0`) |
| `make npm` | Assemble the npm packages from `dist/` into `dist/npm/` (`make dist npm VERSION=0.1.0`) |
| `make npm-test` | Build a test release, pack the npm packages, install them and run the server through `npx`: version, a clean stdout, exit codes, and the errors on a missing or unsupported platform |
| `make docker` | Build the image as `planka-mcp:dev` |
| `make clean` | Remove build outputs |

## End-to-end tests

`make planka-up` starts Planka 2.2.1 and Postgres from `deploy/compose.yml` (throwaway credentials, localhost only). `make e2e` builds the real binary, bootstraps an API key through Planka's default admin and runs it against that Planka:

- both flows from the top of the [README](README.md): filling in a card found by its words (description, a new label, a due date with a time, "me" as assignee, a running stopwatch, a checklist with a task and a linked card), and moving a card through the lists with a comment;
- creating a card with labels, a due date and an assignee, then ticking and deleting its tasks, editing and deleting its comments, paging the rest, and clearing the due date;
- moving a card to another board, and two lists with the same name (the ambiguity error and the retry by ID);
- archiving (searches see the card only with `include_archived`), then deleting for good;
- custom fields from a board's group and from a project's base group, read back by name;
- several cards with their own groups made from one base group: each card sees only its own, and a field name that is still ambiguous gives each field an id to retry with;
- the custom field group tools: a project group with fields, a card's group made from it (a value set there, and a change to the project group's fields reaching the card), a board group renamed and its fields moved and deleted, and a project group in use deleted only with `with_values`;
- `read_attachment` on a text file, a PDF (passed on as it is), an image and a link, with an API key, a password login and over HTTP;
- a label name the board lacks is refused unless `create_labels` is set;
- a task that links a card cannot be ticked or renamed, and shows the linked card's current title;
- two users with different keys over HTTP;
- `planka-mcp setup` with a username and password typed in, then the server started without any `PLANKA_*` variable, reading what setup saved; with an API key given as flags; and with an account that has not accepted Planka's terms, or a wrong password. Each run gets a home directory of its own and `-agents none`, so it never touches the settings or the agents of the machine.

CI runs them against Planka 2.1.1 and 2.2.1. To run them locally against another version, start it as its own stack next to the default one, then point `make e2e` at its port:

```bash
make planka-up PLANKA_VERSION=2.1.1 PLANKA_PORT=3334 COMPOSE_PROJECT=planka-mcp-2-1
make e2e PLANKA_PORT=3334
```

The server under test runs in a fixed time zone that is not UTC, and the tests check due dates against what Planka itself stored. Without a reachable Planka the tests skip, unless `CI=true`, where they fail. To point them at another instance, set `PLANKA_E2E_URL` and `PLANKA_E2E_API_KEY` (an admin's key; without it they bootstrap one). They never read `PLANKA_URL` or `PLANKA_API_KEY`, so a shell set up for your real Planka cannot send them there.

The tests never reach Unsplash, and the server under test gets no `UNSPLASH_ACCESS_KEY`. `E2E_UNSPLASH=1 make e2e` adds one test that sets a real Unsplash photo from its image link as a background; it downloads about 0.7 MB from Unsplash. With `UNSPLASH_ACCESS_KEY` set as well, a second test gives that key to the server under test, sets a photo from a photo page link, then lists photos with `search_backgrounds` and sets the first one: two more photos, and five of the key's hourly requests.

## The background panel

`search_backgrounds` names an MCP Apps page, `internal/tools/backgroundpanel.html`, which the server serves as the resource `ui://planka-mcp/backgrounds.html`. It is one self-contained file: inline script and style, no other files. Its resource allows images from `images.unsplash.com` and nothing else from outside. The page talks to the app over `postMessage` (JSON-RPC, MCP Apps protocol 2026-01-26), reads the tool result's JSON, and sends a pick to the chat with `ui/message`. Everything in a result is untrusted: text is set with `textContent` only, an image is shown only from `https://images.unsplash.com/photo-…`, and only `unsplash.com` links are opened, through `ui/open-link`.

The Go tests check the resource and that the page knows every gradient in `service.BackgroundGradients`; its colours are copied from Planka 2.2.1's stylesheet. To try the page itself, serve a page from localhost that loads it in an `<iframe srcdoc>`, answers `ui/initialize`, and then sends `ui/notifications/tool-result` with a result from `search_backgrounds`. A file opened straight from disk may not run its scripts.

## Fixtures

The fixtures in `internal/planka/testdata/` are a frozen snapshot of real Planka 2.2.1 responses. Refresh them only deliberately with `make fixtures`, against a fresh instance (`make planka-down planka-up` first). It re-seeds Planka and changes every ID, so the tests that refer to fixture IDs have to be updated with it. See `internal/planka/testdata/README.md`.

## Tool snapshots

`cmd/planka-mcp/__toolsnaps__/*.snap` hold the schema of every tool as the model sees it, and a test fails when a tool changes. After a deliberate change run `make toolsnaps` and review the diff. `manifest.json` lists the tools too, and `TestManifestListsEveryTool` fails when that list and the registered tools differ.

## Mocks

The service and tools tests use mockery v3 mocks, generated into the consuming package as `mocks_test.go` by `make mocks` (configured in `.mockery.yml`).

## Releasing

Push a tag such as `v0.1.0`. The release workflow runs the tests, builds the binaries and `.mcpb` bundles for macOS, Linux and Windows (amd64 and arm64) with `scripts/release.sh`, pushes the multi-arch image to `ghcr.io/sierikov/planka-mcp`, then creates the GitHub release (with `checksums.txt`, `LICENSE` and the third-party license notices, which every bundle carries too) publishes the npm packages (see npm below) and publishes `server.json` to the MCP Registry. Each step runs as its own job with only the permissions it needs, every action is pinned to a commit, the image is pushed only after the tests pass, and the `mcp-publisher` download is checked against its published SHA-256. The version comes from the tag alone: it goes into the binaries, the manifest inside each bundle, `server.json` and the image tag, while the committed `manifest.json` and `server.json` keep the placeholder `0.0.0-dev`. `make dist VERSION=0.1.0` builds the same files into `dist/` locally. Before anything is published, the build job checks `server.json` with the registry's own validator, so a file the registry would refuse stops the release. The registry job first checks whether the MCP Registry already lists the version (so a re-run publishes nothing twice), then waits up to five minutes for npm to show the new version, because the registry checks it, and tries the publish up to three times. A failure there turns that last job red after the release is already out: re-run the job. After the **first** release, make the `ghcr.io/sierikov/planka-mcp` package public in GitHub's package settings, or others cannot pull the image and the registry cannot read it.

### npm

The release also publishes the binaries to npm, so `npx -y @sierikov/planka-mcp` runs the server. The layout is esbuild's:
- `@sierikov/planka-mcp` holds `npm/cli.js`, a small launcher that starts the binary and passes stdin, stdout, the exit code and signals through.
- `@sierikov/planka-mcp-<os>-<cpu>` holds the binary for one platform. There are six such packages, which the main package lists as `optionalDependencies`, so npm installs only the one for the machine.

The workflow's `npm` job assembles the packages from the release's own binaries (`scripts/npm-packages.sh`), then publishes them with `scripts/npm-publish.sh`: platform packages first, the main package last. A pre-release goes to the `next` dist-tag. A package already on npm at that version is skipped, so "Re-run failed jobs" carries on after a partial publish. The job signs in through npm **trusted publishing** (OIDC, no token), which also adds provenance. The registry job runs after it, because the MCP Registry checks that the npm package's `mcpName` names this server.

**Setting up npm (once, by the owner).** Trusted publishing is configured per package on npmjs.com, a package must exist before it can be configured, and a new trusted publisher expires if no publish uses it within 2 days. So:
1. **First publish, by hand, before pushing the first tag that ships to npm.** Run:
   - `make dist npm VERSION=0.2.0`
   - `npm login`
   - `scripts/npm-publish.sh 0.2.0 latest`

   Run these from a clean checkout of the commit you will tag. Go builds are reproducible, so these binaries then match the ones the release workflow builds. When the tag is pushed, the `npm` job finds the version already on npm and skips it.
2. **Right before the next release**, on npmjs.com, open each of the seven packages and go to Settings → Trusted publishing → GitHub Actions. Enter:
   - organization or user `sierikov`;
   - repository `planka-mcp`;
   - workflow filename `release.yml`.
3. Push that release's tag within 2 days.

