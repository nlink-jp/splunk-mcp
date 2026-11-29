package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nlink-jp/mcptool"
)

var getUsageTool = mcptool.Tool{
	Name:        "get_usage",
	Description: "Full tool reference for splunk-mcp: workflow, result-delivery contract, and error-recovery table. Call this before your first query.",
	InputSchema: json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`),
}

func (d *deps) getUsage(ctx context.Context) (any, error) {
	host := d.cfg.Host
	if host == "" {
		host = "(not configured — set [splunk] host or SPLUNK_HOST)"
	}
	allow := "(none)"
	if len(d.cfg.AllowCommands) > 0 {
		allow = strings.Join(d.cfg.AllowCommands, ", ")
	}
	text := fmt.Sprintf(usageTemplate, host, d.cfg.MaxRows, allow)
	return mcptool.Text(text), nil
}

// usageTemplate is the get_usage document. Verb placeholders: host,
// max_rows, allow_commands.
const usageTemplate = `# splunk-mcp usage

Local MCP server for Splunk data analysis over the REST API. One server
instance connects to exactly one Splunk host — this instance talks to:
%s

Every search runs as an asynchronous Splunk job (never oneshot / preview
endpoints), so **total_rows is always the exact final count** and full
retrieval is guaranteed. There is no silent truncation.

## Tools

| Tool | Purpose |
|---|---|
| run_query | Run SPL, wait for completion, return exact count + results |
| start_query | Start SPL asynchronously, return SID immediately |
| check_job | Poll job state / result count by SID |
| get_results | Fetch results of a completed job (offset/count paging) |
| cancel_job | Cancel a running job |
| list_indexes | List visible event indexes (event counts, time bounds) |
| list_sourcetypes | List sourcetypes for an index/window (exact counts) |
| list_saved_searches | List saved searches with their SPL and schedule |
| run_saved_search | Dispatch a saved search under the run_query contract |
| get_usage | This document |

## Typical workflows

Discover the data first (recommended before writing SPL):
1. list_indexes -> pick an index
2. list_sourcetypes {"index": "main"} -> see what's in it
3. run_query with informed SPL

Quick analysis (completes within wait_seconds, default 300):
1. run_query {"spl": "index=main sourcetype=syslog | stats count by host"}

Saved searches:
1. list_saved_searches -> pick by name
2. run_saved_search {"name": "..."} (optionally override earliest_time /
   latest_time; alert actions are never triggered)

Long-running search:
1. start_query {"spl": "..."} -> sid
2. check_job {"sid": "..."} until is_done
3. get_results {"sid": "..."} (page with offset/count)

Large result sets:
- Results are returned in the response, up to max_rows (default %d; 0 means no
  cap). This server does not write them to a file: it cannot know your context
  window, and a runtime that needs a large response on disk already puts it
  there for you.
- Nothing is ever cut silently. When the cap drops rows the response carries
  truncated, omitted_rows, and an exact total_rows — the count is the product.
  The rows the cap leaves out are not fetched. If Splunk delivers fewer rows
  than it counted, the response says so in missing_rows and the note.
- To work through a set larger than you want in one answer, page with
  get_results offset/count, or narrow the search.

## Guard

Write/delete SPL commands (delete, collect, mcollect, meventcollect,
outputlookup, outputcsv, sendemail, runshellscript, script) are rejected with
code "unsafe_spl". Currently allowed via config: %s.
Read/analysis commands are unrestricted; Splunk RBAC remains the final
authority.

## Error recovery

| code | Meaning | Recovery |
|---|---|---|
| missing_argument | A required argument was not supplied; details.argument names it | Supply it |
| invalid_arguments | An argument name no tool declares (usually a typo; names match exactly, case included), one of the wrong JSON type, an empty or whitespace-only spl/sid/name, or a value out of range (max_rows, offset, count, index). details.argument names it. Nothing was sent to Splunk. | Fix that argument, e.g. unknown argument "max_rowz". Arguments are decoded strictly, so a misspelt max_rows is refused rather than ignored |
| internal_error | The server could not encode a result ("the result could not be encoded"), or failed in a way nothing classified — a defect, not the call | Report the message; retrying the same call is unlikely to help |
| unsafe_spl | Blocked write/delete command | Rework the SPL; allow_commands in config if truly intended |
| wait_timeout | run_query or run_saved_search hit wait_seconds (list_sourcetypes its own wait); the job is still running | Poll check_job with the returned sid; get_results when done; or cancel_job |
| job_not_done | get_results on an unfinished job | Poll check_job until is_done |
| job_not_found | SID expired (TTL) or wrong | Re-run the search; consider [server] job_ttl in config |
| job_failed | Splunk reported FAILED, or waiting on the job failed (run_query, run_saved_search, list_sourcetypes) | Read the message (get_results also puts error_messages in details); fix the SPL, or check_job the sid |
| saved_search_not_found | Unknown saved-search name | list_saved_searches for exact names (namespace-sensitive) |
| splunk_api_error | HTTP/auth/network failure | Check host, token validity, and network; details are in the message |

## Constraints worth knowing

- Completed jobs expire after their TTL (Splunk default is a few minutes;
  raise via [server] job_ttl). get_results after expiry returns job_not_found.
- Splunk enforces per-role concurrent-search quotas; many parallel jobs can
  exhaust them. Prefer sequential start_query batches.
- run_query blocks this server until done or wait_seconds; for anything
  potentially slow, use start_query so other tool calls stay responsive.
`
