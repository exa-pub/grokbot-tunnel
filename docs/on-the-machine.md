# On the machine

![systemd units, files and connections of the tunnel](images/on-the-machine.svg)

## Service

`grokbot-tunnel install` creates systemd units and starts the tunnel:

| Unit | Does |
|---|---|
| `grokbot-tunnel.service` | runs `connect` at boot and restarts it on failure |
| `grokbot-tunnel-update.timer` | once a day starts `grokbot-tunnel-update.service`, which updates the binary and restarts the tunnel |

A regular user gets them in `~/.config/systemd/user/`, with lingering enabled so
that they run without a login session. Root gets them in `/etc/systemd/system/`.
`uninstall` removes the units but keeps the binary, the login and lingering.
`logout` does the opposite: it removes the login, and the units stay but do not
run without one.

The options of `install` are kept nowhere but in the command line of
`grokbot-tunnel.service`; a repeated `install` reads them from there.

Without systemd, run `grokbot-tunnel connect` yourself.

## Files

Everything the tunnel remembers is in `~/.grok/bot-tunnel/`. The directory has
mode `0700` and its files `0600`. Tokens and secrets are not encrypted.

| File | Holds |
|---|---|
| `auth.json` | account and [tokens](authentication.md); empty after `logout` |
| `machine.json` | ID of this computer in Grok Bot and its name, if you chose one |
| `computer.json` | cached computer credential |
| `permission.json` | permission last read from Grok Bot, for a start that cannot read it |
| `mcp.json`, `mcp-secrets.json` | [local MCP servers](mcp.md) and their secret values |
| `service.env` | proxy settings of the service, only if they contain a password |
| `status.json` | state of the running tunnel, for `grokbot-tunnel status` |
| `connect.lock`, `update.lock`, `.lock` | allow one tunnel and one update at a time, and protect the files above |

Do not copy the directory to another machine: both would be the same computer
in Grok Bot and compete for its requests. If you did, delete `machine.json` and
`computer.json` on one of them.

The tunnel also writes output of background commands to
`<root>/terminals/<number>.txt` and keeps temporary shell state in
`/tmp/grok-shell-*`.

## Shell and files

- The shell is persistent: each command continues from the working directory,
  variables, options, functions and aliases the previous one left. It is bash, or
  zsh if `$SHELL` points to it. Aliases of your shell profile are not used: an
  `rm -i` made for people would keep the agent's files.
- Uploads and downloads are limited to 100 MiB. Paths may start with `~` or be
  `file://` URLs.
- If `rg` (ripgrep) is installed, directory listings respect `.gitignore`.

## Registration in Grok Bot

At every start the tunnel registers the machine in your account under its ID and
name. That is why it shows up in Grok Bot as a computer. If you remove it there,
the tunnel stops; starting it again adds it back. An account whose privacy mode
forbids storing data is the exception: there the tunnel skips registration, and
Grok Bot may refuse the computer.

What the agent can do here is described in [Security](security.md).
