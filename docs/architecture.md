# Architecture

## The three parts

![Module interaction: app connects account, channel and execution](images/module-interaction.svg)

The logic is split by what each part is trusted with:

- **Account** acts for the user. It holds the tokens, registers the computer and
  issues the credential for the channel.
- **Channel** talks to Grok Bot. It fetches requests, decides when they run and
  delivers the responses. It has the computer credential, never the user's
  tokens.
- **Execution** does the work on the machine: it checks the permission and runs
  the command, file operation or MCP call. It knows nothing about the cloud or
  the login.

The parts do not import each other. Each declares the interface it needs, and
`app` connects them. A linter enforces this.

`mcpsync` stands beside them because a local MCP server concerns both the
account and execution; see [Local MCP servers](mcp.md).

## The path of a request

1. The channel keeps an event stream open. An event says that requests are
   waiting.
2. The channel fetches them and acknowledges receipt. Up to 8 run at once; the
   next 64 wait.
3. Execution asks `permission` whether the action may run. A refusal goes
   straight back to the agent.
4. Execution runs it. A command sends its output while it runs.
5. The channel collects the responses and submits them in batches, trying again
   on failure.

If the stream goes silent, the channel opens a new one.

## Where the code is

![Directory tree of the repository](images/repository-layout.svg)

Packages under `internal/` form layers, from `entity` and `gen` at the bottom to
`app` at the top. A package imports only its own layer or lower ones. The table
of layers and the other rules are in
[CONTRIBUTING.md](../CONTRIBUTING.md#code-layout).

## Same behavior as the desktop app

Grok Bot's server is not in this repository. The tunnel speaks the protocol of
the desktop client, so its answers have to match that client, down to the error
texts. `tests/compare` checks this against recorded answers; see its
[README](../tests/compare/README.md).
