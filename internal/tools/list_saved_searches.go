package tools

import (
	"context"
	"encoding/json"

	"github.com/nlink-jp/mcptool"
)

var listSavedSearchesTool = mcptool.Tool{
	Name: "list_saved_searches",
	Description: "List saved searches visible in the configured app/owner namespace, with their SPL " +
		"and schedule. Run one with run_saved_search.",
	InputSchema: json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`),
}

func (d *deps) listSavedSearches(ctx context.Context) (any, error) {
	searches, err := d.client.ListSavedSearches(ctx)
	if err != nil {
		return nil, apiError("list saved searches", err)
	}
	return map[string]any{
		"count":          len(searches),
		"saved_searches": searches,
	}, nil
}
