# Authentication

![Sequence of signing in and connecting](images/authentication.svg)

There are two kinds of keys, and they are kept apart:

| | User's tokens | Computer credential |
|---|---|---|
| Acts for | your account | this computer only |
| Obtained by | `grokbot-tunnel login` | the running tunnel, with the user's tokens |
| Used for | registering the computer, issuing its credential, MCP connectors | fetching requests, sending responses |
| Stored in | `auth.json` | `computer.json` (cache) |

## Signing in

`login` prints a link that works in a browser on any device, so the server needs
none. The sign-in page shows a short code; it must match the one in the
terminal. Meanwhile `login` keeps asking Grok Bot whether you are done, then
saves the tokens.

The login is normally bound to a key that is created on the server (DPoP). A refresh
token bound to it cannot be used without that key. Both are in `auth.json`, so
the file itself must stay private.

## Staying signed in

The access token is renewed shortly before it expires, or when Grok Bot rejects
it. Renewing may replace the refresh token too. All processes therefore share
`auth.json` under a lock, and only one of them renews at a time.

The computer credential is renewed the same way: before it expires, or after a
rejection.

## Signing out

`logout` removes the user's tokens and the computer credential, ends the session
in Grok Bot and stops the service. If Grok Bot cannot be reached, the login is
removed here all the same, and `logout` says that the session may still be open.

The service stays installed, and the computer with its permission and its MCP
servers stays in Grok Bot. After `login` and `install` it is
the same computer with the same options. To leave nothing behind, run
`uninstall` too and remove the computer in Grok Bot.

## When access ends

| What happened | What the tunnel does | What to do |
|---|---|---|
| Login revoked | stops, and systemd does not restart it | `login`, then `install` or `connect` |
| `logout` | the same | the same |
| Computer removed in Grok Bot | the same | `install` or `connect` |
| Signed in to another account | the running tunnel keeps the old one | restart it |

## Permission is separate

Being signed in does not allow the agent to do anything. Each action is checked
against the [permission](options.md#permission) of the computer.
