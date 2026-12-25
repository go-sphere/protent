package orm

import (
	"bytes"
	stdsql "database/sql"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Codec moves one field of the message M to and from a column. The
// constructors in this package cover every supported field type; each takes a
// function that returns a pointer to the field.
type Codec[M any] struct {
	// zero reports whether the field is unset, for a nullable field, or zero.
	zero func(m *M) bool
	// value returns the driver value. It may replace the field with the value
	// a later read returns, such as a time cut to microseconds.
	value func(m *M) (any, error)
	// scan sets the field from a driver value.
	scan func(m *M, src any) error
	// assign copies the field; reference types are shared.
	assign func(dst, src *M)
	// length is nil for a field without a length.
	length func(m *M) int
}

type scalar interface {
	~int32 | ~int64 | ~uint32 | ~uint64 | ~float32 | ~float64 | ~bool | ~string
}

func assign[M, F any](field func(*M) *F) func(dst, src *M) {
	return func(dst, src *M) { *field(dst) = *field(src) }
}

// Scalar stores a number, a bool, a string, or an enum as its number. NULL is
// read as the zero value.
func Scalar[M any, T scalar](field func(*M) *T) Codec[M] {
	var zero T
	c := Codec[M]{
		zero:  func(m *M) bool { return *field(m) == zero },
		value: func(m *M) (any, error) { return *field(m), nil },
		scan: func(m *M, src any) error {
			var n stdsql.Null[T]
			if err := n.Scan(src); err != nil {
				return err
			}
			*field(m) = n.V
			return nil
		},
		assign: assign(field),
	}
	if _, ok := any(zero).(string); ok {
		c.length = func(m *M) int { return utf8.RuneCountInString(any(*field(m)).(string)) }
	}
	return c
}

// Optional stores a proto3 optional scalar. An unset field is NULL.
func Optional[M any, T scalar](field func(*M) **T) Codec[M] {
	c := Codec[M]{
		zero: func(m *M) bool { return *field(m) == nil },
		value: func(m *M) (any, error) {
			if p := *field(m); p != nil {
				return *p, nil
			}
			return nil, nil
		},
		scan: func(m *M, src any) error {
			var n stdsql.Null[T]
			if err := n.Scan(src); err != nil {
				return err
			}
			*field(m) = nil
			if n.Valid {
				*field(m) = &n.V
			}
			return nil
		},
		assign: assign(field),
	}
	if _, ok := any(*new(T)).(string); ok {
		c.length = func(m *M) int {
			if p := *field(m); p != nil {
				return utf8.RuneCountInString(any(*p).(string))
			}
			return 0
		}
	}
	return c
}

// Bytes stores a bytes field. Nil is stored as an empty value.
func Bytes[M any](field func(*M) *[]byte) Codec[M] {
	c := OptionalBytes(field)
	c.zero = func(m *M) bool { return len(*field(m)) == 0 }
	c.value = func(m *M) (any, error) {
		if b := *field(m); b != nil {
			return b, nil
		}
		return []byte{}, nil
	}
	return c
}

// OptionalBytes stores a proto3 optional bytes field. Nil is NULL.
func OptionalBytes[M any](field func(*M) *[]byte) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return *field(m) == nil },
		value: func(m *M) (any, error) {
			if b := *field(m); b != nil {
				return b, nil
			}
			return nil, nil
		},
		scan: func(m *M, src any) error {
			b, err := rawBytes(src)
			if err != nil {
				return err
			}
			switch {
			case src == nil:
				*field(m) = nil
			case len(b) == 0:
				*field(m) = []byte{}
			default:
				// The driver owns b and reuses it for the next row.
				*field(m) = bytes.Clone(b)
			}
			return nil
		},
		assign: assign(field),
		length: func(m *M) int { return len(*field(m)) },
	}
}

// EnumString stores an enum as a string. Reading a string the enum does not
// know is an error, because a later update would overwrite it.
func EnumString[M any, E ~int32](enum *Enum[E], field func(*M) *E) Codec[M] {
	return Codec[M]{
		zero:  func(m *M) bool { return *field(m) == 0 },
		value: func(m *M) (any, error) { return enumValue(enum, *field(m)) },
		scan: func(m *M, src any) error {
			var n stdsql.NullString
			if err := n.Scan(src); err != nil {
				return err
			}
			*field(m) = 0
			if !n.Valid {
				return nil
			}
			v, err := enum.Parse(n.String)
			if err != nil {
				return err
			}
			*field(m) = v
			return nil
		},
		assign: assign(field),
	}
}

