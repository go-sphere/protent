// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package adminsession holds the names, predicates and order terms of the table admin_sessions.
package adminsession

import (
	"entgo.io/ent/dialect/sql"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

// Table is the name of the table.
const Table = "admin_sessions"

// Column names.
const (
	FieldId         = "id"
	FieldUid        = "uid"
	FieldSessionKey = "session_key"
	FieldExpires    = "expires"
	FieldIsRevoked  = "is_revoked"
	FieldCreatedAt  = "created_at"
	FieldUpdatedAt  = "updated_at"
)

// And matches the rows that match all predicates.
func And(ps ...predicate.AdminSession) predicate.AdminSession {
	return sql.AndPredicates(ps...)
}

// Or matches the rows that match at least one predicate, so Or() matches none.
func Or(ps ...predicate.AdminSession) predicate.AdminSession {
	return orm.Or(ps...)
}

// Not matches the rows that do not match the predicate.
func Not(p predicate.AdminSession) predicate.AdminSession {
	return sql.NotPredicates(p)
}

func IdEQ(v int64) predicate.AdminSession {
	return sql.FieldEQ(FieldId, v)
}

func IdNEQ(v int64) predicate.AdminSession {
	return sql.FieldNEQ(FieldId, v)
}

func IdGT(v int64) predicate.AdminSession {
	return sql.FieldGT(FieldId, v)
}

func IdGTE(v int64) predicate.AdminSession {
	return sql.FieldGTE(FieldId, v)
}

func IdLT(v int64) predicate.AdminSession {
	return sql.FieldLT(FieldId, v)
}

func IdLTE(v int64) predicate.AdminSession {
	return sql.FieldLTE(FieldId, v)
}

func IdIn(vs ...int64) predicate.AdminSession {
	return sql.FieldIn(FieldId, vs...)
}

func IdNotIn(vs ...int64) predicate.AdminSession {
	return sql.FieldNotIn(FieldId, vs...)
}

// ById sorts by id.
func ById(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldId, opts...).ToFunc()
}

func UidEQ(v int64) predicate.AdminSession {
	return sql.FieldEQ(FieldUid, v)
}

func UidNEQ(v int64) predicate.AdminSession {
	return sql.FieldNEQ(FieldUid, v)
}

func UidGT(v int64) predicate.AdminSession {
	return sql.FieldGT(FieldUid, v)
}

func UidGTE(v int64) predicate.AdminSession {
	return sql.FieldGTE(FieldUid, v)
}

func UidLT(v int64) predicate.AdminSession {
	return sql.FieldLT(FieldUid, v)
}

func UidLTE(v int64) predicate.AdminSession {
	return sql.FieldLTE(FieldUid, v)
}

func UidIn(vs ...int64) predicate.AdminSession {
	return sql.FieldIn(FieldUid, vs...)
}

func UidNotIn(vs ...int64) predicate.AdminSession {
	return sql.FieldNotIn(FieldUid, vs...)
}

// ByUid sorts by uid.
func ByUid(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldUid, opts...).ToFunc()
}

var refUid = orm.Reference{Table: Table, Key: FieldId, Column: FieldUid, RefTable: "admins", RefKey: "id"}

// HasUid matches the rows whose uid points to an existing Admin.
func HasUid() predicate.AdminSession {
	return orm.HasReferenced[predicate.Admin](refUid)
}

// HasUidWith matches the rows whose uid points to a Admin that matches
// all predicates.
func HasUidWith(ps ...predicate.Admin) predicate.AdminSession {
	return orm.HasReferenced(refUid, ps...)
}

func SessionKeyEQ(v string) predicate.AdminSession {
	return sql.FieldEQ(FieldSessionKey, v)
}

func SessionKeyNEQ(v string) predicate.AdminSession {
	return sql.FieldNEQ(FieldSessionKey, v)
}

func SessionKeyGT(v string) predicate.AdminSession {
	return sql.FieldGT(FieldSessionKey, v)
}

func SessionKeyGTE(v string) predicate.AdminSession {
	return sql.FieldGTE(FieldSessionKey, v)
}

func SessionKeyLT(v string) predicate.AdminSession {
	return sql.FieldLT(FieldSessionKey, v)
}

func SessionKeyLTE(v string) predicate.AdminSession {
	return sql.FieldLTE(FieldSessionKey, v)
}

func SessionKeyIn(vs ...string) predicate.AdminSession {
	return sql.FieldIn(FieldSessionKey, vs...)
}

func SessionKeyNotIn(vs ...string) predicate.AdminSession {
	return sql.FieldNotIn(FieldSessionKey, vs...)
}

func SessionKeyContains(v string) predicate.AdminSession {
	return sql.FieldContains(FieldSessionKey, v)
}

func SessionKeyHasPrefix(v string) predicate.AdminSession {
	return sql.FieldHasPrefix(FieldSessionKey, v)
}

