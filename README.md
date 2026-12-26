# grokbot-tunnel: Grok Bot on a headless Linux server

[![CI](https://github.com/exa-pub/grokbot-tunnel/actions/workflows/ci.yml/badge.svg)](https://github.com/exa-pub/grokbot-tunnel/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/exa-pub/grokbot-tunnel)](https://github.com/exa-pub/grokbot-tunnel/releases/latest)

Connects a Linux server to Grok Bot as a local computer, without the desktop app.
The agent can then run commands, read and write files, and use MCP servers there.

![You ask in Grok Bot, grokbot-tunnel runs the command on your headless server and returns its output](docs/images/overview.svg)

Grok Bot normally reaches a computer through its desktop app. A VPS, home server
or Raspberry Pi often has no desktop, so grokbot-tunnel takes the app's place: a
single program that you set up over SSH and that runs in the background. The bot
itself stays in the cloud; the server only does what it asks for.

## Connect your server

You need Linux on x86_64 or arm64 with bash and systemd. Without systemd, for
example in Docker, use [`connect`](docs/commands.md#install-or-connect) in step 3.
Run this on the server, as the user the agent should work as:

```sh
# 1. Install to ~/.local/bin; if that is not in your PATH, the installer says so
curl -fsSL https://raw.githubusercontent.com/exa-pub/grokbot-tunnel/main/install.sh | bash

# 2. Sign in: open the printed link on any device
grokbot-tunnel login

# 3. Start the service, now and at every boot
grokbot-tunnel install
```

Check that it is connected:

![Output of grokbot-tunnel status: service active, tunnel connected, permission ask](docs/images/status.svg)

The server is now one of your computers in Grok Bot. Ask the agent to do
something on it. At first you approve each action in Grok Bot; to change that, go
to Settings → Bot → Execution on Local Computer there.

## What the agent can reach

![Each request passes the permission; then commands reach everything your user can, file operations only the root, MCP calls only servers you added](docs/images/reach.svg)

**There is no sandbox.** A command can do anything your user can, and `--root`
does not limit it. To give the agent less, run the tunnel as a user with fewer
rights. More in [Security](docs/security.md).

## Everyday commands

| To | Run |
|---|---|
| see whether it works | `grokbot-tunnel status` |
| read the log | `journalctl --user -u grokbot-tunnel -f` |
| offer a local MCP server | `grokbot-tunnel mcp add NAME -- COMMAND` |
| refuse everything the agent asks | `grokbot-tunnel install --permission never` |
| sign out and stop | `grokbot-tunnel logout` |
| remove the service | `grokbot-tunnel uninstall` |

If you installed as root, leave out `--user`. The service updates itself once a
day; `install --no-auto-update` turns that off.

## Documentation

- [Commands](docs/commands.md) and [options](docs/options.md)
- [The service](docs/service.md): systemd, updates, proxy, what happens when
  access ends
- [Local MCP servers](docs/mcp.md)
- [Security](docs/security.md)
- [How it works](docs/README.md), with diagrams
- [Contributing](CONTRIBUTING.md): building from source, tests

## License

[MIT](LICENSE). This is an independent project, not affiliated with or endorsed
by xAI. Grok Bot is a trademark of its owner.
