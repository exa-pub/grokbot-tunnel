# grokbot-tunnel

[![CI](https://github.com/exa-pub/grokbot-tunnel/actions/workflows/ci.yml/badge.svg)](https://github.com/exa-pub/grokbot-tunnel/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/exa-pub/grokbot-tunnel)](https://github.com/exa-pub/grokbot-tunnel/releases/latest)
[![Go version](https://img.shields.io/github/go-mod/go-version/exa-pub/grokbot-tunnel)](go.mod)
[![License: MIT](https://img.shields.io/github/license/exa-pub/grokbot-tunnel)](LICENSE)

**Headless Grok Bot for Linux servers.** grokbot-tunnel is a CLI that connects a
headless Linux server (VPS, cloud VM, home server, Docker container, Raspberry
Pi) to Grok Bot as a local computer. The Grok Bot agent can then run commands
and work with files on that server, the same way it does on a machine with the
Grok Bot desktop app, but without a desktop, GUI or browser.

It is a single static Go binary that does the job of both the headless
controller and the local execution daemon: it signs in, registers the machine
as a remote computer and executes the agent's requests itself. You don't need
the Grok Bot desktop app, Electron, Node.js, X11, Wayland or Xvfb on the server.

Use it to run Grok Bots on a remote server over SSH or give the agent access to
a build machine. It runs as a systemd service that connects at boot, restarts
on failure and keeps itself up to date.

## How to connect Grok Bot to a headless server

1. Install. The installer puts the binary in `~/.local/bin`. To install a
   specific release, pass its tag: `bash -s v0.1.0`.

   ```sh
   curl -fsSL https://raw.githubusercontent.com/exa-pub/grokbot-tunnel/main/install.sh | bash
   ```

2. Sign in. `login` prints a sign-in link that you open on any
   device. On a machine with a browser, plain `login` opens it for you. Use
   `--team ID` to select a team. This is how sign-in works on a headless server
   without a browser.

   ```sh
   grokbot-tunnel login
   ```

3. Start the service. `install` sets up a systemd service that makes the server
   appear as a computer in Grok Bot and runs the agent's requests. It returns
   once the server is connected, or fails with the service log.

   ```sh
   grokbot-tunnel install
   ```

   What the agent may do is chosen in Grok Bot, in the settings of this
   computer. A new computer starts with `ask`: you approve each action in
   Grok Bot. To run everything without asking, choose "Always allow" there or
   install with `--permission always` (see below).

The service starts at boot, restarts on failure and updates grokbot-tunnel
daily. Check on it with:

```sh
systemctl --user status grokbot-tunnel
journalctl --user -u grokbot-tunnel -f
```

Linux on x86_64 (amd64) and arm64 is supported. The server needs bash (or zsh,
if `$SHELL` points to it). `rg` (ripgrep) is
optional; with it, directory listings respect `.gitignore`. Without systemd,
e.g. in a Docker container, run `connect` instead (see below).

## Options

`install` and `connect` take the same flags. To change them for the service,
run `install` again with the new ones; those not given keep their value.

| Flag | Meaning |
|------|---------|
| `--permission` | `always` allows everything; `never` refuses everything; `ask` asks before each action; `app`, the default, follows the choice in Grok Bot, where a new computer starts with `ask`. |
| `--root` | Directory for file operations and commands. Defaults to the home directory. |
| `--label` | Computer name in Grok Bot, at most 100 characters. Saved for later runs; defaults to the current host name. |
| `--no-auto-update` | `install` only: do not update grokbot-tunnel daily. |
| `--reset` | `install` only: do not keep the options of the installed service. |

With `ask`, the service runs only actions approved in Grok Bot, and `connect`
in a terminal asks there: `y` allows the action, `a` allows all actions until
`connect` exits (and from then on reports `always` to Grok Bot), anything else
refuses it. The question says when a command can keep running after the
request ends; requests the tunnel does not support are refused without asking.

Without `--permission`, the tunnel follows the permission chosen for this
computer in Grok Bot and never changes it; restarts and updates keep it.
With `--permission`, the tunnel also sets it in Grok Bot at every start, so
a change made there lasts until the next start; a team policy may keep a
lower one, which the log then says. To go back to the choice in Grok Bot, run
`install --permission app`. If Grok Bot manages permissions
itself, the tunnel never asks and runs exactly the actions Grok Bot approved,
by that setting; its log then says so. Otherwise the tunnel reads the setting
when it starts. To refuse all actions, start it
with `--permission never` or stop it (`grokbot-tunnel uninstall`, or stop
`connect`).

## Managing the service

- A regular user gets a service of their systemd user manager
  (`~/.config/systemd/user/grokbot-tunnel.service`), and lingering is enabled so
  that it runs without a login session. Root gets a system service
  (`/etc/systemd/system/grokbot-tunnel.service`); drop `--user` from the
  `systemctl` and `journalctl` commands.
- The service keeps the `PATH` and `SHELL` of the shell you run `install` in,
  so the agent's commands find the same programs.
- The service and the daily update also keep the proxy (`HTTPS_PROXY`,
  `HTTP_PROXY`, `NO_PROXY`, in either case) and CA (`SSL_CERT_FILE`,
  `SSL_CERT_DIR`) settings of that shell. A proxy URL with credentials is kept
  in `~/.grok/bot-tunnel/service.env`, readable only by you, instead of the
  unit file. Re-run `install` after changing them.
- Stopping or restarting the service also stops background commands the agent
  started.
- After the login is revoked the service stops; run `grokbot-tunnel login`
  and then `install` again, which keeps its options.
- `grokbot-tunnel logout` ends the login and stops the service. The service
  stays installed and the computer stays in Grok Bot, so `login` and `install`
  bring both back; run `uninstall` too if you do not want that.
- If the computer is removed in Grok Bot while the tunnel runs, the tunnel
  stops and systemd does not restart it; run `install` (or `connect`) again to
  add it back. The service is still enabled, so the computer comes back the
  next time the service starts, e.g. after a reboot; run
  `grokbot-tunnel uninstall` to keep it removed.
- `grokbot-tunnel uninstall` stops and removes the service and keeps the binary
  and your login.

## Update

The service updates itself daily unless installed with `--no-auto-update`. To
update now:

```sh
grokbot-tunnel update
```

`update` downloads the latest release (or the one given, e.g.
`grokbot-tunnel update v0.2.0`), verifies its checksum, replaces the binary and
restarts the service. `--check` only shows the versions; `--force` reinstalls
the same version or downgrades; `--no-restart` leaves the service alone.

## Status

```sh
grokbot-tunnel status
```

shows the account, whether the service runs and is connected to Grok Bot, the
root and permission in use, and the local MCP servers.

## Local MCP servers

Grok Bot can use MCP servers that run on this computer, like the local
connectors of the desktop app. The commands work like `claude mcp`:

```sh
# a server the tunnel starts with a command
grokbot-tunnel mcp add files -- npx -y @modelcontextprotocol/server-filesystem ~/docs

# with a secret; "-e NAME" alone takes the value from your shell
grokbot-tunnel mcp add github -e GITHUB_TOKEN -- github-mcp-server stdio

# a server that already listens on this computer
grokbot-tunnel mcp add notes http://localhost:3000/mcp -H "Authorization: Bearer TOKEN"

grokbot-tunnel mcp list
grokbot-tunnel mcp get files
grokbot-tunnel mcp remove files
```

- `add` saves the server on this computer and adds a connector of the same
  name to your Grok Bot account; `remove` undoes both. A running tunnel
  notices the change within a second or two, without a restart or reconnect,
  and restarts only the servers that changed.
- The configuration is `~/.grok/bot-tunnel/mcp.json`, in the `mcpServers`
  format of other MCP clients; you can edit it by hand. Values given with
  `-e` and `-H` are kept apart in `mcp-secrets.json`; both files are readable
  only by you.
- Grok Bot gets the servers' names, their tools and the tools' answers. The
  command, its arguments and the secrets stay on this computer; the connector
  in your account shows a placeholder URL (`http://localhost:1/...`) that
  nothing listens on.
- Servers run while the tunnel runs, in `--root` and with the environment of
  the tunnel, and are started again when they end. A server that listens on a
  URL must be on this computer; add remote ones in Grok Bot itself.

## Run in the foreground

`connect` runs the tunnel in your terminal until you press Ctrl-C, without a
service: to try it out, to approve actions in the terminal with
`--permission ask`, or where there is no systemd.

```sh
grokbot-tunnel connect
```

Ctrl-C stops running commands; background commands keep running. Closing the
terminal or SSH session also stops the tunnel cleanly. Only one
tunnel runs per user at a time, so stop the service first
(`systemctl --user stop grokbot-tunnel`); otherwise `connect` exits and says so.

## What the agent gets

- A persistent shell: each command continues from the working directory,
  variables, shell options, functions and aliases the previous one left. The
  aliases of your shell profile are not used: they are made for people, and
  an `rm -i` would keep the agent's files. Background commands
  write their output to `<root>/terminals/<number>.txt`.
- File reads, directory listings, and uploads and downloads up to 100 MiB.
  Paths may start with `~` or be `file://` URLs; they are checked against
  `--root` after expansion.
  Uploads and downloads do not go through symbolic links below `--root`: like
  the desktop app, they are refused, and the agent is told to use the file's
  real path. Reads, listings and commands follow links as usual.
- The tools of the [MCP servers](#local-mcp-servers) you add.
- Names of Codex and Claude Code skills, MCP servers, plugins and commands, with
  keys, links, emails and paths removed.

## Security

- Commands run with your privileges. `--root` limits only file operations;
  commands start in it unless the agent asks for another directory, and can
  access anything you can. Codex and Claude Code
  settings are read from the home directory even if it is outside `--root`.
- `mcp add` allows the tunnel to run that command. Grok Bot can use only the
  MCP servers you configured on this computer: a command or URL that comes
  with a request is ignored. `--permission` applies to their tools as well,
  and `--root` does not limit them. Values of `-H`, and of `-e` variables
  named like secrets (`*_TOKEN`, `*_KEY`, ...), are blanked out if a server
  repeats them in an answer.
- There is no sandbox. A command that Grok Bot asks to run in one (no network,
  or writes only below a directory) is refused, not run without it; the
  desktop app on Linux does the same.
- A command that an administrator's denylist blocks, if Grok Bot sends one
  with it, is refused as by the desktop app. A command written in a way that
  cannot be checked against the list is refused too.
- Tokens are stored unencrypted in `~/.grok/bot-tunnel/`, readable only by you.
- `--debug` logs requests in full, including commands and file contents; for
  the service they go to the journal.

How it works, with diagrams: [docs/](docs/README.md). To build from source or
work on the code, see [CONTRIBUTING.md](CONTRIBUTING.md).

grokbot-tunnel is an independent project, not affiliated with or endorsed by
xAI. Grok Bot is a trademark of its owner.
