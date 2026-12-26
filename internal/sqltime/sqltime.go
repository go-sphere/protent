// Package sqltime reads the times that database drivers return.
package sqltime

import (
	stdsql "database/sql"
	"fmt"
	"strings"
	"time"
)

// layouts are the forms in which the drivers of SQLite store a time.
var layouts = []string{
	"2006-01-02 15:04:05.999999999 -0700", // modernc.org/sqlite, without the zone name
	"2006-01-02 15:04:05.999999999-07:00", // github.com/mattn/go-sqlite3
	time.RFC3339Nano,
	time.DateTime,
}

// Parse returns the time of a driver value, which is not nil. It also reads text:
// SQLite does not know that an expression such as MAX(created_at) is a time.
func Parse(src any) (time.Time, error) {
	var text string
	switch v := src.(type) {
	case []byte:
		text = string(v)
	case string:
		text = v
	default:
		var n stdsql.NullTime
		err := n.Scan(src)
		return n.Time, err
	}
	short := text
	if parts := strings.SplitN(text, " ", 4); len(parts) == 4 {
		// The name of the zone follows the offset. Not every name can be parsed.
		short = strings.Join(parts[:3], " ")
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, short); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time", text)
}
