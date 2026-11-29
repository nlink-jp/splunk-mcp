// Package toolerr holds the stable codes of splunk-mcp's tool errors. The
// error type itself is nlink-jp/mcptool's (mcptool.NewError, Errorf, With,
// WithDetails; organization ADR-031, ADR-0002): this package is the list of
// codes only, which stays with each server.
package toolerr

import "github.com/nlink-jp/mcptool"

// Stable error codes used across the tool implementations. Adding a new code
// is a no-op for older clients (they fall back to inspecting Message), but
// renaming an existing code is a breaking change.
const (
	CodeInvalidArguments    = mcptool.CodeInvalidArguments // mcptool's own, also answered by a tool's own argument checks
	CodeMissingArgument     = mcptool.CodeMissingArgument
	CodeSavedSearchNotFound = "saved_search_not_found"
	CodeUnsafeSPL           = "unsafe_spl"
	CodeSplunkAPI           = "splunk_api_error"
	CodeJobNotFound         = "job_not_found"
	CodeJobNotDone          = "job_not_done"
	CodeJobFailed           = "job_failed"
	CodeWaitTimeout         = "wait_timeout"
)
