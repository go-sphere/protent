package protent_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sphere/protent"
)

func TestErrors(t *testing.T) {
	cause := errors.New("cause")
	is := map[string]func(error) bool{
		"IsNotFound":        protent.IsNotFound,
		"IsNotSingular":     protent.IsNotSingular,
		"IsConstraintError": protent.IsConstraintError,
		"IsValidationError": protent.IsValidationError,
	}
	for _, tt := range []struct {
		err    error
		is     string // the only function that reports it
		text   string
		unwrap error
	}{
		{&protent.NotFoundError{Table: "users"}, "IsNotFound", "protent: users: row not found", nil},
		{&protent.NotSingularError{Table: "users"}, "IsNotSingular", "protent: users: more than one row matches", nil},
		{&protent.ConstraintError{Err: cause}, "IsConstraintError", "cause", cause},
		{&protent.ValidationError{Table: "users", Err: cause}, "IsValidationError", "protent: users: cause", cause},
		{&protent.ValidationError{Table: "users", Column: "name", Err: cause}, "IsValidationError", "protent: users.name: cause", cause},
		{cause, "", "cause", nil},
	} {
		if tt.err.Error() != tt.text || errors.Unwrap(tt.err) != tt.unwrap {
			t.Errorf("%T: %q, which wraps %v", tt.err, tt.err, errors.Unwrap(tt.err))
		}
		for name, fn := range is {
			if want := name == tt.is; fn(tt.err) != want || fn(fmt.Errorf("save: %w", tt.err)) != want {
				t.Errorf("%s(%T) is not %t", name, tt.err, want)
			}
		}
	}
	for name, fn := range is {
		if fn(nil) {
			t.Errorf("%s(nil) is true", name)
		}
	}
}
