# AGENTS.md — splunk-mcp

## Project summary

Local MCP server exposing Splunk search over the REST API. Replaces Splunk's
official MCP Server app, whose oneshot + 60 s timeout + `| head` injection
makes row counts unstable. Every search runs as an asynchronous Splunk job
(create → poll `DONE` → exact `resultCount` → paged retrieval), so counts
are always exact. Rows come back in the response under an explicit `max_rows`
cap, and what the cap drops is counted (`truncated`, `omitted_rows`) rather
than quietly cut — this server writes no result files (organization ADR-021).

One server instance = one Splunk host (config-path switching, no profile
mechanism). RFP: `docs/ja/splunk-mcp-rfp.ja.md`.

## Build & test

```bash
make build             # → dist/splunk-mcp  (never `go build` directly — pollutes repo root)
make test              # go test ./...  (unit; mock Splunk, no container)
make test-linux        # same suite on Linux (container)
make vet               # go vet ./...
make check             # vet + test + build
make integration-test  # Podman splunk/splunk:9.4 container + `-tags integration` live E2E
make splunk-down       # tear down the container (name `splunk-test`, shared with splunk-cli)
make vuln            # govulncheck over the build; `make package` runs it first and stops on a finding
make verify-release  # gate: notarized, fresh, runs at this version, clean linux archives (run before upload)
```

`--version` must keep answering (homebrew formula test depends on it);
version is injected via `-ldflags -X github.com/nlink-jp/splunk-mcp/cmd.Version`.

## Structure

```
main.go                    Entry point — calls cmd.Execute()
cmd/
  root.go                  Cobra root; default action = serve; --config flag
  serve.go                 Config resolution, wiring, stdio serve loop
  version.go               Version subcommand + --version flag
internal/
  toolerr/                 The stable codes of the tool errors; the type is mcptool.Error (ADR-0002)
  logging/                 slog setup + startup log rotation              [ported: data-toolbox-mcp]
  config/                  TOML [splunk]+[server] config, env overrides   [ported: splunk-cli, extended]
  spl/                     prepend modes (auto|pipe-only|off) + destructive-command guard
  client/                  Splunk REST client (jobs v1 endpoints)         [ported: splunk-cli, slog + TTL + raw rows]
                           + discovery.go (indexes / saved-search listing, dispatch)
  tools/                   The 10 MCP tools + the max_rows cap and its accounting
config.example.toml        Template config (one file per Splunk host)
```

## Key decisions & gotchas

- **v1 job endpoints** (`services/search/jobs`), not `search/v2/...` —
  proven by splunk-cli against real Splunk; no 9.x-only constraint.
  (Deviation from the RFP draft, recorded in RFP §7.)
- **Never write to stdout** except JSON-RPC responses — logs go to stderr /
  log file via slog. Ported client code was changed from fmt.Fprintf(stderr)
  to slog for this reason.
- **Only the rows kept are fetched** (`fetchCapped`): at most `max_rows` of
  the window asked for; `omitted_rows` is reckoned from `total_rows`, so the
  counts stay exact without downloading what the cap leaves out. Until
  v0.6.0 every row was fetched and then cut. `returned_rows` below what was
  kept means Splunk delivered fewer rows than its count promised.
- **run_query wait_timeout does NOT cancel the job** — the SID in the error
  details lets the agent continue with check_job / get_results.
- The guard splits on `|` without quote-parsing — quoted text containing
  `| delete` false-positives (safe side, documented in guard_test).
- `FetchResults` advances by `len(page)`, not the requested page size, so a
  server-side `limits.conf` cap smaller than our 50k page still terminates.
- Tests use `Client.PollInterval` (default 2 s) shortened to ms; fakeSplunk
  in `internal/tools/integration_test.go` counts status polls — each
  checkJob/getResults call consumes one.
- Live E2E (`client_integration_test.go`, `tools_integration_test.go`,
  `//go:build integration`) skips unless SPLUNK_HOST/SPLUNK_TOKEN are set;
  `make integration-test` provisions them from the container. Harness ported
  from splunk-cli (`scripts/splunk-up.sh` / `splunk-down.sh`); details in
  BUILD.md.
