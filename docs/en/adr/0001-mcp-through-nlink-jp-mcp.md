# ADR-0001: The MCP protocol layer becomes nlink-jp/mcp — both eras

| Field | Value |
|-------|-------|
| Status | **Accepted** (2026-11-28) |
| Date | 2026-11-28 |
| Binds | splunk-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-030 (every MCP implementation speaks both eras and takes its protocol layer only from nlink-jp/mcp); issue nlink-jp/splunk-mcp#1 |

This is the repository's first ADR; earlier decisions live in the RFP (`docs/ja/splunk-mcp-rfp.ja.md`) and, for the
withdrawn result file, in organization ADR-021.

## Context

`internal/mcpserver`, `internal/transport` and `internal/jsonrpc` were a hand-written stdio MCP server, ported from
data-toolbox-mcp, fixed at 2024-11-05 and speaking the legacy era only (the `initialize` handshake), so a modern-only
client of the 2026-07-28 revision could not reach it. splunk-mcp belongs to family C (mcpserver; nlink-jp/mcp's
server-migration §1), whose reference implementation is data-toolbox-mcp (its ADR-0013). The re-measurement of the
real peers (2026-11-27, ADR-030 §7) is recorded in asn-lookup's ADR-0001: Claude Code 2.1.311, gem-agent and lagent
are all dual-era.

## Decision

> Decisions 1 (`mcpserver` keeps its shape), 2 (the transport), 3 (`Workers`, `QueueDepth`, the logger) and decision 4's item on signals (`signal.NotifyContext`) are superseded by ADR-0002: the server runs through `mcptool.New` and mcptool's `serve.Run` (which takes the signals too), and `internal/mcpserver` and `internal/transport` are gone. mcptool decodes the arguments; an argument error names the argument in `details.argument`, and an empty value is `invalid_arguments` (Splunk's failure codes stay). The options are mcptool's defaults with the repository's logger, the same values.

Follow the common policy (nlink-jp/mcp's `docs/en/server-migration.md`, v0.3.0), with these items for this
repository:

1. **The shape seen from outside stays (policy §2).** `mcpserver.New(name, version, transport, logger)`,
   `RegisterTool`, `Tool`, `ToolHandler`, `RawResult` and `ContentBlock` stay; nothing is added. `Serve(ctx)` calls
   `AddTool` in registration order, then `ToolServer.Serve`. Each handler's `(any, error)` becomes the same result as
   before (a `RawResult` verbatim, any other value one JSON text block, a `*toolerr.Error` its
   `{code, message, details}` JSON as an isError, any other error its text as an isError). The server sets no
   instructions, as before.
2. **Transport (policy §2)**: `transport.NewStdioTransport(in, out)` stays as the holder of the two streams (`In`,
   `Out`); its 1 MiB `bufio.Scanner` and read/write code go. `internal/jsonrpc`, used only by the protocol layer, goes.
3. **Options (policy §2)**: `Workers` 1 (calls were served one at a time, and the concurrent-search quota is Splunk's
   to spend), `QueueDepth` 256; the logger is the one `internal/logging` builds (without one, `New` logs Warn and
   above to stderr).
4. **Behaviour that changes (policy §4)**:
   - An unknown tool is -32602 instead of -32601; `ping` gets `{}` instead of -32601.
   - `tools/*` before initialize is -32602, and so are `arguments` that is not an object (an array reached the
     tool's decoder and was refused there as `invalid_arguments`).
   - A request with `"id":null` gets -32600 (it was silent, as a notification).
   - The line cap goes from 1 MiB to 16 MiB; a line over it gets -32600 and reading goes on (it stopped). A blank line
     is no longer answered (it got -32700).
   - A failed write to stdout stops the server (it was logged and reading went on).
   - A panic in a tool is answered -32603 and the server goes on (it ended the process).
   - The version moves from a fixed 2024-11-05 to legacy negotiation and the modern era.
   - SIGINT and SIGTERM (`signal.NotifyContext`) cancel the server's ctx, even mid-read: the running call is
     cancelled and `Serve` returns within the module's shutdown grace (5 s); it returns nil, so the caller's
     `context.Canceled` check goes.
5. **Cancellation (policy §5)**: `notifications/cancelled` cancels the call's ctx; the module sends no answer for a
   cancelled call. A call cancelled before its search starts starts none. A search already started is not cancelled
   in Splunk: it keeps running, as after `wait_timeout`, and `cancel_job` is what stops it — the same rule the
   server already had for a wait that ran out. A search cancelled while its creation was in flight may have been
   created without the call learning its SID; it runs to its end and expires with its TTL.
6. **Dependency**: `github.com/nlink-jp/mcp` is added.
7. **Version**: minor (v0.5.0).

## Defects found (fixed in their own fix commit)

- A call cancelled while `run_query`, `run_saved_search` or `list_sourcetypes` waited for its job ended as
  `job_failed` ("context canceled"), though the job had not failed and was still running. The cancellation now ends
  the call as itself (server-migration §5), with a test that fails without the fix.
- The other Splunk API calls — starting a search, dispatching a saved search, reading a job's status, fetching
  results, cancelling a job, listing — reported a cancellation as `splunk_api_error` ("…: context canceled"). They
  now map their error through `apiError`, which keeps a cancellation as itself. Tests cancel before the call and
  part-way through fetching results (`run_query`, `get_results`); both fail without it.
- `parseArgs` refused an undeclared argument but took a declared one spelt in another case (`MAX_ROWS` for
  `max_rows`), since encoding/json matches names case-insensitively (organization ADR-021 §4). It now refuses that by
  name too; a test walks every registered tool that declares an argument.
- `TestMalformedArgumentsAreRefused` sent `{"query":1}` to `run_query` as "a number for a string", but `query` is not
  a `run_query` argument (`spl` is), so the case passed as an unknown name and checked nothing about types. It sends
  `{"spl":1}` now.
- Six places (AGENTS.md, the Makefile, the tools package doc and three tests) cited an "ADR-0004" for the withdrawn
  result file; this repository had no ADRs. The decision is recorded in organization ADR-021, which they cite now.

## Consequences

- Modern-only clients reach it too; legacy clients are answered as before.
- Tests run through the module's `client` (`internal/mcpserver`, `internal/tools`, `cmd`). A test against the three
  probe clients was added. The `printf` smoke test in BUILD.md stays a stand-in for a client and writes the
  handshake itself; it is to be named in the ADR-030 §6 exemption request (issue nlink-jp/.github#2), which does not
  list it yet; the live suites call the tool
  handlers directly and are unchanged.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Drop `mcpserver` and register the tools on the module directly | Every tool's and test's registration would change; the thin layer leaves the tools unchanged |
| Cancel the Splunk job when a call is cancelled | A new behaviour beyond the migration, and it would contradict the rule the server keeps for `wait_timeout`; `cancel_job` is there for it |

## References

- Organization ADR-030, ADR-025, ADR-021 §4
- nlink-jp/mcp v0.3.0: `docs/en/server-migration.md`
- data-toolbox-mcp ADR-0013 (family C's reference implementation)
- asn-lookup ADR-0001 (the re-measured peers)
- Issue nlink-jp/splunk-mcp#1
