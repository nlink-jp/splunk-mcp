package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nlink-jp/mcptool"

	"github.com/nlink-jp/splunk-mcp/internal/client"
	"github.com/nlink-jp/splunk-mcp/internal/config"
	"github.com/nlink-jp/splunk-mcp/internal/toolerr"
)

// fakeSplunk is a minimal in-memory Splunk REST backend for one job.
type fakeSplunk struct {
	mu             sync.Mutex
	rows           int // total result rows the job "finds"
	pollsUntilDone int // status calls before isDone flips true
	neverDone      bool
	failed         bool
	failText       string

	// Discovery fixtures: entries served by /data/indexes and
	// /saved/searches; savedSearchName gates /dispatch (404 otherwise).
	indexes         []map[string]any
	savedSearches   []map[string]any
	savedSearchName string

	polls            int
	resultsCalls     int
	rowsServed       int // rows sent across every results page
	deliverOnly      int // > 0: results stop at this many rows though the status counts f.rows
	overServe        int // rows a results page carries beyond the count asked for
	cancelCalls      int
	dispatchCalls    int
	lastSPL          string
	lastDispatchName string
	lastDispatchForm map[string][]string
	sid              string
	// beforeResults, when set, runs as a results page is asked for: a test
	// cancels there, a later stage than the call's start.
	beforeResults func()
}

