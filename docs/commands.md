# Commands

![Commands](images/commands.svg)

Usually you need three: `login` once, `install` once, and `status` when you want
to know how things are.

## install or connect

Both run the same tunnel with the same options, and only one can run per user.

| | `install` | `connect` |
|---|---|---|
| Runs | in the background, from every boot | in your terminal, until Ctrl-C |
| Asks you about actions | in Grok Bot | in the terminal, with `--permission ask` |
| Use it | on a server | to try it out, or without systemd |

`install` does not add to an earlier `install`: it writes the service anew. Give
all options you want to keep each time; only `--label` is remembered.

`--permission` is optional. Without it, the tunnel follows the choice made in
Grok Bot; with it, it sets that choice at every start.

## What takes effect when

| After | A running tunnel |
|---|---|
| `mcp add`, `mcp remove` | picks up the change by itself |
| `install`, `update` | is restarted if it is the service |
| `login` | keeps the old account until it is restarted |

`status` and `mcp list` look only at this machine, so they work without a
connection and change nothing.

There are no commands for the log or for a pause: use `journalctl` and
`systemctl`, see [Managing the service](../README.md#managing-the-service).

All options are explained in the [main README](../README.md#options) and by
`grokbot-tunnel <command> --help`.
