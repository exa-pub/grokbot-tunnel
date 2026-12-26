# Tests

Tests come in two steps: each module alone, with its neighbors replaced, then
the whole tunnel against a fake Grok Bot. No test needs an account or talks to
the real cloud.

## Each module alone

![How each module is tested](images/tests.svg)

- **Account and channel** talk to a test server that can refuse, hang or lose
  the connection. Most of their tests are about such failures. The channel's
  rules (what to run, what to send, when to retry) are tested without a network,
  with times the test sets.
- **Execution** is tested for real: it starts shells and processes and reads and
  writes files, in temporary directories.
- **mcphost** starts a real process too, a small MCP server that can crash or
  hang when the test asks for it.
- **mcpsync** only coordinates others, so all of its neighbors are fakes.
- **install and selfupdate** write real files, but the `systemctl` calls are
  only recorded and compared.

## All modules together

![How the modules are tested together](images/tests-together.svg)

`fakesand` plays Grok Bot for all of these commands. The last two need docker.

`make systemd-test` boots systemd in a container and, for root and for a regular
user, installs the service, updates it, kills it, revokes its login, logs out and
restarts the container. `make e2e` also answers the questions of `ask` in a
terminal, as a user would.

The agent expects the answers of the desktop app. `make compare-record` once
sent a set of requests to the real app and saved its answers in
`testdata/compat/`; `make compare-golden` sends the same requests to the tunnel.
Any difference fails, unless `known-diffs.json` lists it with a reason. See the
[comparison README](../tests/compare/README.md).

## What is not tested

- **The real Grok Bot.** `fakesand` is our model of it. If the cloud changes, the
  tests still pass.
- **Every distribution.** The service is tested under systemd on one Ubuntu
  release only.

## When they run

Run `make test` while you work and the matching command after a larger change.
CI runs everything on each pull request and each push to `main`, together with
the linters, `make fuzz` (random input for the parsers) and `make proto-check`
(generated code is up to date). A new version is released only if all of it
passes.

The rules for writing tests are in [CONTRIBUTING.md](../CONTRIBUTING.md#tests).