func (f *fakeSplunk) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/search/jobs"):
			_ = r.ParseForm()
			f.lastSPL = r.FormValue("search")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"sid": f.sid})

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dispatch"):
			parts := strings.Split(strings.TrimSuffix(r.URL.Path, "/dispatch"), "/")
			name := parts[len(parts)-1]
			if f.savedSearchName == "" || name != f.savedSearchName {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = r.ParseForm()
			f.dispatchCalls++
			f.lastDispatchName = name
			f.lastDispatchForm = r.Form
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"sid": f.sid})

		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/data/indexes"):
			_ = json.NewEncoder(w).Encode(map[string]any{"entry": f.indexes})

		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/saved/searches"):
			_ = json.NewEncoder(w).Encode(map[string]any{"entry": f.savedSearches})

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/control"):
			if !strings.Contains(r.URL.Path, f.sid) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.cancelCalls++
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/results"):
			if f.beforeResults != nil {
				f.beforeResults()
			}
			if !strings.Contains(r.URL.Path, f.sid) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.resultsCalls++
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			count, _ := strconv.Atoi(r.URL.Query().Get("count"))
			var rows []map[string]any
			limit := f.rows
			if f.deliverOnly > 0 {
				limit = f.deliverOnly
			}
			for i := offset; i < offset+count+f.overServe && i < limit; i++ {
				rows = append(rows, map[string]any{"n": i, "host": fmt.Sprintf("host%d", i%3)})
			}
			f.rowsServed += len(rows)
			_ = json.NewEncoder(w).Encode(map[string]any{"results": rows})

		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/search/jobs/"):
			if !strings.Contains(r.URL.Path, f.sid) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			f.polls++
			done := !f.neverDone && f.polls >= f.pollsUntilDone
			state := "RUNNING"
			msgs := []map[string]string{}
			if done {
				state = "DONE"
			}
			if f.failed {
				done, state = true, "FAILED"
				msgs = append(msgs, map[string]string{"type": "FATAL", "text": f.failText})
			}
			count := 0
			if done {
				count = f.rows
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"entry": []map[string]any{
					{"content": map[string]any{
						"isDone":        done,
						"dispatchState": state,
						"resultCount":   count,
						"messages":      msgs,
					}},
				},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

// newTestDeps wires deps against a fakeSplunk with a fast poll interval.
func newTestDeps(t *testing.T, f *fakeSplunk, mod func(*config.Config)) *deps {
	t.Helper()
	if f.sid == "" {
		f.sid = "sid_test_1"
	}
	if f.pollsUntilDone == 0 {
		f.pollsUntilDone = 1
	}
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)

	cfg := config.Default()
	cfg.Host = srv.URL
	cfg.Token = "tok"
	if mod != nil {
		mod(cfg)
	}
	c, err := client.New(cfg, nil)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	c.PollInterval = 2 * time.Millisecond
	return &deps{client: c, cfg: cfg, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// argsOf is a tool's arguments, given as a JSON object, decoded into its
// argument struct; a name the struct does not declare fails the test, as
// mcptool refuses it before the handler runs.
func argsOf[A any](t *testing.T, v map[string]any) A {
	t.Helper()
	var a A
	declared := map[string]bool{}
	rt := reflect.TypeOf(a)
	for i := 0; i < rt.NumField(); i++ {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		declared[name] = true
	}
	for name := range v {
		if !declared[name] {
			t.Fatalf("argsOf: %s declares no argument %q (names match exactly, as mcptool matches them)", rt.Name(), name)
		}
	}
	if err := json.Unmarshal(mustJSON(t, v), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func asToolErr(t *testing.T, err error) *mcptool.Error {
	t.Helper()
	var te *mcptool.Error
	if !errors.As(err, &te) {
		t.Fatalf("expected *mcptool.Error, got %T: %v", err, err)
	}
	return te
}

func TestRunQuery_Inline(t *testing.T) {
	f := &fakeSplunk{rows: 7, pollsUntilDone: 2}
	d := newTestDeps(t, f, nil)

	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{
		"spl": "index=main | stats count by host",
	}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if res.TotalRows != 7 || res.ReturnedRows != 7 {
		t.Errorf("TotalRows=%d ReturnedRows=%d, want 7/7", res.TotalRows, res.ReturnedRows)
	}
	if len(res.Results) != 7 {
		t.Errorf("inline results = %d rows", len(res.Results))
	}
	if res.Truncated || res.OmittedRows != 0 {
		t.Errorf("an uncapped result must not report truncation: %+v", res)
	}
	if !strings.HasPrefix(f.lastSPL, "search index=main") {
		t.Errorf("prepend not applied: %q", f.lastSPL)
	}
}

// A result larger than the cap comes back capped, counted, and honest about
// the total. This server no longer writes a file it chose: the caller's
// context window is the caller's to know (organization policy, 2026-09-06).
func TestRunQuery_CappedAndCounted(t *testing.T) {
	f := &fakeSplunk{rows: 12}
	d := newTestDeps(t, f, func(c *config.Config) { c.MaxRows = 5 })

	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if res.TotalRows != 12 {
		t.Errorf("TotalRows = %d, want the exact 12 even though rows were dropped", res.TotalRows)
	}
	if res.ReturnedRows != 5 || len(res.Results) != 5 {
		t.Errorf("returned %d rows (results %d), want 5", res.ReturnedRows, len(res.Results))
	}
	if !res.Truncated || res.OmittedRows != 7 {
		t.Errorf("truncated=%v omitted=%d, want true/7", res.Truncated, res.OmittedRows)
	}
	if res.Note == "" {
		t.Error("a capped result must say how to get the rest")
	}
}

// The cap is the caller's to set, because the caller is the one that knows
// what it can hold. 0 means no cap at all.
func TestRunQuery_PerCallMaxRows(t *testing.T) {
	f := &fakeSplunk{rows: 12}
	d := newTestDeps(t, f, func(c *config.Config) { c.MaxRows = 5 })

	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{
		"spl": "index=main", "max_rows": 0,
	}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if res.Truncated || len(res.Results) != 12 {
		t.Errorf("max_rows 0 must return everything, got %d rows truncated=%v", len(res.Results), res.Truncated)
	}
}

func TestRunQuery_GuardAllowlist(t *testing.T) {
	f := &fakeSplunk{rows: 1}
	d := newTestDeps(t, f, func(c *config.Config) { c.AllowCommands = []string{"collect"} })

	_, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{
		"spl": "index=main | collect index=summary",
	}))
	if err != nil {
		t.Fatalf("allowed command should pass: %v", err)
	}
}

func TestRunQuery_WaitTimeout(t *testing.T) {
	f := &fakeSplunk{neverDone: true}
	d := newTestDeps(t, f, nil)

	_, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{
		"spl":          "index=main",
		"wait_seconds": 0.02,
	}))
	te := asToolErr(t, err)
	if te.Code != toolerr.CodeWaitTimeout {
		t.Fatalf("code = %q, want wait_timeout", te.Code)
	}
	if te.Details["sid"] == "" {
		t.Error("details.sid missing — agent needs it to poll check_job")
	}
	// The job must NOT be cancelled on wait timeout; it keeps running.
	if f.cancelCalls != 0 {
		t.Errorf("cancel called %d times on wait timeout; want 0", f.cancelCalls)
	}
}

func TestRunQuery_JobFailed(t *testing.T) {
	f := &fakeSplunk{failed: true, failText: "Unknown search command 'frobnicate'."}
	d := newTestDeps(t, f, nil)

	_, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main | frobnicate"}))
	te := asToolErr(t, err)
	if te.Code != toolerr.CodeJobFailed {
		t.Fatalf("code = %q, want job_failed", te.Code)
	}
	if !strings.Contains(te.Message, "frobnicate") {
		t.Errorf("message should carry Splunk's FATAL text: %q", te.Message)
	}
}

