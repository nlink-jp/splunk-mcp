# ADR-0002: The tool conventions come from nlink-jp/mcptool

| Item | Value |
|-------|-----|
| Status | **Accepted** (2026-11-29) |
| Date | 2026-11-29 |
| Binds | splunk-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | Organization ADR-031 (the MCP tool conventions live in one module, and servers stop copying them). Issue nlink-jp/splunk-mcp#2 |

> The Japanese text (`docs/ja/adr/0002-tool-conventions-through-mcptool.ja.md`) is the source; this is its translation.

## Context

ADR-0001 moved the protocol layer onto nlink-jp/mcp. The conventions above it stayed as copied from data-toolbox-mcp:
- `internal/mcpserver` (`New`, `RegisterTool`, `Tool`, `ToolHandler`, `RawResult`, `ContentBlock`, the mapping of results and errors)
- `internal/transport` (the holder of the streams)
- `parseArgs`, `argNames` (strict argument decoding)
- `internal/toolerr`'s `Error` type, `New`, `Newf`, `WithDetails`, `Is`
- the start-up hook (`notifyContext`)
- the three probes and the client-over-a-pipe tests

splunk-mcp is family C in mcptool's migration policy (reference: data-toolbox-mcp's ADR-0014), with no job manager and no work_dir.

## Decision

Follow mcptool's migration policy (`docs/en/migration.md`, up to v0.1.6). The items that apply here:

1. **Registering the tools (policy §2.1)**:
   - The tool descriptors become `mcptool.Tool` (name, description, hand-written schema: the fields they have today). `tools.Register(ms, …)` registers them in order with `mcptool.Add` (tools with an argument struct) and `AddNoArgs` (`list_indexes`, `list_saved_searches`, `get_usage`). The schemas are closed already. The schemas' and the structs' sets of names matched (registration checks this).
   - A handler receives its decoded argument struct (`func (d *deps) runQuery(ctx, a runQueryArgs)`); the three that read no arguments receive none.
   - `internal/mcpserver`, `internal/transport`, `parseArgs` and `argNames` go.