- Calls run one at a time (mcptool's default of one worker; `serve.go` sets
  no `Workers` of its own and `serve_options_test.go` holds that), so a long run_query holds the
  ones behind it; get_usage steers agents to start_query for anything slow.
  `notifications/cancelled` cancels the call (it gets no answer): a search
  not yet started is not started, one already started keeps running in
  Splunk as after wait_timeout, and the call ends with the cancellation, not
  `job_failed` (`internal/tools/cancel_test.go`).
- **The MCP protocol is nlink-jp/mcp's and the tool conventions are
  nlink-jp/mcptool's** (ADR-0001, ADR-0002; organization ADR-030, ADR-031).
  Nothing here handles `initialize` or `server/discover`, or decodes
  arguments: `tools.Register` adds each `mcptool.Tool` with `mcptool.Add`
  (over its argument struct) or `AddNoArgs`, and `serve` runs the server with
  `serve.Run`. Tests open it through `tooltest` (`openServer` in
  `internal/tools`), with `ProbeMatrix` and `SchemaContract`. An unknown
  tool, `tools/*` before initialize and `arguments` that is not an object
  are -32602 — the module's rules. BUILD.md's printf smoke test is a
  stand-in for a client and writes the handshake itself.
- mcptool refuses a declared name spelt in another case, an unknown name, a
  wrong type and a missing required argument by itself, naming it in
  `details.argument`; `TestEveryToolRefusesADeclaredNameInAnotherCase` walks
  every registered tool. A check inside a handler names its argument with
  `.With("argument", …)` — an empty or whitespace-only `spl`/`sid`/`name` is `invalid_arguments`,
  not `missing_argument` (that is for an argument left out).
- list_sourcetypes interpolates the index arg into SPL — it is validated
  against `^[A-Za-z0-9_*-]+$` so injection is impossible; widen with care.
- run_saved_search always sends `trigger_actions=0` (an analysis tool must
  never fire alert actions) and escapes the name with url.PathEscape —
  url.JoinPath would treat an embedded "/" as a path separator.
- **Every tool schema sets `additionalProperties: false`** (organization
  ADR-021 §10). The schemas here are ten separate JSON literals with no
  shared builder, so a new tool must add the key by hand —
  `TestEveryToolSchemaIsClosed` (`internal/tools/schema_test.go`) is what
  catches the omission, and it reads the schemas off a real `tools/list`
  driven through `Register`, not from the literals.
- **The server side enforces it too.** mcptool decodes every tool's
  arguments before the handler runs — including `list_indexes`,
  `list_saved_searches` and `get_usage`, which take none (`AddNoArgs`),
  because "none" means none rather than any. **A call carrying an argument a
  tool does not declare fails, naming it, instead of being silently ignored**
  (ADR-021 §4): a misspelled `max_rows` used to fall back to the config
  default while looking like it took effect, which undercut the exact-count
  guarantee this server exists for. Do not add a compatibility shim: an
  argument name no tool declares has never meant anything.
- **Every handler decodes before it touches Splunk, and a test depends on it.**
  `callTool` in `schema_test.go` drives real `tools/call` requests through a
  server registered with a **nil** client, so a call that must be refused has
  to come back as an error without reaching Splunk. If that ordering is ever
  broken the nil dereference panics, which is the intent — put a new
  handler's own checks before its first client call. `refusals_test.go`
  answers every such refusal whole.
- **`contract_test.go`'s `allTools()` is a hand-written copy of the registry.**
  A tool registered in `tools.go` but missing from that list is exempt from
  every assertion in `contract_test.go` with nothing failing.
  `TestContractToolListMatchesTheRegistry` now pins the two together in both
  directions; prefer deriving from `registeredTools` for any new list-walking
  test rather than extending `allTools()`.

## Release

Follow the org 12-step release process (CONVENTIONS.md). Before release:
real-data E2E against a live Splunk instance is mandatory (RFP Phase 3).
