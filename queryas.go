package protent

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
	"github.com/go-sphere/protent/internal/sqltime"
	"github.com/go-sphere/protent/internal/tablectx"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

// QueryAs runs a query and reads each row into a new message of type T, which
// need not be a table. It is for joins and reports:
//
//	rows, err := protent.QueryAs[shopv1.CategorySales](ctx, client, selector)
//
// The client is a generated one, also that of a transaction. The query is a
// *sql.Selector, a GroupBy of the client whose aggregates are named with As, or one
// written by hand. A selector made without a dialect gets that of the client.
//
// sql.Expr(query, args...) takes a statement with the placeholders of the database:
// ? for MySQL and SQLite, $1 for PostgreSQL. sql.ExprFunc writes one for any of them,
// with Arg in place of each value.
//
// A column goes to the field with its name, in the form a table stores it:
// enum_string and the column name of the options apply, ignore does not. NULL
// leaves the field unset. A column without a field is an error. The slice is
// empty, not nil, if there are no rows.
func QueryAs[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query sql.Querier) ([]PT, error) {
	return queryAs[T, PT](ctx, client, query, "query")
}

// QueryAsSeq streams the rows of query into messages of type T one by one.
// Breaking out of the range loop closes the underlying rows immediately.
func QueryAsSeq[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query sql.Querier) iter.Seq2[PT, error] {
	return queryAsSeq[T, PT](ctx, client, query, "query")
}

// RawAs runs a hand-written SQL query and reads each row into a new message of
// type T. Placeholders are those of the database (? for MySQL and SQLite, $1 for
// PostgreSQL).
func RawAs[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query string, args ...any) ([]PT, error) {
	return queryAs[T, PT](ctx, client, sql.Expr(query, args...), "raw")
}

// RawAsSeq streams the rows of a hand-written SQL query into messages of type T
// one by one. Breaking out of the range loop closes the underlying rows
// immediately.
func RawAsSeq[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query string, args ...any) iter.Seq2[PT, error] {
	return queryAsSeq[T, PT](ctx, client, sql.Expr(query, args...), "raw")
}

func prepareAsQuery(drv dialect.Driver, query sql.Querier) (string, []any, error) {
	if query == nil {
		return "", nil, errors.New("nil query")
	}
	if b, ok := query.(interface {
		Dialect() string
		SetDialect(name string)
		SetTotal(n int)
	}); ok {
		if b.Dialect() == "" {
			b.SetDialect(drv.Dialect())
		}
		b.SetTotal(0) // a query can be used again, and PostgreSQL numbers its arguments
	}
	text, args := query.Query()
	if s, ok := query.(*sql.Selector); ok {
		if err := tablectx.Err(s); err != nil {
			return "", nil, err
		}
	}
	if q, ok := query.(interface{ Err() error }); ok && q.Err() != nil {
		return "", nil, q.Err()
	}
	return text, args, nil
}

