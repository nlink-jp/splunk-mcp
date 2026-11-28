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
	if _, err := d.runQuery(ctx, mustJSON(t, map[string]any{"spl": "index=main"})); err == nil {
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
			_, err := d.runQuery(ctx, mustJSON(t, map[string]any{"spl": "index=main"}))
			return err
		}},
		{"run_saved_search", func(d *deps, ctx context.Context) error {
			_, err := d.runSavedSearch(ctx, mustJSON(t, map[string]any{"name": "nightly"}))
			return err
		}},
		{"list_sourcetypes", func(d *deps, ctx context.Context) error {
			_, err := d.listSourcetypes(ctx, mustJSON(t, map[string]any{}))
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
