// Package execution owns shared execution contracts without product state.
package execution

import "errors"

// Error text remains stable for existing HTTP projections; ownership is shared by cloud and machine execution.
var (
	ErrInvalidIntent     = errors.New("invalid task creation intent")
	ErrTargetUnavailable = errors.New("task execution target is unavailable")
)
