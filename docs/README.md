# Documentation

grokbot-tunnel makes a Linux machine available to Grok Bot as a computer. The
Grok Bot agent can then run commands, work with files and use local MCP servers
on it. The tunnel takes the place of the Grok Bot desktop app on machines
without a desktop.

To install it, see the [main README](../README.md).

## Using it

| Page | Answers |
|---|---|
| [Commands](commands.md) | Which commands are there, and when do I use which? |
| [Options](options.md) | What can I set, and how does the permission work? |
| [The service](service.md) | How do I manage and update it, and what if it stops? |
| [Local MCP servers](mcp.md) | How does Grok Bot use MCP servers of this machine? |
| [Security](security.md) | What can the agent do here, and what not? |

## How it works

| Page | Answers |
|---|---|
| [Architecture](architecture.md) | What parts is the program made of, and how do they work together? |
| [On the machine](on-the-machine.md) | What does it install, which files does it keep, how does the shell behave? |
| [Authentication](authentication.md) | How do sign-in and access to Grok Bot work? |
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
