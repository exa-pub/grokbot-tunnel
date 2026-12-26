# Security

![What the agent can reach](images/reach.svg)

## Commands

- They run with your privileges and can access anything you can. `--root` is
  only where they start, unless the agent asks for another directory.
- There is no sandbox. A command that Grok Bot asks to run in one (no network,
  or writes only below a directory) is refused, not run without it. The desktop
  app on Linux does the same.
- If Grok Bot sends an administrator's denylist with a command, a command on it
  is refused. So is one written in a way that cannot be checked against it.

## Files

- Reads, listings, uploads and downloads are limited to `--root`,
  also when a path starts with `~`.
- Uploads and downloads do not go through symbolic links below `--root`; the
  agent is told to use the real path. Reads and listings follow links.
- Settings of Codex and Claude Code are read from the home directory even if it
  is outside `--root`. Grok Bot gets the names of their skills, MCP servers,
  plugins and commands, with keys, links, emails and paths removed.

## MCP servers

- `mcp add` allows the tunnel to run that command. Only servers configured on
  this computer can run: a command or URL that comes with a request is ignored.
- The permission applies to their tools too. `--root` does not limit them.
- Values of `-H`, and of `-e` variables named like secrets (`*_TOKEN`, `*_KEY`,
  ...), are blanked out if a server repeats them in an answer.

## Stored data

- Tokens are stored unencrypted in `~/.grok/bot-tunnel/`, readable only by you.
- `--debug` logs requests in full, including commands and file contents. For the
  service they go to the journal.

## Stopping the agent

`grokbot-tunnel install --permission never` refuses all actions.
`grokbot-tunnel uninstall` stops the tunnel; so does Ctrl-C in `connect`.
