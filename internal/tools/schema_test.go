package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"

	"github.com/nlink-jp/splunk-mcp/internal/config"
	"github.com/nlink-jp/splunk-mcp/internal/mcpserver"
	"github.com/nlink-jp/splunk-mcp/internal/transport"
)

// listedTool is one entry of a tools/list reply.
type listedTool struct {
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"inputSchema"`
}

// registeredTools drives a real tools/list through a server that Register
// populated, so what comes back is the production registry itself rather than
// a second copy of it.
//
// That distinction is the point: contract_test.go's allTools() is a
// hand-written list, and a tool added to Register but not to allTools() would
// be exempt from every assertion over there with nothing failing.
// TestContractToolListMatchesTheRegistry below pins the two together.
//
// A nil *client.Client is enough here — registration only records the
// descriptors, and tools/list never enters a handler.
func registeredTools(t *testing.T) []listedTool {
	t.Helper()
	cl := openServer(t, newTestServer)
	var out []listedTool
	for _, raw := range listTools(t, cl) {
		var lt listedTool
		if err := json.Unmarshal(raw, &lt); err != nil {
			t.Fatalf("decode tools/list entry %s: %v", raw, err)
		}
		out = append(out, lt)
	}
	return out
}

// newTestServer is the production registry on a server with a nil client.
func newTestServer(tr *transport.StdioTransport) *mcpserver.Server {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := mcpserver.New("splunk-mcp", "test", tr, logger)
	Register(srv, nil, config.Default(), logger)
	return srv
}

// TestEveryToolSchemaIsClosed is the arch test organization ADR-021 §10
// requires: every registered tool's input schema sets
// additionalProperties:false, so a client validating arguments against the
// schema refuses a mistyped parameter instead of sending it on.
//
// This covers the client half only. The server half — the decoder that refuses
// a typo a client forwarded anyway — is TestEveryToolRefusesAnUnknownArgument.
func TestEveryToolSchemaIsClosed(t *testing.T) {
	tools := registeredTools(t)
	// Vacuity guard: with an empty list every assertion below passes without
	// having examined anything.
	if len(tools) == 0 {
		t.Fatal("tools/list advertises no tools, so this test proves nothing")
	}
	for _, tl := range tools {
		var schema struct {
			Type                 string `json:"type"`
			AdditionalProperties *bool  `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tl.Schema, &schema); err != nil {
			t.Errorf("tool %q: input schema is not valid JSON: %v", tl.Name, err)
			continue
		}
		if schema.Type != "object" {
			t.Errorf("tool %q: schema type = %q, want object", tl.Name, schema.Type)
		}
		if schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			got := "absent"
			if schema.AdditionalProperties != nil {
				got = "true"
			}
			t.Errorf("tool %q: input schema does not set additionalProperties:false "+
				"(%s) — a validating client would pass an agent's mistyped argument "+
				"through unnoticed (organization ADR-021 §10)", tl.Name, got)
		}
	}
}

// TestContractToolListMatchesTheRegistry closes the divergence that made
// registeredTools necessary. contract_test.go asserts schema shape over a
// hand-written allTools(); if that list and Register disagree, the assertions
// there quietly cover the wrong set. Neither direction is allowed to drift.
func TestContractToolListMatchesTheRegistry(t *testing.T) {
	registered := map[string]bool{}
	for _, tl := range registeredTools(t) {
		registered[tl.Name] = true
	}
	if len(registered) == 0 {
		t.Fatal("the registry is empty, so this test proves nothing")
	}
	handWritten := map[string]bool{}
	for _, tl := range allTools() {
		handWritten[tl.name] = true
	}
	for name := range registered {
		if !handWritten[name] {
			t.Errorf("tool %q is registered but absent from contract_test.go's "+
				"allTools(): every assertion there skips it silently", name)
		}
	}
	for name := range handWritten {
		if !registered[name] {
			t.Errorf("contract_test.go's allTools() names %q, which Register does "+
				"not register", name)
		}
	}
}

// callTool drives one real tools/call through a server that Register
// populated, and returns the reply's content text and isError flag.
//
// The client is nil on purpose. Every handler decodes its arguments before it
// touches Splunk, so a call this test expects to be refused must come back as
// an error without ever reaching the client — and if that ordering is ever
// broken, the nil dereference says so loudly instead of the test quietly
// asserting the wrong thing. Only calls that must be refused go through here.
func callTool(t *testing.T, name, args string) (string, bool) {
	t.Helper()
	return callText(t, openServer(t, newTestServer), name, args)
}

// TestEveryToolRefusesAnUnknownArgument is the enforcing half of org ADR-021
// §4. It replaces TestParseArgsAcceptsUnknownFields, which pinned the
// opposite: that a typo reaching parseArgs was accepted and ignored. Closing
// that gap is the deliberate behaviour change that test said would be decided
// on its own, so the test it left behind is inverted here rather than kept
// beside its contradiction.
//
// The tool list comes from the registry, not from contract_test.go's
// hand-written allTools(): a tool added to Register but not to that list would
// otherwise be exempt from this assertion with nothing failing. Every
// registered tool is covered, including the argument-less ones, because
// "no arguments" means none rather than any.
func TestEveryToolRefusesAnUnknownArgument(t *testing.T) {
	tools := registeredTools(t)
	// Vacuity guard: with an empty list this test examines nothing.
	if len(tools) == 0 {
		t.Fatal("tools/list advertises no tools, so this test proves nothing")
	}
	for _, tl := range tools {
		t.Run(tl.Name, func(t *testing.T) {
			const field = "no_such_argument"
			text, isErr := callTool(t, tl.Name, `{"`+field+`":1}`)
			if !isErr {
				t.Fatalf("%s accepted an undeclared argument: %s", tl.Name, text)
			}
			// The message must name the offending field: a caller told only
			// "invalid arguments" has to re-read the schema to find its own
			// typo. Match the decoder's phrasing, not just the field name — a
			// message naming a required argument can contain it by coincidence.
			if want := `unknown field \"` + field + `\"`; !strings.Contains(text, want) {
				t.Errorf("%s: error does not name the offending argument: want %s, got %s", tl.Name, want, text)
			}
			if !strings.Contains(text, "invalid_arguments") {
				t.Errorf("%s: error does not carry the invalid_arguments code: %s", tl.Name, text)
			}
		})
	}
}

