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

`connect` stops when you press Ctrl-C or close the terminal or SSH session. That
stops running commands, but background commands keep running. If the service is
running, stop it first: `systemctl --user stop grokbot-tunnel`.

A repeated `install` keeps the options of the installed service and prints them,
so give only what you want to change:

| To | Run |
|---|---|
| change one option | `install --root /srv` |
| follow the choice in Grok Bot again | `install --permission app` |
| turn a switch back | `install --debug=false`, `install --no-auto-update=false` |
| start from the defaults | `install --reset` |

`PATH`, proxy and similar settings are not options: they are taken anew from the
shell each time. `uninstall` forgets all options but the name.

`--permission` is optional. Without it, the tunnel follows the choice made in
Grok Bot; with it, it sets that choice at every start.

## What takes effect when

| After | A running tunnel |
|---|---|
| `mcp add`, `mcp remove` | picks up the change by itself |
| `install`, `update` | is restarted if it is the service |
| `login` | keeps the old account until it is restarted |
| `logout` | is stopped if it is the service; one in a terminal must be stopped first |

`status` and `mcp list` look only at this machine, so they work without a
connection and change nothing.

There are no commands for the log or for a pause: use `journalctl` and
`systemctl`, see [The service](service.md).

All options are explained in [Options](options.md) and by
`grokbot-tunnel <command> --help`.