// OptionalEnumString is EnumString for a proto3 optional field. An unset field
// is NULL.
func OptionalEnumString[M any, E ~int32](enum *Enum[E], field func(*M) **E) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return *field(m) == nil },
		value: func(m *M) (any, error) {
			if p := *field(m); p != nil {
				return enumValue(enum, *p)
			}
			return nil, nil
		},
		scan: func(m *M, src any) error {
			var n stdsql.NullString
			if err := n.Scan(src); err != nil {
				return err
			}
			*field(m) = nil
			if !n.Valid {
				return nil
			}
			v, err := enum.Parse(n.String)
			if err != nil {
				return err
			}
			*field(m) = &v
			return nil
		},
		assign: assign(field),
	}
}

func enumValue[E ~int32](enum *Enum[E], v E) (any, error) {
	s, err := enum.encode(v)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Timestamp stores a google.protobuf.Timestamp in UTC, cut to microseconds so
// that every database returns what was written. An unset field is NULL.
func Timestamp[M any](field func(*M) **timestamppb.Timestamp) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return *field(m) == nil },
		value: func(m *M) (any, error) {
			ts := *field(m)
			if ts == nil {
				return nil, nil
			}
			if err := ts.CheckValid(); err != nil {
				return nil, err
			}
			t := Time(ts.AsTime())
			// A new message: the caller may still use the one it passed in.
			*field(m) = timestamppb.New(t)
			return t, nil
		},
		scan: func(m *M, src any) error {
			var n stdsql.NullTime
			if err := n.Scan(src); err != nil {
				return err
			}
			*field(m) = nil
			if n.Valid {
				*field(m) = timestamppb.New(n.Time)
			}
			return nil
		},
		assign: assign(field),
	}
}

// Time returns t as Timestamp columns store it: in UTC and cut to
// microseconds. Hand-written selectors need it to compare with such a column.
func Time(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// Times is Time for a list, such as the values of an IN predicate.
func Times(ts ...time.Time) []time.Time {
	out := make([]time.Time, len(ts))
	for i, t := range ts {
		out[i] = Time(t)
	}
	return out
}

// Message stores a message as JSON with proto field names. An unset field is
// NULL. Fields the message no longer has are ignored when reading.
func Message[M, T any, PT interface {
	*T
	proto.Message
}](field func(*M) *PT) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return *field(m) == nil },
		value: func(m *M) (any, error) {
			if p := *field(m); p != nil {
				b, err := marshalMessage(p)
				return string(b), err
			}
			return nil, nil
		},
		scan: func(m *M, src any) error {
			b, err := jsonBytes(src)
			if err != nil {
				return err
			}
			*field(m) = nil
			if b == nil {
				return nil
			}
			p := PT(new(T))
			if err := unmarshalMessage(b, p); err != nil {
				return err
			}
			*field(m) = p
			return nil
		},
		assign: assign(field),
	}
}

// List stores a repeated scalar or numeric enum as a JSON array.
func List[M, E any](field func(*M) *[]E) Codec[M] {
	return ListFunc(field,
		func(e E) (E, error) { return e, nil },
		func(e E) (E, error) { return e, nil })
}

// Map stores a map with scalar or numeric enum values as a JSON object.
func Map[M any, K comparable, V any](field func(*M) *map[K]V) Codec[M] {
	return MapFunc(field,
		func(v V) (V, error) { return v, nil },
		func(v V) (V, error) { return v, nil })
}

// EnumStringList stores a repeated enum as a JSON array of strings.
func EnumStringList[M any, E ~int32](enum *Enum[E], field func(*M) *[]E) Codec[M] {
	return ListFunc(field, enum.encode, enum.Parse)
}

// EnumStringMap stores a map with enum values as a JSON object of strings.
func EnumStringMap[M any, K comparable, E ~int32](enum *Enum[E], field func(*M) *map[K]E) Codec[M] {
	return MapFunc(field, enum.encode, enum.Parse)
}

