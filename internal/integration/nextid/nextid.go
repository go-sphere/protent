// Package nextid stands in for the ID generator of a project.
package nextid

import "sync/atomic"

var last atomic.Int64

func init() { last.Store(1000) }

// Trace returns a trace ID.
func Trace() string { return "trace" }

// Next returns a new ID.
func Next() int64 { return last.Add(1) }
