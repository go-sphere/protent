package sqltime

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	want := time.Date(2026, 3, 4, 5, 6, 7, 123456000, time.UTC)
	for name, src := range map[string]any{
		"time":            want,
		"modernc":         "2026-03-04 05:06:07.123456 +0000 UTC",
		"modernc offset":  "2026-03-04 13:06:07.123456 +0800 CST",
		"unusual zone":    "2026-03-04 08:36:07.123456 +0330 +0330",
		"mattn":           "2026-03-04 05:06:07.123456+00:00",
		"RFC 3339":        "2026-03-04T05:06:07.123456Z",
		"bytes":           []byte("2026-03-04 05:06:07.123456 +0000 UTC"),
		"monotonic clock": "2026-03-04 05:06:07.123456 +0000 UTC m=+0.1",
	} {
		if got, err := Parse(src); err != nil || !got.Equal(want) {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	if got, err := Parse("2026-03-04 05:06:07"); err != nil || !got.Equal(want.Truncate(time.Second)) {
		t.Errorf("without a zone: %v, %v", got, err)
	}
	for _, src := range []any{"", "yesterday", "2026-13-01 00:00:00", int64(1)} {
		if got, err := Parse(src); err == nil {
			t.Errorf("Parse(%v) = %v", src, got)
		}
	}
}
