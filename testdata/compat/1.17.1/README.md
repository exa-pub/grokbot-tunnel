# Grok Bot 1.17.1 reference data

What the desktop client's Linux bundle does, for tests that need neither the
client nor Node. `make compare-record` regenerates all of it but the TLS
probe; `tests/compare/README.md` says how the comparison works.

`pure-functions.json` holds outputs of pure functions of the bundle: read
ranges, the streaming text reader the Linux read executor uses (including
`max_chars`), the choice between lossy UTF-8 and Latin-1 for invalid UTF-8,
the missing-setup discovery result, the titles of discovered items with
what is replaced in them (`discoveryTitles`, `commandTitles`), the simple
commands found in a shell command, whether the parser took it as parsed and
what an administrator's denylist says of it (`denylist`, with each command's
name and argument values), the other names a command is tried by
(`nameForms`, since 1.11; since 1.14 also behind quotes and escapes), the
terminal header, how the start of a
file is classified (`format`: UTF-16/UTF-32, binary, image; inputs that would
reach jschardet are left out), the size an image is scaled to (`imageFit`)
and the computer's name the client registers and greets with
(`computerNames`, since 1.9). Which desktop MCP operations the daemon parses
is compared by the scenarios `dispatch/desktop-mcp` and
`dispatch/desktop-mcp-parsed` instead: the daemon's zod cannot run outside
its module initializers.
`tests/compare/js/pure/reference.mjs` runs only these functions, in a `vm`
context, feeding the reader its 64 KiB file chunks from memory; the
application is not started. The denylist cases alone load a native module
of the client, its bash grammar, which needs the Node of the comparison
image. `symbols.json` lists the minified names the functions have in this
release.

`transcripts/` holds what the client's local-exec daemon answered to the
requests of the comparison scenarios (`tests/compare/scenarios`), one file a
scenario. For these the daemon itself ran, in a container without network,
against the fake backend of `tests/e2e/fakesand`, with the files and requests
of the scenario and nothing else. `known-diffs.json` lists where
grokbot-tunnel differs from these answers and why.

`tls-runtime-probe.json` compares, on loopback, the TLS ClientHello of the Go
transport with Node's `https.Agent` from the client's Electron runtime. It was
measured with 0.75.8; the 0.77.0, 0.78.1, 0.78.4 and 0.79.3 runtime executables
are byte-identical to it. 1.0.1 shipped a new runtime (Electron 43.8.4, Chrome
150, Node 24.22.1); 1.2.3 runs Electron 43.8.9 with the same Chrome
(150.0.7871.250) and Node (24.22.1), and the 1.3.0, 1.4.0, 1.6.0, 1.7.0,
1.9.0, 1.11.1, 1.14.0, 1.15.1, 1.16.0 and 1.17.1 executables are byte-identical to 1.2.3's. None has **been measured again
yet**: the file still describes Electron 42.11.16. The cipher suites,
supported groups and signature algorithms differ; TLS versions and ALPN match. Extension order is not
recorded, so this is not a JA3/JA4 fingerprint. The official executable cannot
run as Node, so the measurement used a copy with the RunAsNode fuse enabled:

```sh
ELECTRON_RUN_AS_NODE=1 go run ./tools/compattls --node /path/to/runtime
```
