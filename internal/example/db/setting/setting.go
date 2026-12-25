// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package setting holds the names, predicates and order terms of the table settings.
package setting

import (
	"entgo.io/ent/dialect/sql"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/predicate"
)

// Table is the name of the table.
const Table = "settings"

// Column names.
const (
	FieldId    = "id"
	FieldValue = "value"
)

// And matches the rows that match all predicates.
func And(ps ...predicate.Setting) predicate.Setting {
	return sql.AndPredicates(ps...)
}

// Or matches the rows that match at least one predicate, so Or() matches none.
func Or(ps ...predicate.Setting) predicate.Setting {
	return orm.Or(ps...)
}

// Not matches the rows that do not match the predicate.
func Not(p predicate.Setting) predicate.Setting {
	return sql.NotPredicates(p)
}

func IdEQ(v string) predicate.Setting {
	return sql.FieldEQ(FieldId, v)
}

func IdNEQ(v string) predicate.Setting {
	return sql.FieldNEQ(FieldId, v)
}

func IdGT(v string) predicate.Setting {
	return sql.FieldGT(FieldId, v)
}

func IdGTE(v string) predicate.Setting {
	return sql.FieldGTE(FieldId, v)
}

func IdLT(v string) predicate.Setting {
	return sql.FieldLT(FieldId, v)
}

func IdLTE(v string) predicate.Setting {
	return sql.FieldLTE(FieldId, v)
}

func IdIn(vs ...string) predicate.Setting {
	return sql.FieldIn(FieldId, vs...)
}

func IdNotIn(vs ...string) predicate.Setting {
	return sql.FieldNotIn(FieldId, vs...)
}

func IdContains(v string) predicate.Setting {
	return sql.FieldContains(FieldId, v)
}

func IdHasPrefix(v string) predicate.Setting {
	return sql.FieldHasPrefix(FieldId, v)
}

func IdHasSuffix(v string) predicate.Setting {
	return sql.FieldHasSuffix(FieldId, v)
}

func IdEqualFold(v string) predicate.Setting {
	return sql.FieldEqualFold(FieldId, v)
}

func IdContainsFold(v string) predicate.Setting {
	return sql.FieldContainsFold(FieldId, v)
}

// ById sorts by id.
func ById(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldId, opts...).ToFunc()
}
