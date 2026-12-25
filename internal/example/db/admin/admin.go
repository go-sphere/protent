// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package admin holds the names, predicates and order terms of the table admins.
package admin

import (
	"entgo.io/ent/dialect/sql"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

// Table is the name of the table.
const Table = "admins"

// Column names.
const (
	FieldId        = "id"
	FieldUsername  = "username"
	FieldNickname  = "nickname"
	FieldAvatar    = "avatar"
	FieldPassword  = "password"
	FieldRoles     = "roles"
	FieldCreatedAt = "created_at"
	FieldUpdatedAt = "updated_at"
)

// And matches the rows that match all predicates.
func And(ps ...predicate.Admin) predicate.Admin {
	return sql.AndPredicates(ps...)
}

// Or matches the rows that match at least one predicate, so Or() matches none.
func Or(ps ...predicate.Admin) predicate.Admin {
	return orm.Or(ps...)
}

// Not matches the rows that do not match the predicate.
func Not(p predicate.Admin) predicate.Admin {
	return sql.NotPredicates(p)
}

func IdEQ(v int64) predicate.Admin {
	return sql.FieldEQ(FieldId, v)
}

func IdNEQ(v int64) predicate.Admin {
	return sql.FieldNEQ(FieldId, v)
}

func IdGT(v int64) predicate.Admin {
	return sql.FieldGT(FieldId, v)
}

func IdGTE(v int64) predicate.Admin {
	return sql.FieldGTE(FieldId, v)
}

func IdLT(v int64) predicate.Admin {
	return sql.FieldLT(FieldId, v)
}

func IdLTE(v int64) predicate.Admin {
	return sql.FieldLTE(FieldId, v)
}

func IdIn(vs ...int64) predicate.Admin {
	return sql.FieldIn(FieldId, vs...)
}

func IdNotIn(vs ...int64) predicate.Admin {
	return sql.FieldNotIn(FieldId, vs...)
}

// ById sorts by id.
func ById(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldId, opts...).ToFunc()
}

func UsernameEQ(v string) predicate.Admin {
	return sql.FieldEQ(FieldUsername, v)
}

func UsernameNEQ(v string) predicate.Admin {
	return sql.FieldNEQ(FieldUsername, v)
}

func UsernameGT(v string) predicate.Admin {
	return sql.FieldGT(FieldUsername, v)
}

func UsernameGTE(v string) predicate.Admin {
	return sql.FieldGTE(FieldUsername, v)
}

func UsernameLT(v string) predicate.Admin {
	return sql.FieldLT(FieldUsername, v)
}

func UsernameLTE(v string) predicate.Admin {
	return sql.FieldLTE(FieldUsername, v)
}

func UsernameIn(vs ...string) predicate.Admin {
	return sql.FieldIn(FieldUsername, vs...)
}

func UsernameNotIn(vs ...string) predicate.Admin {
	return sql.FieldNotIn(FieldUsername, vs...)
}

func UsernameContains(v string) predicate.Admin {
	return sql.FieldContains(FieldUsername, v)
}

func UsernameHasPrefix(v string) predicate.Admin {
	return sql.FieldHasPrefix(FieldUsername, v)
}

func UsernameHasSuffix(v string) predicate.Admin {
	return sql.FieldHasSuffix(FieldUsername, v)
}

func UsernameEqualFold(v string) predicate.Admin {
	return sql.FieldEqualFold(FieldUsername, v)
}

func UsernameContainsFold(v string) predicate.Admin {
	return sql.FieldContainsFold(FieldUsername, v)
}

// ByUsername sorts by username.
func ByUsername(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldUsername, opts...).ToFunc()
}

func NicknameEQ(v string) predicate.Admin {
	return sql.FieldEQ(FieldNickname, v)
}

func NicknameNEQ(v string) predicate.Admin {
	return sql.FieldNEQ(FieldNickname, v)
}

func NicknameGT(v string) predicate.Admin {
	return sql.FieldGT(FieldNickname, v)
}

