// Package id generates the identifiers that default_func and update_func name in the protos.
package id

import (
	"crypto/rand"
	"strconv"
	"sync/atomic"
	"time"
)

var last atomic.Int64

// Next returns an ID that is larger than those before it. With several
// processes, use a Snowflake generator, which adds the number of the node.
func Next() int64 {
	for {
		prev := last.Load()
		next := max(prev+1, time.Now().UnixMilli()<<10)
		if last.CompareAndSwap(prev, next) {
			return next
		}
	}
}

// OrderNo returns a number for customers, which starts with the date.
func OrderNo() string {
	return time.Now().UTC().Format("20060102") + strconv.FormatInt(Next(), 36)
}

// Session returns a random key.
func Session() string { return rand.Text() }

// Revision returns a value that no other version of a row has.
func Revision() string { return rand.Text() }