func queryAs[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query sql.Querier, op string) (_ []PT, err error) {
	desc := PT(new(T)).ProtoReflect().Descriptor()
	defer func() {
		if err != nil {
			err = fmt.Errorf("protent: query %s: %w", desc.FullName(), err)
		}
	}()
	drv := client.Driver()
	text, args, err := prepareAsQuery(drv, query)
	if err != nil {
		return nil, err
	}
	ctx = opctx.With(ctx, opctx.Info{Dialect: drv.Dialect(), Op: op})
	var rows sql.Rows
	if err := drv.Query(ctx, text, args, &rows); err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // rows.Err reports a failed read
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	fields, dests, err := buildResultFields(desc, names)
	if err != nil {
		return nil, err
	}
	out := []PT{}
	for rows.Next() {
		m := PT(new(T))
		msg := m.ProtoReflect()
		for i := range fields {
			fields[i].msg = msg
		}
		if err := rows.Scan(dests...); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func queryAsSeq[T any, PT interface {
	*T
	proto.Message
}](ctx context.Context, client interface{ Driver() dialect.Driver }, query sql.Querier, op string) iter.Seq2[PT, error] {
	desc := PT(new(T)).ProtoReflect().Descriptor()
	wrap := func(err error) error {
		return fmt.Errorf("protent: query %s: %w", desc.FullName(), err)
	}
	return func(yield func(PT, error) bool) {
		drv := client.Driver()
		text, args, err := prepareAsQuery(drv, query)
		if err != nil {
			yield(nil, wrap(err))
			return
		}
		ctx = opctx.With(ctx, opctx.Info{Dialect: drv.Dialect(), Op: op})
		var rows sql.Rows
		if err := drv.Query(ctx, text, args, &rows); err != nil {
			yield(nil, wrap(err))
			return
		}
		defer rows.Close() //nolint:errcheck // closed on early exit or after Rows.Err
		names, err := rows.Columns()
		if err != nil {
			yield(nil, wrap(err))
			return
		}
		fields, dests, err := buildResultFields(desc, names)
		if err != nil {
			yield(nil, wrap(err))
			return
		}
		for rows.Next() {
			m := PT(new(T))
			msg := m.ProtoReflect()
			for i := range fields {
				fields[i].msg = msg
			}
			if err := rows.Scan(dests...); err != nil {
				yield(nil, wrap(err))
				return
			}
			if !yield(m, nil) {
				return
			}
		}
		if err := rows.Err(); err != nil {
			yield(nil, wrap(err))
		}
	}
}

func buildResultFields(desc protoreflect.MessageDescriptor, names []string) ([]resultField, []any, error) {
	fields := make([]resultField, len(names))
	dests := make([]any, len(names))
	for i, name := range names {
		if fields[i].desc = fieldOfColumn(desc, name); fields[i].desc == nil {
			return nil, nil, fmt.Errorf("the message has no field for the column %q", name)
		}
		fields[i].enum = enumStrings(fields[i].desc)
		dests[i] = &fields[i]
	}
	return fields, dests, nil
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
	enum map[string]protoreflect.EnumNumber // of an enum stored as strings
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
		t, err := sqltime.Parse(src)
		if err != nil {
			return err
		}
		f.msg.Set(f.desc, protoreflect.ValueOfMessage(timestamppb.New(t).ProtoReflect()))
		return nil
	}
	v, err := f.scanScalar(src)
	if err != nil {
		return err
	}
	f.msg.Set(f.desc, v)
	return nil
}

func (f *resultField) scanScalar(src any) (protoreflect.Value, error) {
	switch f.desc.Kind() {
	case protoreflect.BoolKind:
		return scanAs(src, protoreflect.ValueOfBool)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return scanAs(src, protoreflect.ValueOfInt32)
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return scanAs(src, protoreflect.ValueOfInt64)
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return scanAs(src, protoreflect.ValueOfUint32)
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return scanAs(src, protoreflect.ValueOfUint64)
	case protoreflect.FloatKind:
		return scanAs(src, protoreflect.ValueOfFloat32)
	case protoreflect.DoubleKind:
		return scanAs(src, protoreflect.ValueOfFloat64)
	case protoreflect.StringKind:
		return scanAs(src, protoreflect.ValueOfString)
	case protoreflect.EnumKind:
		if f.enum == nil {
			return scanAs(src, func(n int32) protoreflect.Value {
				return protoreflect.ValueOfEnum(protoreflect.EnumNumber(n))
			})
		}
		var s stdsql.Null[string]
		if err := s.Scan(src); err != nil {
			return protoreflect.Value{}, err
		}
		n, err := f.parseEnum(s.V)
		return protoreflect.ValueOfEnum(n), err
	}
	return scanAs(src, protoreflect.ValueOfBytes)
}

func scanAs[T any](src any, value func(T) protoreflect.Value) (protoreflect.Value, error) {
	var n stdsql.Null[T]
	if err := n.Scan(src); err != nil {
		return protoreflect.Value{}, err
	}
	return value(n.V), nil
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
	if f.enum != nil {
		var err error
		if value, err = f.enumNumbers(value); err != nil {
			return err
		}
	}
	options := protojson.UnmarshalOptions{DiscardUnknown: true}
	if !f.desc.IsList() && !f.desc.IsMap() {
		m := f.msg.NewField(f.desc)
		if err := options.Unmarshal(value, m.Message().Interface()); err != nil {
			return err
		}
		f.msg.Set(f.desc, m)
		return nil
	}
	// protojson reads messages only: put the value into one.
	object := slices.Concat([]byte(`{"`+string(f.desc.Name())+`":`), value, []byte("}"))
	m := f.msg.New()
	if err := options.Unmarshal(object, m.Interface()); err != nil {
		return err
	}
	if m.Has(f.desc) {
		f.msg.Set(f.desc, m.Get(f.desc))
	}
	return nil
}

// enumNumbers replaces the stored strings in a JSON array or object.
func (f *resultField) enumNumbers(value []byte) ([]byte, error) {
	if f.desc.IsMap() {
		return convertJSON(value, func(in map[string]string) (map[string]protoreflect.EnumNumber, error) {
			out := make(map[string]protoreflect.EnumNumber, len(in))
			for k, s := range in {
				n, err := f.parseEnum(s)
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
			if out[i], err = f.parseEnum(s); err != nil {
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

// enumStrings returns the stored strings of an enum, or nil if the field, or the
// values of the map, are not stored as strings. The zero value may have no
// string of its own, and is then stored as an empty one.
func enumStrings(fd protoreflect.FieldDescriptor) map[string]protoreflect.EnumNumber {
	if fd.IsMap() {
		fd = fd.MapValue()
	}
	if fd.Enum() == nil {
		return nil
	}
	var out map[string]protoreflect.EnumNumber
	values := fd.Enum().Values()
	for i := range values.Len() {
		v := values.Get(i)
		if s := proto.GetExtension(v.Options(), protentpb.E_EnumString).(string); s != "" {
			if out == nil {
				out = map[string]protoreflect.EnumNumber{"": 0}
			}
			out[s] = v.Number()
			if v.Number() == 0 {
				delete(out, "")
			}
		}
	}
	return out
}

func (f *resultField) parseEnum(s string) (protoreflect.EnumNumber, error) {
	n, ok := f.enum[s]
	if !ok {
		fd := f.desc
		if fd.IsMap() {
			fd = fd.MapValue()
		}
		return 0, fmt.Errorf("%q is not a stored value of %s", s, fd.Enum().FullName())
	}
	return n, nil
}