func NicknameGTE(v string) predicate.Admin {
	return sql.FieldGTE(FieldNickname, v)
}

func NicknameLT(v string) predicate.Admin {
	return sql.FieldLT(FieldNickname, v)
}

func NicknameLTE(v string) predicate.Admin {
	return sql.FieldLTE(FieldNickname, v)
}

func NicknameIn(vs ...string) predicate.Admin {
	return sql.FieldIn(FieldNickname, vs...)
}

func NicknameNotIn(vs ...string) predicate.Admin {
	return sql.FieldNotIn(FieldNickname, vs...)
}

func NicknameContains(v string) predicate.Admin {
	return sql.FieldContains(FieldNickname, v)
}

func NicknameHasPrefix(v string) predicate.Admin {
	return sql.FieldHasPrefix(FieldNickname, v)
}

func NicknameHasSuffix(v string) predicate.Admin {
	return sql.FieldHasSuffix(FieldNickname, v)
}

func NicknameEqualFold(v string) predicate.Admin {
	return sql.FieldEqualFold(FieldNickname, v)
}

func NicknameContainsFold(v string) predicate.Admin {
	return sql.FieldContainsFold(FieldNickname, v)
}

// ByNickname sorts by nickname.
func ByNickname(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldNickname, opts...).ToFunc()
}

func AvatarEQ(v string) predicate.Admin {
	return sql.FieldEQ(FieldAvatar, v)
}

func AvatarNEQ(v string) predicate.Admin {
	return sql.FieldNEQ(FieldAvatar, v)
}

func AvatarGT(v string) predicate.Admin {
	return sql.FieldGT(FieldAvatar, v)
}

func AvatarGTE(v string) predicate.Admin {
	return sql.FieldGTE(FieldAvatar, v)
}

func AvatarLT(v string) predicate.Admin {
	return sql.FieldLT(FieldAvatar, v)
}

func AvatarLTE(v string) predicate.Admin {
	return sql.FieldLTE(FieldAvatar, v)
}

func AvatarIn(vs ...string) predicate.Admin {
	return sql.FieldIn(FieldAvatar, vs...)
}

func AvatarNotIn(vs ...string) predicate.Admin {
	return sql.FieldNotIn(FieldAvatar, vs...)
}

func AvatarContains(v string) predicate.Admin {
	return sql.FieldContains(FieldAvatar, v)
}

func AvatarHasPrefix(v string) predicate.Admin {
	return sql.FieldHasPrefix(FieldAvatar, v)
}

func AvatarHasSuffix(v string) predicate.Admin {
	return sql.FieldHasSuffix(FieldAvatar, v)
}

func AvatarEqualFold(v string) predicate.Admin {
	return sql.FieldEqualFold(FieldAvatar, v)
}

func AvatarContainsFold(v string) predicate.Admin {
	return sql.FieldContainsFold(FieldAvatar, v)
}

// ByAvatar sorts by avatar.
func ByAvatar(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldAvatar, opts...).ToFunc()
}

func PasswordEQ(v string) predicate.Admin {
	return sql.FieldEQ(FieldPassword, v)
}

func PasswordNEQ(v string) predicate.Admin {
	return sql.FieldNEQ(FieldPassword, v)
}

func PasswordGT(v string) predicate.Admin {
	return sql.FieldGT(FieldPassword, v)
}

func PasswordGTE(v string) predicate.Admin {
	return sql.FieldGTE(FieldPassword, v)
}

func PasswordLT(v string) predicate.Admin {
	return sql.FieldLT(FieldPassword, v)
}

func PasswordLTE(v string) predicate.Admin {
	return sql.FieldLTE(FieldPassword, v)
}

func PasswordIn(vs ...string) predicate.Admin {
	return sql.FieldIn(FieldPassword, vs...)
}

func PasswordNotIn(vs ...string) predicate.Admin {
	return sql.FieldNotIn(FieldPassword, vs...)
}