2. **The error type (policy §1)**: `internal/toolerr` becomes a package of code constants only (`CodeInvalidArguments` and `CodeMissingArgument` name mcptool's constants). Errors are built with `mcptool.NewError`, `Errorf`, `With` and `WithDetails`.
3. **Handlers and errors (policy §2.2)**: the argument-error codes are `invalid_arguments` and `missing_argument` already. The names, and how an empty value is answered, change.

| Failure | Today | From now | details |
|---|---|---|---|
| `spl`, `sid` or `name` left out or `null` | `missing_argument` ("spl is required" and the like) | `missing_argument` (mcptool's `missing required argument "…"`) | `argument: <name>` (none today) |
| `spl`, `sid` or `name` empty | `missing_argument` | `invalid_arguments` (today's message) | `argument: <name>` |
| A negative `max_rows`, `offset` or `count`; a malformed `index` | `invalid_arguments` | `invalid_arguments` (today's message) | `argument: <name>` (none today) |
| An unknown name, a wrong type | `invalid_arguments` (`invalid arguments: json: unknown field "…"` and the like) | `invalid_arguments` (mcptool's `unknown argument "…"` / `argument "…" must be …`) | `argument: <name>` (none today) |
| `unsafe_spl` and Splunk's failures (`splunk_api_error`, `job_not_found`, `job_not_done`, `job_failed`, `wait_timeout`, `saved_search_not_found`) | unchanged | unchanged | unchanged |
| The result cannot be encoded | JSON-RPC error -32603 | `internal_error` (mcptool) | — |
| An error with no code | a plain-text isError without a code | mcptool's `internal_error` as JSON | — |

   - An empty value is an argument error found inside the handler, so it is `invalid_arguments`, as policy §2.2 says; only an argument left out (or `null`) is `missing_argument`.
   - `get_usage` returns plain text, as before (`mcptool.Text`), the text built from the configuration as today.
4. **Serving (policy §2.3)**: `serve` builds the server with `mcptool.New`, registers with `tools.Register` and runs it with `serve.Run` (the streams are `serveStdin` and `serveStdout`, which tests replace). The signal test uses the `serve.NotifyContext` hook. The log is, as before, the slog the repository's `internal/logging` builds, passed in `mcptool.Options{Logger}`. mcptool's default options (`Workers` 1, `QueueDepth` 256) are the values used until now (ADR-0001 decision 3). No instructions are sent, as before. Cancellation (ADR-0001 decision 5) does not change.
5. **The response budget**: the `max_rows`, `omitted_rows` and `total_rows` contract stays in the repository, unchanged (out of scope, policy §1).
6. **Tests (policy §5)**:
   - The tool tests sit on `tooltest` (`openServer` is `tooltest.Open`). A test that calls a handler directly passes its argument struct (`argsOf[T]`).
   - One `tooltest.ProbeMatrix`, and one `tooltest.SchemaContract` (no tool returns a path).
   - The 20 refusals made before anything reaches Splunk (missing, empty or whitespace-only, range, `index`, `unsafe_spl`) are compared whole at the MCP level (code, message, details). Every mutant that renames an argument fails (10 sites). An unknown name and a name in another case are compared whole for every tool.
   - A test holds the manual's recovery table to every code a tool can return (read from `internal/toolerr`'s source).
   - So is that `get_usage` arrives as plain text, that `tools/list` keeps the registration order, that `serve` sets no `Workers` or `QueueDepth` (mcptool's defaults stand), and that mcptool's warnings reach the repository's logger.
   - Before and after are compared with `mcpsnap` v0.1.6 (before: v0.5.0 built from its tag, configured for a closed loopback port and no token; every call it sends is refused while its arguments are read, so nothing reaches Splunk).
7. **Dependency**: add `github.com/nlink-jp/mcptool` v0.1.5 or later (the floor is v0.1.1; ADR-031 §3). `github.com/nlink-jp/mcp` becomes v0.4.0 (mcptool requires it).
8. **Version**: a minor bump (v0.6.0).

## What changes outside (from mcptool's detailed design §5.1)

- `<`, `>` and `&` arrive unescaped: as they are, not as `\u003c`, `\u003e`, `\u0026`. The values are the same. Specifically: result rows (Splunk's `_raw` and other log text; a `json.RawMessage` was escaped too until now), a saved search's SPL (`list_saved_searches`'s `search`), `check_job`'s `error_messages`, the manual (`get_usage`; the `>` of its `->` was escaped until now), and error texts (Splunk's error bodies, the messages that quote the caller's SPL or names, mcptool's `unknown argument "…"`). Values were on one line already.
- Argument errors carry `details.argument`; an empty value is `invalid_arguments`; an unknown name, a wrong type and a missing required argument are worded as in 3 above.
- A result that cannot be encoded is an `internal_error` result instead of a JSON-RPC error; an error with no code is `internal_error` JSON instead of plain text.
- With several problems in one call, the first one reported may change (unknown → missing → type).
- The manual's (`get_usage`) recovery table is rewritten with the codes above and gains an `internal_error` row.

These changes are one commit: all of them follow from replacing the shell with mcptool and none can be had apart from the others.

## Defects found (closed by the migration)

- An error with no code came back as unstructured plain text, against the repository's rule that errors are structured. It is `internal_error` JSON.
- A result that could not be encoded was answered with a JSON-RPC error rather than a tool result. It is an `internal_error` result (unreachable in tests: the tools' types cannot fail to encode).
- Nothing held the manual's recovery table to the codes a tool can return. A test does; the table's `wait_timeout` and `job_failed` rows were corrected to the tools that return them and what they carry.
- A `spl` of only whitespace passed the empty check and started a bare `search` (the default indexes and time range in full). `spl`, `sid` and `name` made of whitespace are refused as empty (the `fix(tools)` commit "a spl, sid or name of only whitespace is refused").
- A result cut by `max_rows` fetched every row before the cut (120,000 rows in three 50,000-row pages to return 10; measured by the independent review). It fetches only the rows kept, and `omitted_rows` is reckoned from `total_rows` and the window asked for (the owner's decision to fix it in this version; the `fix(tools)` commit "a capped result fetches only the rows it keeps"). A delivery short of Splunk's count is reported as `missing_rows` and in the note, never counted as rows the cap left out (nor passed over in silence when there is no cap); a long one is cut to the cap.

## Consequences

- `internal/tools` keeps only the tools, their checks and the response cut; `internal/toolerr` only the list of codes.
- A defect in the conventions is fixed once in mcptool and arrives when the floor is raised.

## Alternatives considered

| Option | Why not |
|---|---|
| Keep `internal/mcpserver` and call mcptool inside it | The copy stays, and ADR-031 §6's check (no `ToolServer` built outside mcptool) fails |
| Keep answering an empty value with `missing_argument` | Under policy §2.2 an error found inside the handler (an empty string) is `invalid_arguments`. Keeping `missing_argument` for an argument left out only lets a caller tell "forgot it" from "its content is wrong" |

## References

- Organization ADR-031, ADR-030, ADR-021 §4
- nlink-jp/mcptool v0.1.6: `docs/en/migration.md`, `docs/en/design.md` §5.1
- ADR-0001, data-toolbox-mcp's ADR-0014
- Issue nlink-jp/splunk-mcp#2