// MessageList stores a repeated message as a JSON array.
func MessageList[M, T any, PT interface {
	*T
	proto.Message
}](field func(*M) *[]PT) Codec[M] {
	return ListFunc(field, encodeMessage[PT], decodeMessage[T, PT])
}

// MessageMap stores a map with message values as a JSON object.
func MessageMap[M any, K comparable, T any, PT interface {
	*T
	proto.Message
}](field func(*M) *map[K]PT) Codec[M] {
	return MapFunc(field, encodeMessage[PT], decodeMessage[T, PT])
}

// ListFunc stores a repeated field as a JSON array whose elements are J.
func ListFunc[M, E, J any](field func(*M) *[]E, encode func(E) (J, error), decode func(J) (E, error)) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return len(*field(m)) == 0 },
		value: func(m *M) (any, error) {
			// Never nil: a nil slice would be stored as JSON null.
			out := make([]J, len(*field(m)))
			for i, e := range *field(m) {
				j, err := encode(e)
				if err != nil {
					return nil, fmt.Errorf("element %d: %w", i, err)
				}
				out[i] = j
			}
			return marshalJSON(out)
		},
		scan: func(m *M, src any) error {
			in, err := unmarshalJSON[[]J](src)
			if err != nil {
				return err
			}
			*field(m) = nil
			if len(in) == 0 {
				return nil
			}
			out := make([]E, len(in))
			for i, j := range in {
				if out[i], err = decode(j); err != nil {
					return fmt.Errorf("element %d: %w", i, err)
				}
			}
			*field(m) = out
			return nil
		},
		assign: assign(field),
	}
}

// MapFunc stores a map field as a JSON object whose values are J.
func MapFunc[M any, K comparable, V, J any](field func(*M) *map[K]V, encode func(V) (J, error), decode func(J) (V, error)) Codec[M] {
	return Codec[M]{
		zero: func(m *M) bool { return len(*field(m)) == 0 },
		value: func(m *M) (any, error) {
			out := make(map[K]J, len(*field(m)))
			for k, v := range *field(m) {
				j, err := encode(v)
				if err != nil {
					return nil, fmt.Errorf("key %v: %w", k, err)
				}
				out[k] = j
			}
			return marshalJSON(out)
		},
		scan: func(m *M, src any) error {
			in, err := unmarshalJSON[map[K]J](src)
			if err != nil {
				return err
			}
			*field(m) = nil
			if len(in) == 0 {
				return nil
			}
			out := make(map[K]V, len(in))
			for k, j := range in {
				if out[k], err = decode(j); err != nil {
					return fmt.Errorf("key %v: %w", k, err)
				}
			}
			*field(m) = out
			return nil
		},
		assign: assign(field),
	}
}

func marshalMessage(m proto.Message) ([]byte, error) {
	return protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
}

func unmarshalMessage(b []byte, m proto.Message) error {
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, m)
}

func encodeMessage[PT proto.Message](m PT) (json.RawMessage, error) { return marshalMessage(m) }

func decodeMessage[T any, PT interface {
	*T
	proto.Message
}](b json.RawMessage) (PT, error) {
	m := PT(new(T))
	return m, unmarshalMessage(b, m)
}

// marshalJSON returns a string: SQLite then stores text, not a blob.
func marshalJSON(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func unmarshalJSON[T any](src any) (v T, err error) {
	b, err := jsonBytes(src)
	if err != nil || b == nil {
		return v, err
	}
	return v, json.Unmarshal(b, &v)
}

// jsonBytes returns nil for a column without a value. A row older than the
// column holds JSON null on MySQL and may hold an empty string elsewhere.
func jsonBytes(src any) ([]byte, error) {
	b, err := rawBytes(src)
	if err != nil {
		return nil, err
	}
	if b = bytes.TrimSpace(b); len(b) == 0 || string(b) == "null" {
		return nil, nil
	}
	return b, nil
}

func rawBytes(src any) ([]byte, error) {
	switch v := src.(type) {
	case nil:
		return nil, nil
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	}
	return nil, fmt.Errorf("unsupported driver value %T", src)
}