// An empty spl reaching the handler is refused by name (a spl left out
// never reaches it: mcptool answers missing_argument; schema_test.go).
func TestRunQuery_EmptySPL(t *testing.T) {
	d := newTestDeps(t, &fakeSplunk{}, nil)
	_, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": ""}))
	if te := asToolErr(t, err); te.Code != toolerr.CodeInvalidArguments || te.Message != "spl is required" || te.Details["argument"] != "spl" {
		t.Fatalf("%+v, want invalid_arguments naming spl", te)
	}
}

func TestAsyncFlow_StartCheckResults(t *testing.T) {
	// Each of checkJob and getResults consumes one status poll, so the job
	// flips to done on the third status call: check(1) → getResults(2,
	// still running) → check(3, done).
	f := &fakeSplunk{rows: 3, pollsUntilDone: 3}
	d := newTestDeps(t, f, nil)
	ctx := context.Background()

	// start_query
	out, err := d.startQuery(ctx, argsOf[startQueryArgs](t, map[string]any{"spl": "index=main"}))
	if err != nil {
		t.Fatalf("startQuery: %v", err)
	}
	sid := out.(map[string]any)["sid"].(string)
	if sid == "" {
		t.Fatal("empty sid")
	}

	// check_job: first poll not done.
	out, err = d.checkJob(ctx, argsOf[sidArgs](t, map[string]any{"sid": sid}))
	if err != nil {
		t.Fatalf("checkJob: %v", err)
	}
	st := out.(map[string]any)
	if st["is_done"].(bool) {
		t.Fatal("job should not be done on first poll")
	}

	// get_results while running → job_not_done.
	_, err = d.getResults(ctx, argsOf[getResultsArgs](t, map[string]any{"sid": sid}))
	if te := asToolErr(t, err); te.Code != toolerr.CodeJobNotDone {
		t.Fatalf("code = %q, want job_not_done", te.Code)
	}

	// Second poll: done with final count.
	out, err = d.checkJob(ctx, argsOf[sidArgs](t, map[string]any{"sid": sid}))
	if err != nil {
		t.Fatalf("checkJob: %v", err)
	}
	st = out.(map[string]any)
	if !st["is_done"].(bool) || st["result_count"].(int) != 3 {
		t.Fatalf("unexpected final status: %v", st)
	}

	// get_results now succeeds.
	out, err = d.getResults(ctx, argsOf[getResultsArgs](t, map[string]any{"sid": sid}))
	if err != nil {
		t.Fatalf("getResults: %v", err)
	}
	res := out.(jobResult)
	if res.TotalRows != 3 || len(res.Results) != 3 {
		t.Errorf("TotalRows=%d inline=%d, want 3/3", res.TotalRows, len(res.Results))
	}
}

func TestGetResults_OffsetCount(t *testing.T) {
	f := &fakeSplunk{rows: 50}
	d := newTestDeps(t, f, nil)

	out, err := d.getResults(context.Background(), argsOf[getResultsArgs](t, map[string]any{
		"sid": "sid_test_1", "offset": 10, "count": 5,
	}))
	if err != nil {
		t.Fatalf("getResults: %v", err)
	}
	res := out.(jobResult)
	if res.TotalRows != 50 {
		t.Errorf("TotalRows = %d, want 50 (exact job total, not slice size)", res.TotalRows)
	}
	if res.Offset != 10 || res.ReturnedRows != 5 {
		t.Errorf("Offset=%d ReturnedRows=%d, want 10/5", res.Offset, res.ReturnedRows)
	}
	var first struct {
		N int `json:"n"`
	}
	_ = json.Unmarshal(res.Results[0], &first)
	if first.N != 10 {
		t.Errorf("first row n=%d, want 10", first.N)
	}
}

func TestGetResults_UnknownSID(t *testing.T) {
	d := newTestDeps(t, &fakeSplunk{rows: 1}, nil)
	_, err := d.getResults(context.Background(), argsOf[getResultsArgs](t, map[string]any{"sid": "nope"}))
	if te := asToolErr(t, err); te.Code != toolerr.CodeJobNotFound {
		t.Fatalf("code = %q, want job_not_found", te.Code)
	}
}

func TestCancelJob(t *testing.T) {
	f := &fakeSplunk{}
	d := newTestDeps(t, f, nil)

	out, err := d.cancelJob(context.Background(), argsOf[sidArgs](t, map[string]any{"sid": "sid_test_1"}))
	if err != nil {
		t.Fatalf("cancelJob: %v", err)
	}
	if !out.(map[string]any)["cancelled"].(bool) {
		t.Error("cancelled should be true")
	}
	if f.cancelCalls != 1 {
		t.Errorf("cancel endpoint called %d times, want 1", f.cancelCalls)
	}
}

