# Local MCP servers

![How a local MCP server reaches Grok Bot](images/mcp.svg)

Grok Bot can use MCP servers that run on this machine, like the local connectors
of the desktop app. The commands work like `claude mcp`:

```sh
# a server the tunnel starts with a command
grokbot-tunnel mcp add files -- npx -y @modelcontextprotocol/server-filesystem ~/docs

# with a secret; "-e NAME" alone takes the value from your shell
grokbot-tunnel mcp add github -e GITHUB_TOKEN -- github-mcp-server stdio

# a server that already listens on this machine
grokbot-tunnel mcp add notes http://localhost:3000/mcp -H "Authorization: Bearer TOKEN"

grokbot-tunnel mcp list
grokbot-tunnel mcp get files
grokbot-tunnel mcp remove files
```

Servers run while the tunnel runs, in `--root` and with its environment, and are
started again when they end. A URL must be on this machine; add remote servers in
Grok Bot itself.

## Three places

A server is known in three places, which have to agree:

1. **Configuration**: `mcp.json` in `~/.grok/bot-tunnel/`, with secret values
   apart in `mcp-secrets.json`.
2. **Account**: a connector with the same name, so that Grok Bot offers the
   server to the agent.
3. **Running tunnel**: the process it started, or its connection to a URL on
   this machine.

`mcp add` and `mcp remove` change the first two. The running tunnel watches the
files and follows, without a restart; if the account could not be changed, it
tries again later. You can also edit `mcp.json` by hand; it has the `mcpServers`
format of other MCP clients.

An entry that cannot work, such as one without a command or with the URL of another
machine, is left out: it gets no connector, and the log and `mcp list` say why. If it
worked before, its connector stays until you remove the entry. An entry whose secret
value is missing keeps its connector, and Grok Bot is told which value is missing.

As in the desktop app, a server cannot be given environment variables that inject
code or redirect its connections, such as `LD_PRELOAD`, `NODE_OPTIONS` or
`HTTPS_PROXY`.

In the code this is the job of `mcpsync`.

## A tool call

A call arrives through the channel like any other request. The tunnel checks the
permission, finds the server by its name in its own configuration, calls the
tool and sends back the answer.

## What Grok Bot learns

Grok Bot gets the names of the servers, their tools and the answers. The
command, its arguments and the secrets stay here. The connector in the account
therefore has a placeholder URL that nothing listens on. If a server fails, Grok Bot
also gets the error with the end of the server's output, without the secrets and
without the path of its URL.

Grok Bot can say how long it waits for the list of tools. A server that is slower
is reported as loading, or with the tools it had before, and its listing goes on
for the next time.

It also works the other way: a command or URL that comes with a request is
ignored. Only servers you configured on this machine can run.
