# Tests

![How the tests work](images/tests.svg)

No test needs a Grok Bot account or talks to the real cloud. The tests start
`fakesand` instead, a small server that plays Grok Bot: it signs the tunnel in,
gives it requests and collects the responses.

## What each command checks

| Command | Question it answers |
|---|---|
| `make test` | Does each package do its job, and do they work together? Does `install.sh` work? |
| `make e2e` | Does the built program work, from `login` to running a request and `update`? |
| `make systemd-test` | Does the service install, restart, update and uninstall, for root and for a regular user? |
| `make compare-golden` | Does the tunnel answer like the desktop app? |

Updates come from a fake GitHub, and MCP tests use a small MCP server of their
own. Commands, files and processes are real: the tests run them in temporary
directories.

## Comparison with the desktop app

The agent expects the answers of the desktop app, so the tunnel has to give the
same ones. This takes two steps:

1. **Record**: `make compare-record` sends a set of requests to the real desktop
   app and saves its answers in `testdata/compat/`. This needs the app's
   AppImage and is done for a new Grok Bot release or a new scenario.
2. **Compare**: `make compare-golden` sends the same requests to the tunnel. Any
   difference fails the test, unless it is listed with a reason in
   `known-diffs.json`. This does not need the app.

`make test` also checks single functions against recorded results. Details are
in the [comparison README](../tests/compare/README.md).

## When to run them

- **While you work**: `make test`, and `make lint` before you commit.
- **After changing commands, the service or answers to the agent**: also the
  matching command from the table. The last two need docker.
- **In CI**: everything runs on each pull request and each push to `main`,
  together with the linters, `make fuzz` (random input for the parsers) and
  `make proto-check` (generated code is up to date). On `main`, a new version is
  released only if all of it passes.

The rules for writing tests are in [CONTRIBUTING.md](../CONTRIBUTING.md#tests).
