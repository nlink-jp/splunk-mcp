// Package tools implements the splunk-mcp MCP tools.
//
// Result-delivery contract (shared by run_query and get_results): rows come
// back in the response, capped by max_rows, and what the cap leaves out is
// counted in omitted_rows while total_rows stays exact. This server writes no
// result files: it cannot know the caller's context window, so file-ising a
// large response is the runtime's job (organization ADR-021). The
// exact count is the guarantee that survives — it is why this server exists.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/splunk-mcp/internal/client"
	"github.com/nlink-jp/splunk-mcp/internal/config"
	"github.com/nlink-jp/splunk-mcp/internal/spl"
	"github.com/nlink-jp/splunk-mcp/internal/toolerr"
)

// DefaultWaitSeconds is how long run_query waits for job completion before
// returning wait_timeout (the job keeps running server-side).
const DefaultWaitSeconds = 300.0

// deps carries shared dependencies into the tool handlers.
type deps struct {
	client *client.Client
	cfg    *config.Config
	logger *slog.Logger
}

// Register adds every splunk-mcp tool to the MCP server, in the order
// tools/list shows them. mcptool checks each schema against its argument
// struct (closed, the same names) and decodes the arguments before the tool
// runs (ADR-0002).
func Register(ms *mcptool.Server, c *client.Client, cfg *config.Config, logger *slog.Logger) error {
	d := &deps{client: c, cfg: cfg, logger: logger}
	for _, add := range []func() error{
		func() error { return mcptool.Add(ms, runQueryTool, d.runQuery) },
		func() error { return mcptool.Add(ms, startQueryTool, d.startQuery) },
		func() error { return mcptool.Add(ms, checkJobTool, d.checkJob) },
		func() error { return mcptool.Add(ms, getResultsTool, d.getResults) },
		func() error { return mcptool.Add(ms, cancelJobTool, d.cancelJob) },
		func() error { return mcptool.AddNoArgs(ms, listIndexesTool, d.listIndexes) },
		func() error { return mcptool.Add(ms, listSourcetypesTool, d.listSourcetypes) },
		func() error { return mcptool.AddNoArgs(ms, listSavedSearchesTool, d.listSavedSearches) },
		func() error { return mcptool.Add(ms, runSavedSearchTool, d.runSavedSearch) },
		func() error { return mcptool.AddNoArgs(ms, getUsageTool, d.getUsage) },
	} {
		if err := add(); err != nil {
			return err
		}
	}
	return nil
}

// checkGuard rejects SPL containing blocked destructive commands.
func (d *deps) checkGuard(query string) error {
	if blocked := spl.CheckSafe(query, d.cfg.AllowCommands); blocked != "" {
		return mcptool.Errorf(toolerr.CodeUnsafeSPL,
			"SPL contains blocked command %q (write/delete commands are rejected by default; allow it via [server] allow_commands in config if intentional)",
			blocked).
			WithDetails(map[string]any{"blocked_command": blocked})
	}
	return nil
}

// maxRows resolves the cap on rows returned for one call: the caller's own
// max_rows, else the configured default. 0 means no cap.
//
// The caller owns this number, because the caller is the only party that knows
// its context window — the reason this server stopped deciding for it by
// writing files (organization policy, 2026-09-06).
func (d *deps) maxRows(override *int) (int, error) {
	if override == nil {
		return d.cfg.MaxRows, nil
	}
	if *override < 0 {
		return 0, mcptool.NewError(toolerr.CodeInvalidArguments, "max_rows must be >= 0 (0 means no cap)").With("argument", "max_rows")
	}
	return *override, nil
}

// jobResult is the shared response shape of run_query and get_results.
type jobResult struct {
	SID          string            `json:"sid"`
	TotalRows    int               `json:"total_rows"`
	Offset       int               `json:"offset,omitempty"`
	ReturnedRows int               `json:"returned_rows"`
	Results      []json.RawMessage `json:"results,omitempty"`
	// Truncated and OmittedRows appear only when the cap dropped something.
	// Their presence is the signal; TotalRows stays exact either way, so a
	// capped answer is still an answer about the whole result set.
	Truncated   bool `json:"truncated,omitempty"`
	OmittedRows int  `json:"omitted_rows,omitempty"`
	// MissingRows appears only when Splunk delivered fewer rows than its
	// count promised for the window kept: those rows were neither returned
	// nor left out by the cap, and the note says so.
	MissingRows int    `json:"missing_rows,omitempty"`
	Note        string `json:"note,omitempty"`
}

// fetchCapped fetches the rows asked for — from offset, count of them (0 =
// all that remain) — but no more than maxRows (0 = no cap), and reports the
// cut.
//
// Everything that fits comes back inline; what the cap leaves out is counted
// and never fetched, so a large result costs the rows returned, not the rows
// found. This server writes no results to a file it chose: it cannot know the
// caller's context window, and a runtime that needs a large response on disk
// already puts it there (gem-agent ADR-0058). What is never allowed is a quiet
// cut — total_rows stays exact, omitted_rows is reckoned from it, and the cut
// is reported in the same result. A short delivery (fewer rows than Splunk
// counted) is reported as missing_rows, never as part of the cap; a long one
// is cut to what was kept.
func (d *deps) fetchCapped(ctx context.Context, sid string, offset, count, total, maxRows int) (jobResult, error) {
	asked := max(total-offset, 0)
	if count > 0 && count < asked {
		asked = count
	}
	keep := asked
	if maxRows > 0 && maxRows < asked {
		keep = maxRows
	}
	res := jobResult{SID: sid, TotalRows: total, Offset: offset}
	if keep > 0 {
		rows, err := d.client.FetchResults(ctx, sid, offset, keep, total)
		if err != nil {
			return jobResult{}, err
		}
		if len(rows) > keep {
			rows = rows[:keep] // the cap holds whatever the page carried
		}
		res.Results = rows
	}
	res.ReturnedRows = len(res.Results)
	var notes []string
	if keep < asked {
		res.Truncated = true
		res.OmittedRows = asked - keep
		notes = append(notes, fmt.Sprintf(
			"%d of the %d rows asked for were left out by max_rows (%d) and not fetched. total_rows is exact; page with get_results offset/count, or raise max_rows if your context can hold it.",
			res.OmittedRows, asked, maxRows))
	}
	if res.ReturnedRows < keep {
		res.MissingRows = keep - res.ReturnedRows
		notes = append(notes, fmt.Sprintf(
			"Splunk delivered %d of the %d rows it counted for this window; %d are missing (the job may have expired or been finalized early). check_job the sid, or run the search again.",
			res.ReturnedRows, keep, res.MissingRows))
	}
	res.Note = strings.Join(notes, " ")
	return res, nil
}
