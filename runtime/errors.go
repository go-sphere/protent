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
	if kind, ok := classifyConstraint(err); ok {
		return &protent.ConstraintError{Kind: kind, Err: wrapped}
	}
	return wrapped
}

func classifyConstraint(err error) (protent.ConstraintKind, bool) {
	if err == nil {
		return 0, false
	}
	switch sqlState(err) {
	case "23505":
		return protent.ConstraintUnique, true
	case "23503", "23001": // foreign key, restrict
		return protent.ConstraintForeignKey, true
	case "23514":
		return protent.ConstraintCheck, true
	case "23P01": // exclusion
		return protent.ConstraintUnknown, true
	}
	switch {
	case sqlgraph.IsUniqueConstraintError(err):
		return protent.ConstraintUnique, true
	case sqlgraph.IsForeignKeyConstraintError(err):
		return protent.ConstraintForeignKey, true
	case sqlgraph.IsCheckConstraintError(err) || strings.Contains(err.Error(), "Error 4025"):
		// Error 4025 is a check constraint of MariaDB, which sqlgraph does not know.
		return protent.ConstraintCheck, true
	case sqlgraph.IsConstraintError(err):
		return protent.ConstraintUnknown, true
	}
	return 0, false
}