func SessionKeyHasSuffix(v string) predicate.AdminSession {
	return sql.FieldHasSuffix(FieldSessionKey, v)
}

func SessionKeyEqualFold(v string) predicate.AdminSession {
	return sql.FieldEqualFold(FieldSessionKey, v)
}

func SessionKeyContainsFold(v string) predicate.AdminSession {
	return sql.FieldContainsFold(FieldSessionKey, v)
}

// BySessionKey sorts by session_key.
func BySessionKey(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldSessionKey, opts...).ToFunc()
}

func ExpiresEQ(v int64) predicate.AdminSession {
	return sql.FieldEQ(FieldExpires, v)
}

func ExpiresNEQ(v int64) predicate.AdminSession {
	return sql.FieldNEQ(FieldExpires, v)
}

func ExpiresGT(v int64) predicate.AdminSession {
	return sql.FieldGT(FieldExpires, v)
}

func ExpiresGTE(v int64) predicate.AdminSession {
	return sql.FieldGTE(FieldExpires, v)
}

func ExpiresLT(v int64) predicate.AdminSession {
	return sql.FieldLT(FieldExpires, v)
}

func ExpiresLTE(v int64) predicate.AdminSession {
	return sql.FieldLTE(FieldExpires, v)
}

func ExpiresIn(vs ...int64) predicate.AdminSession {
	return sql.FieldIn(FieldExpires, vs...)
}

func ExpiresNotIn(vs ...int64) predicate.AdminSession {
	return sql.FieldNotIn(FieldExpires, vs...)
}

// ByExpires sorts by expires.
func ByExpires(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldExpires, opts...).ToFunc()
}

func IsRevokedEQ(v bool) predicate.AdminSession {
	return sql.FieldEQ(FieldIsRevoked, v)
}

func IsRevokedNEQ(v bool) predicate.AdminSession {
	return sql.FieldNEQ(FieldIsRevoked, v)
}

func IsRevokedIn(vs ...bool) predicate.AdminSession {
	return sql.FieldIn(FieldIsRevoked, vs...)
}

func IsRevokedNotIn(vs ...bool) predicate.AdminSession {
	return sql.FieldNotIn(FieldIsRevoked, vs...)
}

// ByIsRevoked sorts by is_revoked.
func ByIsRevoked(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldIsRevoked, opts...).ToFunc()
}

func CreatedAtEQ(v int64) predicate.AdminSession {
	return sql.FieldEQ(FieldCreatedAt, v)
}

func CreatedAtNEQ(v int64) predicate.AdminSession {
	return sql.FieldNEQ(FieldCreatedAt, v)
}

func CreatedAtGT(v int64) predicate.AdminSession {
	return sql.FieldGT(FieldCreatedAt, v)
}

func CreatedAtGTE(v int64) predicate.AdminSession {
	return sql.FieldGTE(FieldCreatedAt, v)
}

func CreatedAtLT(v int64) predicate.AdminSession {
	return sql.FieldLT(FieldCreatedAt, v)
}

func CreatedAtLTE(v int64) predicate.AdminSession {
	return sql.FieldLTE(FieldCreatedAt, v)
}

func CreatedAtIn(vs ...int64) predicate.AdminSession {
	return sql.FieldIn(FieldCreatedAt, vs...)
}

func CreatedAtNotIn(vs ...int64) predicate.AdminSession {
	return sql.FieldNotIn(FieldCreatedAt, vs...)
}

// ByCreatedAt sorts by created_at.
func ByCreatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldCreatedAt, opts...).ToFunc()
}

func UpdatedAtEQ(v int64) predicate.AdminSession {
	return sql.FieldEQ(FieldUpdatedAt, v)
}

func UpdatedAtNEQ(v int64) predicate.AdminSession {
	return sql.FieldNEQ(FieldUpdatedAt, v)
}

func UpdatedAtGT(v int64) predicate.AdminSession {
	return sql.FieldGT(FieldUpdatedAt, v)
}

func UpdatedAtGTE(v int64) predicate.AdminSession {
	return sql.FieldGTE(FieldUpdatedAt, v)
}

func UpdatedAtLT(v int64) predicate.AdminSession {
	return sql.FieldLT(FieldUpdatedAt, v)
}

func UpdatedAtLTE(v int64) predicate.AdminSession {
	return sql.FieldLTE(FieldUpdatedAt, v)
}

func UpdatedAtIn(vs ...int64) predicate.AdminSession {
	return sql.FieldIn(FieldUpdatedAt, vs...)
}

func UpdatedAtNotIn(vs ...int64) predicate.AdminSession {
	return sql.FieldNotIn(FieldUpdatedAt, vs...)
}

// ByUpdatedAt sorts by updated_at.
func ByUpdatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldUpdatedAt, opts...).ToFunc()
}

// Redact clears the sensitive fields of m in place and returns m.
func Redact(m *dbpb.AdminSession) *dbpb.AdminSession {
	if m != nil {
		m.SessionKey = ""
	}
	return m
}
