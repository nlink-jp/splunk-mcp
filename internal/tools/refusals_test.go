package tools

import (
	"encoding/json"
	"testing"

	"github.com/nlink-jp/mcptool/tooltest"
)

// Every refusal a tool makes before it reaches Splunk, answered whole: code,
// message and details. The client behind the server is nil, so a call that
// got past its checks would fail loudly instead of passing.
func TestRefusalsAreAnsweredWhole(t *testing.T) {
	for _, tc := range []struct{ tool, args, want string }{
		{"run_query", `{}`, `{"code":"missing_argument","message":"missing required argument \"spl\"","details":{"argument":"spl"}}`},
		{"run_query", `{"spl":""}`, `{"code":"invalid_arguments","message":"spl is required","details":{"argument":"spl"}}`},
		{"run_query", `{"spl":"   "}`, `{"code":"invalid_arguments","message":"spl is required","details":{"argument":"spl"}}`},
		{"start_query", `{"spl":"\t\n"}`, `{"code":"invalid_arguments","message":"spl is required","details":{"argument":"spl"}}`},
		{"check_job", `{"sid":" "}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"cancel_job", `{"sid":"\t"}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"get_results", `{"sid":"  "}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"run_saved_search", `{"name":" "}`, `{"code":"invalid_arguments","message":"name is required","details":{"argument":"name"}}`},
		{"run_query", `{"spl":"index=x","max_rows":-1}`, `{"code":"invalid_arguments","message":"max_rows must be >= 0 (0 means no cap)","details":{"argument":"max_rows"}}`},
		{"start_query", `{"spl":""}`, `{"code":"invalid_arguments","message":"spl is required","details":{"argument":"spl"}}`},
		{"check_job", `{}`, `{"code":"missing_argument","message":"missing required argument \"sid\"","details":{"argument":"sid"}}`},
		{"check_job", `{"sid":""}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"cancel_job", `{"sid":""}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"get_results", `{"sid":""}`, `{"code":"invalid_arguments","message":"sid is required","details":{"argument":"sid"}}`},
		{"get_results", `{"sid":"abc","offset":-1}`, `{"code":"invalid_arguments","message":"offset must be >= 0","details":{"argument":"offset"}}`},
		{"get_results", `{"sid":"abc","count":-1}`, `{"code":"invalid_arguments","message":"count must be >= 0 (0 = all remaining)","details":{"argument":"count"}}`},
		{"list_sourcetypes", `{"index":"a b"}`, `{"code":"invalid_arguments","message":"index must match ` + jsonInner(indexNamePattern.String()) + ` (got \"a b\")","details":{"argument":"index"}}`},
		{"list_sourcetypes", `{"max_rows":-1}`, `{"code":"invalid_arguments","message":"max_rows must be >= 0 (0 means no cap)","details":{"argument":"max_rows"}}`},
		{"run_saved_search", `{"name":""}`, `{"code":"invalid_arguments","message":"name is required","details":{"argument":"name"}}`},
		{"run_query", `{"spl":"index=x | delete"}`, `{"code":"unsafe_spl","message":"SPL contains blocked command \"delete\" (write/delete commands are rejected by default; allow it via [server] allow_commands in config if intentional)","details":{"blocked_command":"delete"}}`},
	} {
		text, isErr := callTool(t, tc.tool, tc.args)
		if !isErr || text != tc.want {
			t.Errorf("%s %s:\n got %s\nwant %s", tc.tool, tc.args, text, tc.want)
		}
	}
}

// jsonInner is s as it appears inside a JSON string, quotes left off.
func jsonInner(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// ADR-030 §7: the server against the three probe clients, and ADR-021 §10's
// schema contract (no tool returns a path).
func TestTheProbesAndTheSchemaContract(t *testing.T) {
	tooltest.ProbeMatrix(t, newTestServer)
	tooltest.SchemaContract(t, newTestServer(t), tooltest.Contract{})
}
