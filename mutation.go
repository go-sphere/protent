package orm

import (
	"errors"
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
)

// Mutation holds the changes a builder collects: a message and the set of
// columns that were set on it. Generated setters write to it. If a column is
// changed twice, the later call wins, except that increments add up.
type Mutation[M any] struct {
	columns *columns[M]
	create  bool
	msg     *M
	set     map[string]bool
	adds    map[string]any // int64 or float64
	err     error          // the first invalid call
}

func newMutation[M any](cs *columns[M], create bool) *Mutation[M] {
	return &Mutation[M]{
		columns: cs,
		create:  create,
		msg:     new(M),
		set:     make(map[string]bool),
		adds:    make(map[string]any),
	}
}

// Set changes a column. The function assigns the field that belongs to it.
func (mu *Mutation[M]) Set(column string, assign func(m *M)) {
	mu.fail(mu.columns.known(column))
	assign(mu.msg)
	mu.set[column] = true
	delete(mu.adds, column)
}

// AddInt increments an integer column in the database.
func (mu *Mutation[M]) AddInt(column string, delta int64) {
	mu.fail(mu.columns.known(column))
	n, _ := mu.adds[column].(int64)
	mu.adds[column] = n + delta
	delete(mu.set, column)
}

// AddFloat increments a floating-point column in the database.
func (mu *Mutation[M]) AddFloat(column string, delta float64) {
	mu.fail(mu.columns.known(column))
	n, _ := mu.adds[column].(float64)
	mu.adds[column] = n + delta
	delete(mu.set, column)
}

func (mu *Mutation[M]) fail(err error) {
	if mu.err == nil {
		mu.err = err
	}
}

// SetOption selects the fields a Set<Message> method copies.
type SetOption func(*setOptions)

type setOptions struct {
	only, except, skipZero []string
	limited, skipAllZero   bool
}

// Only copies just the given fields.
func Only(fields ...string) SetOption {
	return func(o *setOptions) {
		o.limited = true
		o.only = append(o.only, fields...)
	}
}

// Except copies every field but the given ones.
func Except(fields ...string) SetOption {
	return func(o *setOptions) { o.except = append(o.except, fields...) }
}

// SkipZero leaves the given fields alone when they are zero in the message.
// Without arguments it applies to every field.
func SkipZero(fields ...string) SetOption {
	return func(o *setOptions) {
		o.skipAllZero = o.skipAllZero || len(fields) == 0
		o.skipZero = append(o.skipZero, fields...)
	}
}

// SetMessage copies the fields of msg, which is neither changed nor kept.
//
// The primary key and auto_time fields are never copied, and immutable fields
// only when creating. A zero sensitive field counts as unset, because a
// redacted message is often sent back. Any other zero field counts as unset
// when creating, so that its default applies, and is written when updating.
func (mu *Mutation[M]) SetMessage(msg *M, opts ...SetOption) {
	var o setOptions
	for _, opt := range opts {
		opt(&o)
	}
	mu.fail(mu.columns.known(slices.Concat(o.only, o.except, o.skipZero)...))
	if msg == nil {
		mu.fail(&ValidationError{Table: mu.columns.table, Err: errors.New("the message is nil")})
		return
	}
	src := any(proto.Clone(any(msg).(proto.Message))).(*M)
	for _, c := range mu.columns.list[1:] {
		if c.AutoTime ||
			c.Immutable && !mu.create ||
			o.limited && !slices.Contains(o.only, c.Name) ||
			slices.Contains(o.except, c.Name) {
			continue
		}
		skipZero := mu.create || c.Sensitive || o.skipAllZero || slices.Contains(o.skipZero, c.Name)
		if skipZero && c.Codec.zero(src) {
			continue
		}
		c.Codec.assign(mu.msg, src)
		mu.set[c.Name] = true
		delete(mu.adds, c.Name)
	}
}

// change is one assignment of an UPDATE.
type change struct {
	column string
	value  any
	add    bool
}

// changes validates the mutation and returns its assignments in column order.
func (mu *Mutation[M]) changes(now time.Time) ([]change, error) {
	if mu.err != nil {
		return nil, mu.err
	}
	set := maps.Clone(mu.set)
	var out []change
	for _, c := range mu.columns.list {
		if delta, ok := mu.adds[c.Name]; ok {
			out = append(out, change{column: c.Name, value: delta, add: true})
			continue
		}
		if !set[c.Name] && c.OnUpdate != nil {
			c.OnUpdate(mu.msg, now)
			set[c.Name] = true
		}
		if !set[c.Name] {
			continue
		}
		v, err := c.check(mu.columns.table, mu.msg)
		if err != nil {
			return nil, err
		}
		out = append(out, change{column: c.Name, value: v})
	}
	return out, nil
}
