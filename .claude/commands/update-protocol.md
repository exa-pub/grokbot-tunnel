---
description: Update grokbot-tunnel to a new Grok Bot release (download, plan, implement, review)
argument-hint: "[version]"
---

Update grokbot-tunnel to the latest Grok Bot Linux client release, or to `$ARGUMENTS` if a version is given. The current version is `Version` in `internal/adapter/sandapi/sandapi.go`; its unpacked bundle is in `ai.tmp/grok-bot/`. Work autonomously and stop only on real blockers.

1. **Download.** Feed: `curl -s https://api2.cursor.sh/updates/api/update/linux-x64/sand/<current>/x64/stable` returns `version`, `url` (AppImage) and `sha256hash`. If there is no newer version, say so and stop. Download into `ai.tmp/grok-bot/<version>/`, verify the sha256 and unpack it without running it: `unsquashfs -o <squashfs offset>`, then extract `app.asar` into `app/` (`python3 -I tests/compare/docker/unpack.py <AppImage> <sha256> ai.tmp/grok-bot/<version>` does both). Add the version, hash and URL to `tests/compare/docker/desktop.lock`.
2. **Branch.** From an up-to-date `main`: `git switch -c feat/update-<version>`.
3. **What changed.** Run the comparison against the new release before touching the code: `make compare DESKTOP_VERSION=<version> DESKTOP_DIR=ai.tmp/grok-bot/<version>` (needs docker; `tests/compare/README.md`). Every difference in `tests/compare/out/<version>/report.md` that `known-diffs.json` does not list is behavior the release changed; a scenario that cannot run points to a changed protocol. Then diff the new bundle against the old one: `electron-main`, `local-exec-daemon`, `package.json`. Minified names change between builds, so compare by stable markers: proto typeNames and RPCs (`python3 -I scripts/extract-proto.py <out> <dist>/local-exec-daemon/main.cjs <dist>/electron-main/*.cjs` for both versions, then diff `<out>/all/`), string literals, headers, Hello/capabilities, the auth flow, limits and error texts. `node tests/compare/js/pure/reference.mjs <dist>` names the pure functions whose anchors no longer match: those changed too.
   Map every change to the module that owns it:

   | Desktop component (stable anchor) | Module |
   |---|---|
   | user-computer provider `[user-computer-provider]`: watch, poll, submit, keep-alive, Hello | `internal/service/channel` (`session`, `hello.go`) and its `credential`, `watch`, `admission`, `replies` |
   | credential issue and retry | `internal/service/channel/credential` |
   | frame codec, closing frames, unrecognized frames | `internal/pkg/frames` |
   | local-exec dispatcher, "No handler found for server message of type" | `internal/service/execution/localexec` (`dispatch.go`, `describe.go`) |
   | exec manager: exec IDs, heartbeats, throw/streamClose | `internal/service/execution/localexec/execstream` |
   | local-exec root check, "Path is outside the allowed local-exec root" | `internal/service/execution/localexec/pathroot` |
   | ShellCoreExecutor, BashState/ZshState, `__CURSOR_BASH_STATE_START__` | `internal/service/execution/localexec/shellsession` |
   | terminal files `<root>/terminals/<n>.txt` | `internal/service/execution/localexec/terminalfile`, `tool/background` |
   | LocalShellStreamExecutor, timeouts, backgrounding | `internal/service/execution/localexec/tool/shell` |
   | LocalBackgroundShellExecutor, BackgroundShellManager | `internal/service/execution/localexec/tool/background` |
   | LocalReadExecutor, streaming reader, ranges, `max_chars` | `internal/service/execution/localexec/tool/read`, `internal/pkg/textcodec` |
   | ls executor, ripgrep | `internal/service/execution/localexec/tool/ls` |
   | upload, download | `internal/service/execution/localexec/tool/transfer` |
   | AI tool discovery | `internal/service/execution/localexec/tool/discovery` |
   | local-use permission check, describes | `internal/service/execution/permission`, `localexec/describe.go` |
   | transport profiles, headers, checksum, compression, privacy | `internal/adapter/sandapi` |
   | PKCE login, token refresh | `internal/adapter/oauth`, `internal/service/account/tokens`, `internal/service/account/login` |
4. **Plan.** Write `ai.tmp/update-protocol/<version>/PLAN.md`: which changes affect our CLI (protocol, auth, exec/read/ls/upload/download, headers, version), what to do about each and how to verify it. List UI and desktop-only changes separately as not applicable.
5. **Implement.** Carry out the plan: bump `Version` (and `Version` in `internal/pkg/compattest`), update `api/proto` and run `make proto`, refresh `testdata/compat/<version>/` (fix the anchors in `tests/compare/js/pure/desktop.mjs` that no longer match, carry `known-diffs.json` over, then `make compare-record DESKTOP_VERSION=<version> DESKTOP_DIR=ai.tmp/grok-bot/<version>`), tests and code. `make lint test compare-golden` and `make proto-check` must pass.
6. **Review.** Re-check the implementation against the canon in the new binary: read the bundle code, not the plan, and go through the report of `make compare`: every known difference still needs its reason. Write `ai.tmp/update-protocol/<version>/REVIEW.md` with every discrepancy: its location in the bundle, its location in our code, severity (high/medium/low) and resolution.
7. **Fix.** Fix the high and medium discrepancies, rerun the checks and record in REVIEW.md what was fixed and what was deliberately left as is.

Finish with a short report: old→new version, key changes, check status and what remains. Do not push.
