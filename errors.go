package orm

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-sphere/orm/ent/dialect/sql/sqlgraph"
)

// ErrTxStarted is returned when a transaction is started inside another one.
var ErrTxStarted = errors.New("orm: a transaction is already started")

// NotFoundError is returned when an operation needs one row and there is none.
type NotFoundError struct {
	Table string
}

func (e *NotFoundError) Error() string { return "orm: " + e.Table + ": row not found" }

// NotSingularError is returned by Only and OnlyID when several rows match.
type NotSingularError struct {
	Table string
}

func (e *NotSingularError) Error() string { return "orm: " + e.Table + ": more than one row matches" }

// ConstraintError is returned when the database rejects a write because of a
// unique, foreign key or check constraint. It unwraps to the driver error.
type ConstraintError struct {
	err error
}

func (e *ConstraintError) Error() string { return e.err.Error() }

func (e *ConstraintError) Unwrap() error { return e.err }

// ValidationError is returned when a value or a field name is rejected before
// any statement runs.
type ValidationError struct {
	Table  string
	Column string // empty when the error is about the whole row
	Err    error
}

func (e *ValidationError) Error() string {
	if e.Column == "" {
		return fmt.Sprintf("orm: %s: %v", e.Table, e.Err)
	}
	return fmt.Sprintf("orm: %s.%s: %v", e.Table, e.Column, e.Err)
}

func (e *ValidationError) Unwrap() error { return e.Err }

// IsNotFound reports whether err is or wraps a *NotFoundError.
func IsNotFound(err error) bool {
	_, ok := errors.AsType[*NotFoundError](err)
	return ok
}

// IsNotSingular reports whether err is or wraps a *NotSingularError.
func IsNotSingular(err error) bool {
	_, ok := errors.AsType[*NotSingularError](err)
	return ok
}

// IsConstraintError reports whether err is or wraps a *ConstraintError.
func IsConstraintError(err error) bool {
	_, ok := errors.AsType[*ConstraintError](err)
	return ok
}

// IsValidationError reports whether err is or wraps a *ValidationError.
func IsValidationError(err error) bool {
	_, ok := errors.AsType[*ValidationError](err)
	return ok
}

// wrapError adds the operation and the table to an error of the driver.
func wrapError(op, table string, err error) error {
	if err == nil {
		return nil
	}
	wrapped := fmt.Errorf("orm: %s %s: %w", op, table, err)
	// Error 4025 is a check constraint of MariaDB, which sqlgraph does not know.
	if sqlgraph.IsConstraintError(err) || strings.Contains(err.Error(), "Error 4025") {
		return &ConstraintError{err: wrapped}
	}
	return wrapped
}
