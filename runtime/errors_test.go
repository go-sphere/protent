package runtime

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql/sqlgraph"
)

// stateError is an error of pgx or lib/pq.
type stateError string

func (e stateError) Error() string    { return "failed" }
func (e stateError) SQLState() string { return string(e) }

func TestErrorKinds(t *testing.T) {
	const (
		kindNone = iota
		kindUnknown
		kindUnique
		kindFK
		kindCheck
	)
	for _, tt := range []struct {
		err      error
		kind     int
		conflict bool
	}{
		{errors.New("Error 1062 (23000): Duplicate entry 'a' for key 'users.name'"), kindUnique, false},
		{errors.New("Error 1451 (23000): Cannot delete or update a parent row"), kindFK, false},
		{errors.New("Error 1452 (23000): Cannot add or update a child row"), kindFK, false},
		{errors.New("Error 3819 (HY000): Check constraint 'positive' is violated."), kindCheck, false},
		{errors.New("Error 4025 (23000): CONSTRAINT `positive` failed for `app`.`users`"), kindCheck, false},
		{errors.New("constraint failed: UNIQUE constraint failed: users.name (2067)"), kindUnique, false},
		{errors.New("constraint failed: FOREIGN KEY constraint failed (787)"), kindFK, false},
		{errors.New("constraint failed: CHECK constraint failed: positive (275)"), kindCheck, false},
		{stateError("23505"), kindUnique, false},
		{stateError("23503"), kindFK, false},
		{stateError("23001"), kindFK, false},
		{stateError("23514"), kindCheck, false},
		{stateError("23P01"), kindUnknown, false},
		{&sqlgraph.ConstraintError{}, kindUnknown, false},
		{errors.New("Error 1213 (40001): Deadlock found when trying to get lock"), kindNone, true},
		{errors.New("Error 1205 (HY000): Lock wait timeout exceeded"), kindNone, true},
		{errors.New("Error 1020 (HY000): Record has changed since last read"), kindNone, true},
		{errors.New("database is locked (5) (SQLITE_BUSY)"), kindNone, true},
		{stateError("40001"), kindNone, true},
		{stateError("40P01"), kindNone, true},
		{stateError("55P03"), kindNone, true},
		{stateError("42601"), kindNone, false},
		{errors.New("Error 1146 (42S02): Table 'app.users' doesn't exist"), kindNone, false},
	} {
		// Callers see it wrapped.
		if got := isConflict(fmt.Errorf("save: %w", tt.err)); got != tt.conflict {
			t.Errorf("isConflict(%v) = %t", tt.err, got)
		}
		err := wrapError("update", "users", tt.err)
		if got := protent.IsConstraintError(err); got != (tt.kind != kindNone) {
			t.Errorf("IsConstraintError(%v) = %t", err, got)
		}
		if got := protent.IsUniqueError(err); got != (tt.kind == kindUnique) {
			t.Errorf("IsUniqueError(%v) = %t", err, got)
		}
		if got := protent.IsForeignKeyError(err); got != (tt.kind == kindFK) {
			t.Errorf("IsForeignKeyError(%v) = %t", err, got)
		}
		if got := protent.IsCheckError(err); got != (tt.kind == kindCheck) {
			t.Errorf("IsCheckError(%v) = %t", err, got)
		}
		if want := "protent: update users: " + tt.err.Error(); err.Error() != want || !errors.Is(err, tt.err) {
			t.Errorf("wrapError = %q, want %q", err, want)
		}
	}
	if err := wrapError("update", "users", nil); err != nil {
		t.Errorf("wrapError(nil) = %v", err)
	}
}
