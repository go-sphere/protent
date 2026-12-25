package runtime

import (
	"fmt"
	"strings"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql/sqlgraph"
)

// wrapError adds the operation and the table to an error of the driver.
func wrapError(op, table string, err error) error {
	if err == nil {
		return nil
	}
	wrapped := fmt.Errorf("protent: %s %s: %w", op, table, err)
	// Error 4025 is a check constraint of MariaDB, which sqlgraph does not know.
	if sqlgraph.IsConstraintError(err) || strings.Contains(err.Error(), "Error 4025") {
		return &protent.ConstraintError{Err: wrapped}
	}
	return wrapped
}
