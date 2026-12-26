# Contributing

Requires the Go version in `go.mod`; releases are built with exactly that one, so
raise it when a Go security release comes out. Build, test, lint and code
generation commands are in the `Makefile`.

To connect to a different server, set `SAND_BACKEND_URL` (API address) and
`SAND_CURSOR_WEBSITE_URL` (sign-in page address).

Shell tests run against bash and, when found, zsh: set `GROK_TEST_ZSH` to a zsh
binary or put zsh on `PATH`.

`testdata/compat/1.11.1/` holds reference data from the desktop client;
`make compare-record` regenerates it (see `tests/compare/README.md`).
`scripts/extract-proto.py` reconstructs `.proto` schemas from the client's
bundle without running it; `api/proto/` is a subset of its output.

## Code layout

For an overview with diagrams, see [docs/architecture.md](docs/architecture.md).
The diagrams in `docs/images/` are plain SVG with light and dark colors; update
them when packages or their connections change.

Packages under `internal/` form layers; a package imports only its own layer
or lower ones. `golangci-lint` enforces this with `depguard` (see
`.golangci.yml`).

| Layer | Packages | Holds |
|---|---|---|
| 1 | `entity`, `gen` | domain values without I/O (identity, machine, credential, permission mode); generated protobuf code |
| 2 | `pkg/*` | code without business logic: `frames` (user-computer frames), `textcodec`, `proc`, `atomicfile`, `nodeerr` (Node-style errno texts), `uuid`, `envvar`, `environ` (the environment a request runs with) |
| 3 | `adapter/*`, `repository/*` | the outside world: `sandapi` (transport profiles, headers), `oauth`, `githubrelease`, `systemd`, `tty`; `staterepo` (`~/.grok/bot-tunnel`), `connectorrepo` (`mcp.json`), `instancelock` |
| 4 | `service/*` | the logic: `account/*`, `channel`, `execution/*` (see below), and `mcpsync`, `install`, `selfupdate` |
| 5 | `api/cli` | cobra commands: flags become the options of one call |
| 6 | `app` | assembly: reads the environment, builds clients and services, runs the command line |

The tunnel itself has three parts, which do not import each other; `app`
connects them:

| Part | Knows | Packages under `service/` |
|---|---|---|
| Account | the user's tokens | `account/login` (the sign-in), `account/tokens` (the only writer of `auth.json`), `account/privacy` (the only one to ask for the privacy mode), `account/registration` (this computer in Grok Bot and its permission), `account/issuer` (issues and caches the computer credential, whose life `channel/credential` follows), `account/connectors` (the connectors of this computer's MCP servers) |
| Channel | the computer credential only | `channel`: receives requests and submits answers |
| Execution | neither | `execution/localexec` (shell and files), `execution/mcphost` (local MCP servers), `execution/permission` |

`mcpsync` keeps the parts of a local MCP server in step: its entry in
`mcp.json`, the process that `mcphost` runs and the connector in the account.
It sees them through interfaces, for `connect` (`Supervisor`, which also
notices changes of the file) and for the `mcp` commands (`Manager`).
`account/connectors` must never use `SetMcpConfig`: it replaces the user's
whole list, while the secrets in the list we can read are redacted.

Further rules:

- A service does not import another service; the consumer declares an
  interface (`channel.Credentials`, `channel.Handler`, `localexec.Gate`,
  `sandapi.TokenSource`).
- The protocol is the domain: `aiserverv1`/`agentv1` messages pass through the
  services as they are.
- `service/channel` is a session loop around synchronous state machines
  (`credential`, `watch`, `admission`, `replies`): they take an event and the
  time and return what to do; goroutines and RPCs stay in the session.
- `service/execution/localexec` mirrors the desktop's local-exec daemon: a dispatcher,
  `execstream` (exec IDs, heartbeats, the final frame), `pathroot` (the root
  check), `credstore` (the credential files reads refuse), `shellsession`
  (the shared shell state) and one module per tool under
  `tool/`. Tools do not import each other, except `shell` → `background`.
- A module's main file is named after it and holds its contract and `New`;
  the type comment of a module that mirrors a desktop component names a stable
  anchor in the desktop bundle (a log tag, `withName`, an error text).
- Texts the agent sees repeat the desktop's word for word; they are part of
  the protocol, not style.

## Tests

For an overview with diagrams, see [docs/tests.md](docs/tests.md).

- `make test`, `make test-race`, `make e2e`, `make compare-golden`,
  `make lint`. CI installs zsh and ripgrep so that their code paths run.
- Unit tests of a module live next to it, in the `<module>_test` package when
  the contract is enough. State machines are tested with tables of events and
  times, without goroutines or `sleep`; loops with timers run in a
  `testing/synctest` bubble (`mcpsync`).
- Tests of real processes run in parallel: they give a tool its environment
  with `environ` instead of `t.Setenv`. Keep a package below ten seconds.
- `tests/e2e/mcpfixture` is a real MCP server that a test binary becomes when
  it starts itself, so MCP tests need neither node nor the network.
- Reference outputs of the desktop's pure functions live in
  `testdata/compat/<version>/` and are loaded with `internal/pkg/compattest`;
  each module checks the part it owns in `compat_test.go`.
- `pinned_test.go` files pin current behavior, including known differences
  from the desktop; a test comment names the difference. Changing such a
  behavior means changing its test in the same change.
- `tests/compare` runs scenarios against the built binary and compares its
  answers with the desktop client's: `make compare-golden` (needs docker)
  with the answers recorded in `testdata/compat/<version>/transcripts/`,
  `make compare` with the desktop itself, for those who have its AppImage.
  A difference from the desktop is fixed or listed with its reason in
  `testdata/compat/<version>/known-diffs.json`; a new or changed scenario is
  recorded with `make compare-record`. See `tests/compare/README.md`.
- `tests/e2e` runs the built binary against `tests/e2e/fakesand`, a fake
  backend that `internal/app`'s integration tests use too.
- `make systemd-test` (needs docker) boots systemd in a container and runs
  login, install, update from a fake GitHub (`GROKBOT_TUNNEL_RELEASES_URL`),
  the restart and uninstall, as root and as a user with lingering. It also
  kills the service, revokes its login, logs out and restarts the container.

## Releases

Every push to `main` is released once CI passes: there is no tag to push.
The first job of `.github/workflows/ci.yml` computes the version from the
latest `vX.Y.Z` tag and the conventional commits since then: `type!:` or a
`BREAKING CHANGE:` footer bumps the major version, `feat:` the minor one,
anything else the patch. Pull requests are built as that version with a
`-g<sha>` suffix, which `grokbot-tunnel update` treats as a development build.
The release job creates the tag and a GitHub Release with the linux/amd64 and
linux/arm64 archives and `checksums.txt`; a re-run of a released commit keeps
its version and skips the release. `grokbot-tunnel update` and the update
timer installed by `grokbot-tunnel install` download these archives, so keep
their names and the `checksums.txt` format.

Package builds should pass
`-X github.com/exa-pub/grokbot-tunnel/internal/api/cli.packager=<name>` in
`-ldflags`: such builds refuse `update` and do not install the update timer.
