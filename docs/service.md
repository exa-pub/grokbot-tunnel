# The service

`grokbot-tunnel install` sets up a systemd service that starts at boot and
restarts on failure. It returns once the server is connected, or fails with the
log of the service.

A regular user gets a service of their own systemd user manager. Root gets a
system service: leave out `--user` in these commands.

```sh
systemctl --user status grokbot-tunnel
systemctl --user stop grokbot-tunnel
journalctl --user -u grokbot-tunnel -f
```

Stopping or restarting the service also stops background commands the agent
started. The unit files are described in
[On the machine](on-the-machine.md#service).

## Environment

The service keeps some settings of the shell you run `install` in. Run it again
after changing them.

- `PATH` and `SHELL`, so that the agent's commands find the same programs.
- The proxy: `HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, in either case. A proxy URL
  with a password is kept in `~/.grok/bot-tunnel/service.env`, readable only by
  you, instead of the unit file.
- Certificates: `SSL_CERT_FILE`, `SSL_CERT_DIR`.

The daily update uses the same proxy and certificates.

## Updates

The service updates itself daily unless installed with `--no-auto-update`. To
update now:

```sh
grokbot-tunnel update
```

This downloads the latest release, verifies its checksum, replaces the binary
and restarts the service.

| To | Run |
|---|---|
| install a certain release | `update v1.14.0` |
| only compare versions | `update --check` |
| reinstall or downgrade | `update --force` |
| leave the service alone | `update --no-restart` |

A first installation of a certain release: end the install command with
`bash -s v1.14.0`.

## When it stops for good

- **The login was revoked, or you ran `logout`.** Run `login`, then `install`.
- **The computer was removed in Grok Bot.** Run `install` to add it back. The
  service is still enabled, so the computer also comes back after a reboot; run
  `uninstall` to keep it removed.

`uninstall` stops and removes the service. It keeps the binary and your login.
