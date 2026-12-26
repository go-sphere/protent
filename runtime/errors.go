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
	if isConstraint(err) {
		return &protent.ConstraintError{Err: wrapped}
	}
	return wrapped
}

func isConstraint(err error) bool {
	switch sqlState(err) {
	case "":
		// Error 4025 is a check constraint of MariaDB, which sqlgraph does not know.
		return sqlgraph.IsConstraintError(err) || strings.Contains(err.Error(), "Error 4025")
	case "23001", "23503", "23505", "23514", "23P01": // restrict, foreign key, unique, check, exclusion
		return true
	}
	return false
}
