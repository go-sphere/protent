package protent

import "time"

// Time returns t as Timestamp columns store it: in UTC and cut to
// microseconds. Hand-written selectors need it to compare with such a column.
func Time(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// Times is Time for a list, such as the values of an IN predicate.
func Times(ts ...time.Time) []time.Time {
	out := make([]time.Time, len(ts))
	for i, t := range ts {
		out[i] = Time(t)
	}
	return out
}
