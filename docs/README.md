# Documentation

grokbot-tunnel makes a Linux machine available to Grok Bot as a computer. The
Grok Bot agent can then run commands, work with files and use local MCP servers
on it. The tunnel takes the place of the Grok Bot desktop app on machines
without a desktop.

These pages explain the key concepts. For installation and all options see the
[main README](../README.md); for the details, read the code.

## Pages

| Page | Answers |
|---|---|
| [Commands](commands.md) | Which commands are there, and when do I use which? |
| [Architecture](architecture.md) | What parts is the program made of, and how do they work together? |
| [On the machine](on-the-machine.md) | What does it install, which files does it keep, what can the agent reach? |
| [Authentication](authentication.md) | How do sign-in and access to Grok Bot work? |
| [Local MCP servers](mcp.md) | How does Grok Bot use MCP servers of this machine? |
| [Tests](tests.md) | How is each module tested, and what is not? |

New to the code? Read Architecture first, then
[CONTRIBUTING.md](../CONTRIBUTING.md) for the rules and tests.

## Key terms

- **Tunnel**: a running `grokbot-tunnel connect`, usually as a systemd service.
- **Computer**: this machine as it appears in Grok Bot, with a name and a
  permission.
- **Request**: one thing the agent wants done here: a command, a file operation
  or an MCP call.
- **Channel**: the connection through which the tunnel fetches requests and
  sends back responses. The tunnel always opens it; nothing connects to the
  machine from outside.
- **User's tokens**: the result of signing in. They act for your account.
- **Computer credential**: a short-lived key for the channel of this computer
  only.
- **Permission**: `always`, `ask` or `never`: what the agent may do here.
- **Root**: the directory that file operations are limited to. It does not limit
  commands.
