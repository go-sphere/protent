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
		"IsUniqueError":     protent.IsUniqueError,
		"IsForeignKeyError": protent.IsForeignKeyError,
		"IsCheckError":      protent.IsCheckError,
		"IsValidationError": protent.IsValidationError,
	}
	for _, tt := range []struct {
		err    error
		want   []string // functions that must report true
		text   string
		unwrap error
	}{
		{&protent.NotFoundError{Table: "users"}, []string{"IsNotFound"}, "protent: users: row not found", nil},
		{&protent.NotSingularError{Table: "users"}, []string{"IsNotSingular"}, "protent: users: more than one row matches", nil},
		{&protent.ConstraintError{Err: cause}, []string{"IsConstraintError"}, "cause", cause},
		{&protent.ConstraintError{Kind: protent.ConstraintUnique, Err: cause}, []string{"IsConstraintError", "IsUniqueError"}, "cause", cause},
		{&protent.ConstraintError{Kind: protent.ConstraintForeignKey, Err: cause}, []string{"IsConstraintError", "IsForeignKeyError"}, "cause", cause},
		{&protent.ConstraintError{Kind: protent.ConstraintCheck, Err: cause}, []string{"IsConstraintError", "IsCheckError"}, "cause", cause},
		{&protent.ValidationError{Table: "users", Err: cause}, []string{"IsValidationError"}, "protent: users: cause", cause},
		{&protent.ValidationError{Table: "users", Column: "name", Err: cause}, []string{"IsValidationError"}, "protent: users.name: cause", cause},
		{cause, nil, "cause", nil},
	} {
		if tt.err.Error() != tt.text || errors.Unwrap(tt.err) != tt.unwrap {
			t.Errorf("%T: %q, which wraps %v", tt.err, tt.err, errors.Unwrap(tt.err))
		}
		wantSet := make(map[string]bool, len(tt.want))
		for _, w := range tt.want {
			wantSet[w] = true
		}
		for name, fn := range is {
			want := wantSet[name]
			if fn(tt.err) != want || fn(fmt.Errorf("save: %w", tt.err)) != want {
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
