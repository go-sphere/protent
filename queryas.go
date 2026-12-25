package protent

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent/ent/dialect/sql"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

// QueryAs runs a query and reads each row into a new message of type T, which
// need not be a table. It is for joins and reports:
//
//	rows, err := protent.QueryAs[shopv1.CategorySales](ctx, client, selector)
//
// conn is a generated client, a driver or a transaction. The query is a
// *sql.Selector, or sql.Expr(query, args...) for one written by hand.
//
// A column goes to the field with its name, in the form a table stores it:
// enum_string and the column name of the options apply, ignore does not. NULL
// leaves the field unset. A column without a field is an error. The slice is
// empty, not nil, if there are no rows.
func QueryAs[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, conn interface {
	QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error)
}, query sql.Querier) (_ []PT, err error) {
	desc := PT(new(T)).ProtoReflect().Descriptor()
	defer func() {
		if err != nil {
			err = fmt.Errorf("protent: query %s: %w", desc.FullName(), err)
		}
	}()
	text, args := query.Query()
	if q, ok := query.(interface{ Err() error }); ok && q.Err() != nil {
		return nil, q.Err()
	}
	rows, err := conn.QueryContext(ctx, text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err reports a failed read
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	fields := make([]resultField, len(names))
	dests := make([]any, len(names))
	for i, name := range names {
		if fields[i].desc = fieldOfColumn(desc, name); fields[i].desc == nil {
			return nil, fmt.Errorf("the message has no field for the column %q", name)
		}
		dests[i] = &fields[i]
	}
	out := []PT{}
	for rows.Next() {
		m := PT(new(T))
		for i := range fields {
			fields[i].msg = m.ProtoReflect()
		}
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func fieldOfColumn(m protoreflect.MessageDescriptor, column string) protoreflect.FieldDescriptor {
	for i := range m.Fields().Len() {
		fd := m.Fields().Get(i)
		name := proto.GetExtension(fd.Options(), protentpb.E_Column).(*protentpb.Column).GetName()
		if name == column || name == "" && string(fd.Name()) == column {
			return fd
		}
	}
	return nil
}

// resultField is the scan destination of one column.
type resultField struct {
	desc protoreflect.FieldDescriptor
	msg  protoreflect.Message
}

func (f *resultField) Scan(src any) error {
	if src == nil {
		return nil
	}
	switch {
	case f.desc.IsList() || f.desc.IsMap():
		return f.scanJSON(src)
	case f.desc.Message() != nil:
		if f.desc.Message().FullName() != "google.protobuf.Timestamp" {
			return f.scanJSON(src)
		}
		t, err := scanTime(src)
		if err != nil {
			return err
		}
		f.msg.Set(f.desc, protoreflect.ValueOfMessage(timestamppb.New(t).ProtoReflect()))
		return nil
	}
	v, err := scanScalar(f.desc, src)
	if err != nil {
		return err
	}
	f.msg.Set(f.desc, v)
	return nil
}

func scanScalar(fd protoreflect.FieldDescriptor, src any) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return scanAs[bool](src)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return scanAs[int32](src)
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return scanAs[int64](src)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return scanAs[uint32](src)
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return scanAs[uint64](src)
	case protoreflect.FloatKind:
		return scanAs[float32](src)
	case protoreflect.DoubleKind:
		return scanAs[float64](src)
	case protoreflect.StringKind:
		return scanAs[string](src)
	case protoreflect.EnumKind:
		if !hasEnumStrings(fd.Enum()) {
			v, err := scanAs[int32](src)
			if err != nil {
				return v, err
			}
			return protoreflect.ValueOfEnum(protoreflect.EnumNumber(v.Int())), nil
		}
		var s stdsql.Null[string]
		if err := s.Scan(src); err != nil {
			return protoreflect.Value{}, err
		}
		n, err := parseEnum(fd.Enum(), s.V)
		return protoreflect.ValueOfEnum(n), err
	}
	return scanAs[[]byte](src)
}

func scanAs[T any](src any) (protoreflect.Value, error) {
	var n stdsql.Null[T]
	if err := n.Scan(src); err != nil {
		return protoreflect.Value{}, err
	}
	return protoreflect.ValueOf(n.V), nil
}

// scanTime also reads text: SQLite does not know that an expression such as
// MAX(created_at) is a time.
func scanTime(src any) (time.Time, error) {
	var text string
	switch v := src.(type) {
	case []byte:
		text = string(v)
	case string:
		text = v
	default:
		var n stdsql.NullTime
		err := n.Scan(src)
		return n.Time, err
	}
	for _, layout := range []string{"2006-01-02 15:04:05.999999999 -0700 MST", time.RFC3339Nano, time.DateTime} {
		if t, err := time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a time", text)
}

// scanJSON reads a field that a table stores as JSON.
func (f *resultField) scanJSON(src any) error {
	var n stdsql.Null[[]byte]
	if err := n.Scan(src); err != nil {
		return err
	}
	value := bytes.TrimSpace(n.V)
	if len(value) == 0 || string(value) == "null" {
		return nil
	}
	enum := f.desc.Enum()
	if f.desc.IsMap() {
		enum = f.desc.MapValue().Enum()
	}
	if enum != nil && hasEnumStrings(enum) {
		var err error
		if value, err = enumNumbers(enum, f.desc.IsMap(), value); err != nil {
			return err
		}
	}
	// protojson reads messages only: put the value into one.
	object, err := json.Marshal(map[string]json.RawMessage{string(f.desc.Name()): value})
	if err != nil {
		return err
	}
	m := f.msg.New()
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(object, m.Interface()); err != nil {
		return err
	}
	if m.Has(f.desc) {
		f.msg.Set(f.desc, m.Get(f.desc))
	}
	return nil
}

// enumNumbers replaces the stored strings in a JSON array or object.
func enumNumbers(enum protoreflect.EnumDescriptor, object bool, value []byte) ([]byte, error) {
	if object {
		return convertJSON(value, func(in map[string]string) (map[string]protoreflect.EnumNumber, error) {
			out := make(map[string]protoreflect.EnumNumber, len(in))
			for k, s := range in {
				n, err := parseEnum(enum, s)
				if err != nil {
					return nil, err
				}
				out[k] = n
			}
			return out, nil
		})
	}
	return convertJSON(value, func(in []string) ([]protoreflect.EnumNumber, error) {
		out := make([]protoreflect.EnumNumber, len(in))
		for i, s := range in {
			var err error
			if out[i], err = parseEnum(enum, s); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

func convertJSON[A, B any](value []byte, convert func(A) (B, error)) ([]byte, error) {
	var in A
	if err := json.Unmarshal(value, &in); err != nil {
		return nil, err
	}
	out, err := convert(in)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

func enumText(v protoreflect.EnumValueDescriptor) string {
	return proto.GetExtension(v.Options(), protentpb.E_EnumString).(string)
}

func enumValues(e protoreflect.EnumDescriptor) []protoreflect.EnumValueDescriptor {
	vs := make([]protoreflect.EnumValueDescriptor, e.Values().Len())
	for i := range vs {
		vs[i] = e.Values().Get(i)
	}
	return vs
}

func hasEnumStrings(e protoreflect.EnumDescriptor) bool {
	return slices.ContainsFunc(enumValues(e), func(v protoreflect.EnumValueDescriptor) bool { return enumText(v) != "" })
}

// parseEnum returns the value stored as s. The zero value may have no string of
// its own, and is then stored as an empty one.
func parseEnum(e protoreflect.EnumDescriptor, s string) (protoreflect.EnumNumber, error) {
	for _, v := range enumValues(e) {
		if enumText(v) == s && (s != "" || v.Number() == 0) {
			return v.Number(), nil
		}
	}
	return 0, fmt.Errorf("%q is not a stored value of %s", s, e.FullName())
}