func TestGetUsage(t *testing.T) {
	// The manual comes back as one plain-text block, not JSON.
	text, isErr := callText(t, openServer(t, newTestServer), "get_usage", `{}`)
	if isErr || !strings.HasPrefix(text, "# splunk-mcp usage\n") {
		t.Fatalf("get_usage: %.200s (isError=%v)", text, isErr)
	}
	for _, want := range []string{"run_query", "start_query", "check_job", "get_results", "cancel_job", "max_rows"} {
		if !strings.Contains(text, want) {
			t.Errorf("usage text missing %q", want)
		}
	}
}

// The cap stops the download: 120,000 rows found, max_rows 10, and only the
// 10 kept are fetched — in one page — while total_rows and omitted_rows stay
// exact. Before, every row was fetched (three 50,000-row pages) and all but
// ten thrown away.
func TestTheCapStopsTheDownload(t *testing.T) {
	f := &fakeSplunk{rows: 120_000}
	d := newTestDeps(t, f, nil)
	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main", "max_rows": 10}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if f.resultsCalls != 1 || f.rowsServed != 10 {
		t.Errorf("fetched %d rows in %d pages, want 10 in 1", f.rowsServed, f.resultsCalls)
	}
	if res.TotalRows != 120_000 || res.ReturnedRows != 10 || !res.Truncated || res.OmittedRows != 119_990 {
		t.Errorf("total %d returned %d truncated %v omitted %d", res.TotalRows, res.ReturnedRows, res.Truncated, res.OmittedRows)
	}
	if res.Note != "119990 of the 120000 rows asked for were left out by max_rows (10) and not fetched. total_rows is exact; page with get_results offset/count, or raise max_rows if your context can hold it." {
		t.Errorf("note = %q", res.Note)
	}
}

// get_results applies the same cap inside the window asked for: offset 100,
// count 50, max_rows 20 fetches rows 100-119 and counts the other 30.
func TestGetResultsCapsInsideTheWindow(t *testing.T) {
	f := &fakeSplunk{rows: 1000}
	d := newTestDeps(t, f, nil)
	f.mu.Lock()
	f.sid = "sid_test_1"
	f.mu.Unlock()
	out, err := d.getResults(context.Background(), argsOf[getResultsArgs](t, map[string]any{"sid": "sid_test_1", "offset": 100, "count": 50, "max_rows": 20}))
	if err != nil {
		t.Fatalf("getResults: %v", err)
	}
	res := out.(jobResult)
	if f.rowsServed != 20 || res.ReturnedRows != 20 || res.OmittedRows != 30 || res.Offset != 100 || res.TotalRows != 1000 {
		t.Errorf("served %d, returned %d, omitted %d, offset %d, total %d", f.rowsServed, res.ReturnedRows, res.OmittedRows, res.Offset, res.TotalRows)
	}
	var first map[string]any
	if json.Unmarshal(res.Results[0], &first) != nil || first["n"] != float64(100) {
		t.Errorf("first row %s, want n=100", res.Results[0])
	}
}

// A short delivery — Splunk counts 100 rows but sends 60 — is reported as
// missing_rows with its own note, never as rows the cap left out; with a cap
// too, each is counted for what it is.
func TestAShortDeliveryIsNamedNotHidden(t *testing.T) {
	f := &fakeSplunk{rows: 100, deliverOnly: 60}
	d := newTestDeps(t, f, func(c *config.Config) { c.MaxRows = 0 })
	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if res.TotalRows != 100 || res.ReturnedRows != 60 || res.Truncated || res.OmittedRows != 0 || res.MissingRows != 40 ||
		res.Note != "Splunk delivered 60 of the 100 rows it counted for this window; 40 are missing (the job may have expired or been finalized early). check_job the sid, or run the search again." {
		t.Errorf("%+v", res)
	}
	f2 := &fakeSplunk{rows: 100, deliverOnly: 60}
	d2 := newTestDeps(t, f2, nil)
	out, err = d2.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main", "max_rows": 80}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res = out.(jobResult)
	if res.ReturnedRows != 60 || !res.Truncated || res.OmittedRows != 20 || res.MissingRows != 20 {
		t.Errorf("capped and short: %+v", res)
	}
}

// A page that carries more rows than asked for is cut to what the cap keeps.
func TestALongPageIsCutToTheCap(t *testing.T) {
	f := &fakeSplunk{rows: 100, overServe: 10}
	d := newTestDeps(t, f, nil)
	out, err := d.runQuery(context.Background(), argsOf[runQueryArgs](t, map[string]any{"spl": "index=main", "max_rows": 10}))
	if err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	res := out.(jobResult)
	if res.ReturnedRows != 10 || len(res.Results) != 10 || res.OmittedRows != 90 || res.MissingRows != 0 {
		t.Errorf("%+v", res)
	}
}
