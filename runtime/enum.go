package runtime

import (
	stdsql "database/sql"
	"fmt"
	"strconv"
)

// Enum maps the values of a proto enum to the strings stored in the database.
// It is read-only and safe for concurrent use.
type Enum[E ~int32] struct {
	name    string
	strings map[E]string
	values  map[string]E
}

// NewEnum returns the mapping of the enum with the given full name. A zero
// value without a string of its own is stored as an empty string.
func NewEnum[E ~int32](name string, strings map[E]string) *Enum[E] {
	e := &Enum[E]{
		name:    name,
		strings: map[E]string{0: ""},
		values:  make(map[string]E, len(strings)+1),
	}
	for v, s := range strings {
		e.strings[v] = s
	}
	for v, s := range e.strings {
		e.values[s] = v
	}
	return e
}

// String returns the stored string of v. A number the enum does not define has
// none: the result is then the number itself, which matches no row.
func (e *Enum[E]) String(v E) string {
	if s, ok := e.strings[v]; ok {
		return s
	}
	return strconv.Itoa(int(v))
}

// Strings returns the stored string of each value, for hand-written IN lists.
func (e *Enum[E]) Strings(vs ...E) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = e.String(v)
	}
	return out
}

// Parse returns the value stored as s, or an error if there is none.
func (e *Enum[E]) Parse(s string) (E, error) {
	v, ok := e.values[s]
	if !ok {
		return 0, fmt.Errorf("%q is not a stored value of %s", s, e.name)
	}
	return v, nil
}

// dest returns a destination that parses the stored string if dst points to an E or
// to a *E, and otherwise dst, which gets the string.
func (e *Enum[E]) dest(dst any) any {
	switch dst := dst.(type) {
	case *E:
		return &enumDest[E]{enum: e, set: func(v *E) {
			*dst = 0
			if v != nil {
				*dst = *v
			}
		}}
	case **E:
		return &enumDest[E]{enum: e, set: func(v *E) { *dst = v }}
	}
	return dst
}

type enumDest[E ~int32] struct {
	enum *Enum[E]
	set  func(v *E) // nil for NULL
}

func (d *enumDest[E]) Scan(src any) error {
	var n stdsql.NullString
	if err := n.Scan(src); err != nil {
		return err
	}
	if !n.Valid {
		d.set(nil)
		return nil
	}
	v, err := d.enum.Parse(n.String)
	if err != nil {
		return err
	}
	d.set(&v)
	return nil
}

func (e *Enum[E]) encode(v E) (string, error) {
	s, ok := e.strings[v]
	if !ok {
		return "", fmt.Errorf("%d is not a value of %s", v, e.name)
	}
	return s, nil
}
