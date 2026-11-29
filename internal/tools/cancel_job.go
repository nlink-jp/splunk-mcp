package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/splunk-mcp/internal/toolerr"
)

var cancelJobTool = mcptool.Tool{
	Name:        "cancel_job",
	Description: "Cancel a running search job by SID.",
	InputSchema: json.RawMessage(`{
		"type": "object",
		"properties": {
			"sid": {"type": "string", "description": "Search job SID to cancel."}
		},
		"required": ["sid"],
		"additionalProperties": false
	}`),
}

func (d *deps) cancelJob(ctx context.Context, a sidArgs) (any, error) {
	if strings.TrimSpace(a.SID) == "" {
		return nil, mcptool.NewError(toolerr.CodeInvalidArguments, "sid is required").With("argument", "sid")
	}

	if err := d.client.CancelSearch(ctx, a.SID); err != nil {
		if isNotFound(err) {
			return nil, mcptool.Errorf(toolerr.CodeJobNotFound, "job %s not found (already expired or wrong SID)", a.SID).
				WithDetails(map[string]any{"sid": a.SID})
		}
		return nil, apiError("cancel job", err)
	}
	return map[string]any{"sid": a.SID, "cancelled": true}, nil
}
