# Options

`install` and `connect` take the same options. To change them for the service,
run `install` again with the new ones; those not given keep their value.

| Option | Meaning |
|---|---|
| `--permission` | what the agent may do, see below |
| `--root` | directory for file operations, and where commands start. Default: the home directory |
| `--label` | name of the computer in Grok Bot, at most 100 characters. Saved for later runs. Default: the host name |
| `--debug` | logs requests in full, including commands and file contents |
| `--no-auto-update` | `install` only: no daily update |
| `--reset` | `install` only: forget the options of the installed service |

`login --team ID` selects a team. `login --no-browser` only prints the link and does
not try to open a browser.

## Permission

| Value | Effect |
|---|---|
| `app` (default) | follows the choice in Grok Bot, where a new computer starts with `ask` |
| `ask` | asks before each action |
| `always` | allows everything |
| `never` | refuses everything |

**Without `--permission`** the tunnel follows the choice made in Grok Bot and never
changes it. It reads the choice when it connects and every minute after that, so a
change needs no restart. While the choice cannot be read, the last one applies.

**With `--permission`** the tunnel also sets it in Grok Bot at every start. A
change made there lasts until the next start. A team policy may keep a lower
permission; the log then says so. `install --permission app` goes back to the
choice in Grok Bot.

If Grok Bot manages permissions itself, the tunnel never asks and runs exactly
the actions Grok Bot approved. The log and `status` say so.

## Where `ask` asks

The service has no terminal, so it runs only actions approved in Grok Bot.

`connect --permission ask` asks in its terminal:

- `y` allows the action;
- `a` allows all actions until `connect` exits, and from then on reports
  `always` to Grok Bot;
- anything else refuses it.

The question says when a command can keep running after the request ends.
Requests the tunnel does not support are refused without asking.