// A declared name spelt in another case is not the declared one: the schema
// is case-sensitive, encoding/json is not (org ADR-021 §4). Every registered
// tool that declares an argument, with its first property upper-cased.
func TestEveryToolRefusesADeclaredNameInAnotherCase(t *testing.T) {
	tools := registeredTools(t)
	checked := 0
	for _, tl := range tools {
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tl.Schema, &schema); err != nil || len(schema.Properties) == 0 {
			continue
		}
		var name string
		for n := range schema.Properties {
			if name == "" || n < name {
				name = n
			}
		}
		variant := strings.ToUpper(name)
		// null decodes into any type, so only the name can refuse it.
		text, isErr := callTool(t, tl.Name, `{"`+variant+`":null}`)
		if !isErr || !strings.Contains(text, `unknown field \"`+variant+`\"`) {
			t.Errorf("%s accepted %s for %s: %s", tl.Name, variant, name, text)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no tool declares an argument, so this test proves nothing")
	}
}

// argNames follows what the decode target declares: an explicit json name
// exactly; a field with no name (or ",omitempty") in any case, as
// encoding/json reads it; an embedded struct's fields; a map, anything.
func TestArgNamesFollowsTheTarget(t *testing.T) {
	type inner struct {
		Shared string `json:"shared"`
	}
	type target struct {
		inner
		Named   string `json:"named"`
		Untag   string
		Omit    string `json:",omitempty"`
		Skipped string `json:"-"`
	}
	ok := argNames(&target{})
	for name, want := range map[string]bool{
		"named": true, "Named": false, "shared": true,
		"untag": true, "Untag": true, "omit": true, "OMIT": true,
		"Skipped": false, "-": false, "other": false,
	} {
		if got := ok(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
	if !argNames(&map[string]any{})("anything") {
		t.Error("a map target must not refuse names")
	}
}

// TestMisspelledMaxRowsIsRefused is the specific case that made this change
// worth its breakage. max_rows is the caller's cap on a response, and the
// exact count is what this server exists to give: a dropped `max_rowz` left
// max_rows unset, so the call silently fell back to the configured default
// while reading as though the caller's number had been honoured.
func TestMisspelledMaxRowsIsRefused(t *testing.T) {
	text, isErr := callTool(t, "get_results", `{"sid":"abc","max_rowz":10}`)
	if !isErr {
		t.Fatalf("get_results accepted max_rowz: %s", text)
	}
	if !strings.Contains(text, `unknown field \"max_rowz\"`) {
		t.Errorf("error does not name max_rowz: %s", text)
	}
	// And the correct spelling still binds, which is what makes the rejection
	// above a fix rather than a wall.
	var a getResultsArgs
	if err := parseArgs(json.RawMessage(`{"sid":"abc","max_rows":10}`), &a); err != nil {
		t.Fatalf("the correct spelling was refused: %v", err)
	}
	if a.MaxRows == nil || *a.MaxRows != 10 {
		t.Fatalf("max_rows did not bind: %v", a.MaxRows)
	}
}

// TestMalformedArgumentsAreRefused pins the other half of the decode: a
// wrong-typed argument must be refused rather than left at its zero value,
// which would make the call run as though the argument had been absent.
func TestMalformedArgumentsAreRefused(t *testing.T) {
	cases := []struct {
		name string
		tool string
		args string
	}{
		{"number for string", "get_results", `{"sid":1}`},
		{"string for integer", "get_results", `{"sid":"abc","max_rows":"all"}`},
		{"number for string", "run_query", `{"spl":1}`},
		{"string for number", "run_query", `{"query":"search index=x","wait_seconds":"forever"}`},
	}
	for _, tc := range cases {
		t.Run(tc.tool+"/"+tc.name, func(t *testing.T) {
			text, isErr := callTool(t, tc.tool, tc.args)
			if !isErr {
				t.Fatalf("%s accepted malformed arguments: %s", tc.tool, text)
			}
			if !strings.Contains(text, "invalid arguments") {
				t.Errorf("%s: error is not a decode error: %s", tc.tool, text)
			}
		})
	}
}

// Arguments that are not an object never reach a handler: the protocol layer
// refuses them with -32602 (server-migration §4). This was the "array for
// object" case above while the server decoded the request itself.
func TestArgumentsThatAreNotAnObjectAreRefusedByTheProtocol(t *testing.T) {
	cl := openServer(t, newTestServer)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := cl.CallTool(ctx, "get_results", json.RawMessage(`["abc"]`), nil)
	var e *mcp.Error
	if !errors.As(err, &e) || e.Code != -32602 {
		t.Errorf("err = %v, want -32602", err)
	}
}

// TestOmittedArgumentsStillMeanNone pins the boundary of the change: strict
// decoding must not turn a legitimately argument-less call into an error.
// Checked at parseArgs, because a tool that gets past the decode goes on to
// call Splunk.
func TestOmittedArgumentsStillMeanNone(t *testing.T) {
	for _, args := range []string{``, `{}`, `null`} {
		if err := parseArgs(json.RawMessage(args), &struct{}{}); err != nil {
			t.Errorf("arguments %q were refused: %v", args, err)
		}
	}
}
