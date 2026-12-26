# grokbot-tunnel

A Go program that connects a Linux machine to Grok Bot as a computer, in place of
the desktop app.

## Where to look

- [docs/README.md](docs/README.md): index of the documentation, and the terms
  used in the code.
- [docs/architecture.md](docs/architecture.md): the three parts (account,
  channel, execution) and the path of a request.
- [CONTRIBUTING.md](CONTRIBUTING.md): package layers, rules for code and tests,
  releases.
- [tests/compare/README.md](tests/compare/README.md): comparison with the desktop
  app.
- `/update-protocol`: how to move to a new Grok Bot release. Its table maps
  components of the desktop app to our modules.

The documentation, including its diagrams and the README, describes the current
state of the code and should stay accurate. `docs/images/status.svg` shows real
output of `status`.

## Good to know

- **The desktop app is the specification.** When it is unclear what is right,
  above all for errors and edge cases, we do what the desktop app does, even
  where that looks like a flaw: the agent expects it. A difference is a
  deliberate decision with a reason. Those in the answers to the agent are listed
  in `testdata/compat/<version>/known-diffs.json`. What the desktop does not
  have, such as `mcp.json` and the service, is ours to design.
- **There are two versions.** Releases of this project (git tags) and the Grok
  Bot protocol (`Version` in `internal/adapter/sandapi`) look alike but are
  numbered independently.
- **A merge to `main` reaches users.** CI releases it, and installed tunnels
  update themselves daily. The commit subject decides the version.
- **The binary uses the real login** in `~/.grok/bot-tunnel` of whoever runs it,
  and `install` replaces their service. `tests/e2e` and `tests/systemd` run it
  against a fake backend, with a home of its own.
- **The fake backend is our model of Grok Bot**, so passing tests do not prove
  that the real one accepts a change to the protocol.
- `ai.tmp/` is ignored by git. If present, it holds unpacked desktop bundles to
  read.
- `make compare-golden` takes several minutes; the other checks finish within
  about one.
