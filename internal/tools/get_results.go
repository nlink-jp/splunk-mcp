package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/splunk-mcp/internal/toolerr"
)

var getResultsTool = mcptool.Tool{
	Name: "get_results",
	Description: "Fetch results of a completed job. Defaults to all rows; use offset/count to page. " +
		"The fetched slice is capped by max_rows the same way run_query's is.",
	InputSchema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"sid": {"type": "string", "description": "Search job SID."},
			"offset": {"type": "integer", "description": "First row to fetch (default 0)."},
			"count": {"type": "integer", "description": "Rows to fetch from offset (default 0 = all remaining)."},
			"max_rows": {"type": "integer", "description": "Cap on rows returned by this call (default from config, 50000; 0 means no cap). Rows beyond it are dropped from the response and counted in omitted_rows \u2014 total_rows stays exact. Set it to what your context can hold."}
		},
		"required": ["sid"],
		"additionalProperties": false
	}`),
}

type getResultsArgs struct {
	SID     string `json:"sid"`
	Offset  int    `json:"offset"`
	Count   int    `json:"count"`
	MaxRows *int   `json:"max_rows"`
}

func (d *deps) getResults(ctx context.Context, a getResultsArgs) (any, error) {
	if strings.TrimSpace(a.SID) == "" {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "sid is required").With("argument", "sid")
	}
	if a.Offset < 0 {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "offset must be >= 0").With("argument", "offset")
	}
	if a.Count < 0 {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "count must be >= 0 (0 = all remaining)").With("argument", "count")
	}
	maxRows, err := d.maxRows(a.MaxRows)
	if err != nil {
		return nil, err
	}

	status, err := d.client.GetJobStatus(ctx, a.SID)
	if err != nil {
		if isNotFound(err) {
			return nil, mcptool.Errorf(toolerr.CodeJobNotFound, "job %s not found (expired TTL or wrong SID)", a.SID).
				WithDetails(map[string]any{"sid": a.SID})
		}
		return nil, apiError("job status", err)
	}
	if !status.IsDone {
		return nil, mcptool.Errorf(toolerr.CodeJobNotDone,
			"job %s is %s; wait for is_done via check_job before fetching results", a.SID, status.DispatchState).
			WithDetails(map[string]any{"sid": a.SID, "dispatch_state": status.DispatchState})
	}
	if status.DispatchState == "FAILED" {
		msgs := status.FailureMessages()
		return nil, mcptool.Errorf(toolerr.CodeJobFailed, "job %s failed", a.SID).
			WithDetails(map[string]any{"sid": a.SID, "error_messages": msgs})
	}

	// FetchResults clamps count to what remains past offset (0 = all of it).
	total := status.ResultCount
	rows, err := d.client.FetchResults(ctx, a.SID, a.Offset, a.Count, total)
	if err != nil {
		return nil, apiError("fetch results", err)
	}
	return d.shapeResults(a.SID, rows, total, a.Offset, maxRows), nil
}
