package runtime

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sphere/protent"
)

// stateError is an error of pgx or lib/pq.
type stateError string

func (e stateError) Error() string    { return "failed" }
func (e stateError) SQLState() string { return string(e) }

func TestErrorKinds(t *testing.T) {
	for _, tt := range []struct {
		err                  error
		constraint, conflict bool
	}{
		{errors.New("Error 1062 (23000): Duplicate entry 'a' for key 'users.name'"), true, false},
		{errors.New("Error 1451 (23000): Cannot delete or update a parent row"), true, false},
		{errors.New("Error 1452 (23000): Cannot add or update a child row"), true, false},
		{errors.New("Error 3819 (HY000): Check constraint 'positive' is violated."), true, false},
		{errors.New("Error 4025 (23000): CONSTRAINT `positive` failed for `app`.`users`"), true, false},
		{errors.New("constraint failed: UNIQUE constraint failed: users.name (2067)"), true, false},
		{errors.New("constraint failed: FOREIGN KEY constraint failed (787)"), true, false},
		{errors.New("constraint failed: CHECK constraint failed: positive (275)"), true, false},
		{stateError("23505"), true, false},
		{stateError("23503"), true, false},
		{stateError("23514"), true, false},
		{stateError("23P01"), true, false},
		{errors.New("Error 1213 (40001): Deadlock found when trying to get lock"), false, true},
		{errors.New("Error 1205 (HY000): Lock wait timeout exceeded"), false, true},
		{errors.New("Error 1020 (HY000): Record has changed since last read"), false, true},
		{errors.New("database is locked (5) (SQLITE_BUSY)"), false, true},
		{stateError("40001"), false, true},
		{stateError("40P01"), false, true},
		{stateError("55P03"), false, true},
		{stateError("42601"), false, false},
		{errors.New("Error 1146 (42S02): Table 'app.users' doesn't exist"), false, false},
	} {
		// Callers see it wrapped.
		if got := isConflict(fmt.Errorf("save: %w", tt.err)); got != tt.conflict {
			t.Errorf("isConflict(%v) = %t", tt.err, got)
		}
		err := wrapError("update", "users", tt.err)
		if got := protent.IsConstraintError(err); got != tt.constraint {
			t.Errorf("IsConstraintError(%v) = %t", err, got)
		}
		if want := "protent: update users: " + tt.err.Error(); err.Error() != want || !errors.Is(err, tt.err) {
			t.Errorf("wrapError = %q, want %q", err, want)
		}
	}
	if err := wrapError("update", "users", nil); err != nil {
		t.Errorf("wrapError(nil) = %v", err)
	}
}
