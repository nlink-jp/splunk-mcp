package tools

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A call cancelled before it starts its search starts none (server-migration
// §5): nothing reaches Splunk for a call the caller stopped waiting for.
func TestRunQuery_CancelledBeforeStartStartsNoSearch(t *testing.T) {
	f := &fakeSplunk{}
	d := newTestDeps(t, f, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.runQuery(ctx, argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"})); err == nil {
		t.Fatal("a cancelled run_query returned a result")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastSPL != "" {
		t.Errorf("a cancelled run_query started a search: %q", f.lastSPL)
	}
}

// A call cancelled while it waits ends with the cancellation, not with
// job_failed: the job did not fail, and it keeps running in Splunk, as after
// a wait timeout — nothing cancels it.
func TestRunQuery_CancelledWhileWaitingIsNotAFailedJob(t *testing.T) {
	for _, tc := range []struct {
		tool string
		call func(*deps, context.Context) error
	}{
		{"run_query", func(d *deps, ctx context.Context) error {
			_, err := d.runQuery(ctx, argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"}))
			return err
		}},
		{"run_saved_search", func(d *deps, ctx context.Context) error {
			_, err := d.runSavedSearch(ctx, argsOf[runSavedSearchArgs](t, map[string]any{"name": "nightly"}))
			return err
		}},
		{"list_sourcetypes", func(d *deps, ctx context.Context) error {
			_, err := d.listSourcetypes(ctx, argsOf[listSourcetypesArgs](t, map[string]any{}))
			return err
		}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			f := &fakeSplunk{neverDone: true, savedSearchName: "nightly"}
			d := newTestDeps(t, f, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			go func() { time.Sleep(30 * time.Millisecond); cancel() }()
			err := tc.call(d, ctx)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want the cancellation", err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.cancelCalls != 0 {
				t.Errorf("the job was cancelled %d times; it runs on", f.cancelCalls)
			}
		})
	}
}

// A call cancelled while it starts its search, reads a job's status or
// fetches results reports the cancellation, not a Splunk API failure.
func TestACancelledAPICallIsNotASplunkFailure(t *testing.T) {
	for _, tc := range []struct {
		tool string
		call func(*deps, context.Context) error
	}{
		{"run_query", func(d *deps, ctx context.Context) error {
			_, err := d.runQuery(ctx, argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"}))
			return err
		}},
		{"check_job", func(d *deps, ctx context.Context) error {
			_, err := d.checkJob(ctx, argsOf[sidArgs](t, map[string]any{"sid": "sid_test_1"}))
			return err
		}},
		{"list_indexes", func(d *deps, ctx context.Context) error {
			_, err := d.listIndexes(ctx)
			return err
		}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			d := newTestDeps(t, &fakeSplunk{}, nil)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := tc.call(d, ctx); !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want the cancellation", err)
			}
		})
	}
}

// A call cancelled at a later stage — its search started and done, its
// results being fetched — reports the cancellation, not a Splunk failure
// (server-migration §5: not only the first stage).
func TestACallCancelledWhileFetchingIsTheCancellation(t *testing.T) {
	for _, tc := range []struct {
		tool string
		call func(*deps, context.Context) error
	}{
		{"run_query", func(d *deps, ctx context.Context) error {
			_, err := d.runQuery(ctx, argsOf[runQueryArgs](t, map[string]any{"spl": "index=main"}))
			return err
		}},
		{"get_results", func(d *deps, ctx context.Context) error {
			_, err := d.getResults(ctx, argsOf[getResultsArgs](t, map[string]any{"sid": "sid_test_1"}))
			return err
		}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &fakeSplunk{rows: 3}
			f.beforeResults = func() {
				cancel()
				time.Sleep(50 * time.Millisecond) // the answer comes after the cancellation
			}
			d := newTestDeps(t, f, nil)
			if err := tc.call(d, ctx); !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want the cancellation", err)
			}
		})
	}
}