func PasswordContains(v string) predicate.Admin {
	return sql.FieldContains(FieldPassword, v)
}

func PasswordHasPrefix(v string) predicate.Admin {
	return sql.FieldHasPrefix(FieldPassword, v)
}

func PasswordHasSuffix(v string) predicate.Admin {
	return sql.FieldHasSuffix(FieldPassword, v)
}

func PasswordEqualFold(v string) predicate.Admin {
	return sql.FieldEqualFold(FieldPassword, v)
}

func PasswordContainsFold(v string) predicate.Admin {
	return sql.FieldContainsFold(FieldPassword, v)
}

// ByPassword sorts by password.
func ByPassword(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldPassword, opts...).ToFunc()
}

func CreatedAtEQ(v int64) predicate.Admin {
	return sql.FieldEQ(FieldCreatedAt, v)
}

func CreatedAtNEQ(v int64) predicate.Admin {
	return sql.FieldNEQ(FieldCreatedAt, v)
}

func CreatedAtGT(v int64) predicate.Admin {
	return sql.FieldGT(FieldCreatedAt, v)
}

func CreatedAtGTE(v int64) predicate.Admin {
	return sql.FieldGTE(FieldCreatedAt, v)
}

func CreatedAtLT(v int64) predicate.Admin {
	return sql.FieldLT(FieldCreatedAt, v)
}

func CreatedAtLTE(v int64) predicate.Admin {
	return sql.FieldLTE(FieldCreatedAt, v)
}

func CreatedAtIn(vs ...int64) predicate.Admin {
	return sql.FieldIn(FieldCreatedAt, vs...)
}

func CreatedAtNotIn(vs ...int64) predicate.Admin {
	return sql.FieldNotIn(FieldCreatedAt, vs...)
}

// ByCreatedAt sorts by created_at.
func ByCreatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldCreatedAt, opts...).ToFunc()
}

func UpdatedAtEQ(v int64) predicate.Admin {
	return sql.FieldEQ(FieldUpdatedAt, v)
}

func UpdatedAtNEQ(v int64) predicate.Admin {
	return sql.FieldNEQ(FieldUpdatedAt, v)
}

func UpdatedAtGT(v int64) predicate.Admin {
	return sql.FieldGT(FieldUpdatedAt, v)
}

func UpdatedAtGTE(v int64) predicate.Admin {
	return sql.FieldGTE(FieldUpdatedAt, v)
}

func UpdatedAtLT(v int64) predicate.Admin {
	return sql.FieldLT(FieldUpdatedAt, v)
}

func UpdatedAtLTE(v int64) predicate.Admin {
	return sql.FieldLTE(FieldUpdatedAt, v)
}

func UpdatedAtIn(vs ...int64) predicate.Admin {
	return sql.FieldIn(FieldUpdatedAt, vs...)
}

func UpdatedAtNotIn(vs ...int64) predicate.Admin {
	return sql.FieldNotIn(FieldUpdatedAt, vs...)
}

// ByUpdatedAt sorts by updated_at.
func ByUpdatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldUpdatedAt, opts...).ToFunc()
}

var refAdminSessionUid = orm.Reference{Table: "admin_sessions", Key: "id", Column: "uid", RefTable: Table, RefKey: FieldId}

// HasAdminSessionByUid matches the rows that the uid of a AdminSession points to.
func HasAdminSessionByUid() predicate.Admin {
	return orm.HasReferencing[predicate.AdminSession](refAdminSessionUid)
}

// HasAdminSessionByUidWith matches the rows that the uid of a AdminSession matching
// all predicates points to.
func HasAdminSessionByUidWith(ps ...predicate.AdminSession) predicate.Admin {
	return orm.HasReferencing(refAdminSessionUid, ps...)
}

// Redact clears the sensitive fields of m in place and returns m.
func Redact(m *dbpb.Admin) *dbpb.Admin {
	if m != nil {
		m.Password = ""
	}
	return m
}
