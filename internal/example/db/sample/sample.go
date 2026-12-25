// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package sample holds the names, predicates and order terms of the table samples.
package sample

import (
	"entgo.io/ent/dialect/sql"

	"time"

	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/enums"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

// Table is the name of the table.
const Table = "samples"

// Column names.
const (
	FieldId            = "id"
	FieldCode          = "code"
	FieldNote          = "note"
	FieldLang          = "lang"
	FieldI32           = "i32"
	FieldI64           = "i64"
	FieldU32           = "u32"
	FieldU64           = "u64"
	FieldF32           = "f32"
	FieldF64           = "f64"
	FieldFlag          = "flag"
	FieldBlob          = "blob"
	FieldKind          = "kind"
	FieldStatus        = "status"
	FieldOptStr        = "opt_str"
	FieldOptI64        = "opt_i64"
	FieldOptFlag       = "opt_flag"
	FieldOptBlob       = "opt_blob"
	FieldOptKind       = "opt_kind"
	FieldOptStatus     = "opt_status"
	FieldAt            = "at"
	FieldProfile       = "profile"
	FieldExtra         = "extra"
	FieldTags          = "tags"
	FieldNums          = "nums"
	FieldStatuses      = "statuses"
	FieldProfiles      = "profiles"
	FieldCounts        = "counts"
	FieldStatusById    = "status_by_id"
	FieldProfileByName = "profile_by_name"
	FieldParentId      = "parent_id"
	FieldCreatedAt     = "created_at"
	FieldUpdatedAt     = "updated_at"
)

// And matches the rows that match all predicates.
func And(ps ...predicate.Sample) predicate.Sample {
	return sql.AndPredicates(ps...)
}

// Or matches the rows that match at least one predicate, so Or() matches none.
func Or(ps ...predicate.Sample) predicate.Sample {
	return orm.Or(ps...)
}

// Not matches the rows that do not match the predicate.
func Not(p predicate.Sample) predicate.Sample {
	return sql.NotPredicates(p)
}

func IdEQ(v int64) predicate.Sample {
	return sql.FieldEQ(FieldId, v)
}

func IdNEQ(v int64) predicate.Sample {
	return sql.FieldNEQ(FieldId, v)
}

func IdGT(v int64) predicate.Sample {
	return sql.FieldGT(FieldId, v)
}

func IdGTE(v int64) predicate.Sample {
	return sql.FieldGTE(FieldId, v)
}

func IdLT(v int64) predicate.Sample {
	return sql.FieldLT(FieldId, v)
}

func IdLTE(v int64) predicate.Sample {
	return sql.FieldLTE(FieldId, v)
}

func IdIn(vs ...int64) predicate.Sample {
	return sql.FieldIn(FieldId, vs...)
}

func IdNotIn(vs ...int64) predicate.Sample {
	return sql.FieldNotIn(FieldId, vs...)
}

// ById sorts by id.
func ById(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldId, opts...).ToFunc()
}

func CodeEQ(v string) predicate.Sample {
	return sql.FieldEQ(FieldCode, v)
}

func CodeNEQ(v string) predicate.Sample {
	return sql.FieldNEQ(FieldCode, v)
}

func CodeGT(v string) predicate.Sample {
	return sql.FieldGT(FieldCode, v)
}

func CodeGTE(v string) predicate.Sample {
	return sql.FieldGTE(FieldCode, v)
}

func CodeLT(v string) predicate.Sample {
	return sql.FieldLT(FieldCode, v)
}

func CodeLTE(v string) predicate.Sample {
	return sql.FieldLTE(FieldCode, v)
}

func CodeIn(vs ...string) predicate.Sample {
	return sql.FieldIn(FieldCode, vs...)
}

func CodeNotIn(vs ...string) predicate.Sample {
	return sql.FieldNotIn(FieldCode, vs...)
}

func CodeContains(v string) predicate.Sample {
	return sql.FieldContains(FieldCode, v)
}

func CodeHasPrefix(v string) predicate.Sample {
	return sql.FieldHasPrefix(FieldCode, v)
}

func CodeHasSuffix(v string) predicate.Sample {
	return sql.FieldHasSuffix(FieldCode, v)
}

func CodeEqualFold(v string) predicate.Sample {
	return sql.FieldEqualFold(FieldCode, v)
}

func CodeContainsFold(v string) predicate.Sample {
	return sql.FieldContainsFold(FieldCode, v)
}

// ByCode sorts by code.
func ByCode(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldCode, opts...).ToFunc()
}

func NoteEQ(v string) predicate.Sample {
	return sql.FieldEQ(FieldNote, v)
}

func NoteNEQ(v string) predicate.Sample {
	return sql.FieldNEQ(FieldNote, v)
}

func NoteGT(v string) predicate.Sample {
	return sql.FieldGT(FieldNote, v)
}

func NoteGTE(v string) predicate.Sample {
	return sql.FieldGTE(FieldNote, v)
}

func NoteLT(v string) predicate.Sample {
	return sql.FieldLT(FieldNote, v)
}

func NoteLTE(v string) predicate.Sample {
	return sql.FieldLTE(FieldNote, v)
}

func NoteIn(vs ...string) predicate.Sample {
	return sql.FieldIn(FieldNote, vs...)
}

func NoteNotIn(vs ...string) predicate.Sample {
	return sql.FieldNotIn(FieldNote, vs...)
}

func NoteContains(v string) predicate.Sample {
	return sql.FieldContains(FieldNote, v)
}

func NoteHasPrefix(v string) predicate.Sample {
	return sql.FieldHasPrefix(FieldNote, v)
}

func NoteHasSuffix(v string) predicate.Sample {
	return sql.FieldHasSuffix(FieldNote, v)
}

func NoteEqualFold(v string) predicate.Sample {
	return sql.FieldEqualFold(FieldNote, v)
}

func NoteContainsFold(v string) predicate.Sample {
	return sql.FieldContainsFold(FieldNote, v)
}

// ByNote sorts by note.
func ByNote(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldNote, opts...).ToFunc()
}

func LangEQ(v string) predicate.Sample {
	return sql.FieldEQ(FieldLang, v)
}

func LangNEQ(v string) predicate.Sample {
	return sql.FieldNEQ(FieldLang, v)
}

func LangGT(v string) predicate.Sample {
	return sql.FieldGT(FieldLang, v)
}

func LangGTE(v string) predicate.Sample {
	return sql.FieldGTE(FieldLang, v)
}

func LangLT(v string) predicate.Sample {
	return sql.FieldLT(FieldLang, v)
}

func LangLTE(v string) predicate.Sample {
	return sql.FieldLTE(FieldLang, v)
}

func LangIn(vs ...string) predicate.Sample {
	return sql.FieldIn(FieldLang, vs...)
}

func LangNotIn(vs ...string) predicate.Sample {
	return sql.FieldNotIn(FieldLang, vs...)
}

func LangContains(v string) predicate.Sample {
	return sql.FieldContains(FieldLang, v)
}

func LangHasPrefix(v string) predicate.Sample {
	return sql.FieldHasPrefix(FieldLang, v)
}

func LangHasSuffix(v string) predicate.Sample {
	return sql.FieldHasSuffix(FieldLang, v)
}

func LangEqualFold(v string) predicate.Sample {
	return sql.FieldEqualFold(FieldLang, v)
}

func LangContainsFold(v string) predicate.Sample {
	return sql.FieldContainsFold(FieldLang, v)
}

// ByLang sorts by lang.
func ByLang(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldLang, opts...).ToFunc()
}

func I32EQ(v int32) predicate.Sample {
	return sql.FieldEQ(FieldI32, v)
}

func I32NEQ(v int32) predicate.Sample {
	return sql.FieldNEQ(FieldI32, v)
}

func I32GT(v int32) predicate.Sample {
	return sql.FieldGT(FieldI32, v)
}

func I32GTE(v int32) predicate.Sample {
	return sql.FieldGTE(FieldI32, v)
}

func I32LT(v int32) predicate.Sample {
	return sql.FieldLT(FieldI32, v)
}

func I32LTE(v int32) predicate.Sample {
	return sql.FieldLTE(FieldI32, v)
}

func I32In(vs ...int32) predicate.Sample {
	return sql.FieldIn(FieldI32, vs...)
}

func I32NotIn(vs ...int32) predicate.Sample {
	return sql.FieldNotIn(FieldI32, vs...)
}

// ByI32 sorts by i32.
func ByI32(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldI32, opts...).ToFunc()
}

func I64EQ(v int64) predicate.Sample {
	return sql.FieldEQ(FieldI64, v)
}

func I64NEQ(v int64) predicate.Sample {
	return sql.FieldNEQ(FieldI64, v)
}

func I64GT(v int64) predicate.Sample {
	return sql.FieldGT(FieldI64, v)
}

func I64GTE(v int64) predicate.Sample {
	return sql.FieldGTE(FieldI64, v)
}

func I64LT(v int64) predicate.Sample {
	return sql.FieldLT(FieldI64, v)
}

func I64LTE(v int64) predicate.Sample {
	return sql.FieldLTE(FieldI64, v)
}

func I64In(vs ...int64) predicate.Sample {
	return sql.FieldIn(FieldI64, vs...)
}

func I64NotIn(vs ...int64) predicate.Sample {
	return sql.FieldNotIn(FieldI64, vs...)
}

// ByI64 sorts by i64.
func ByI64(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldI64, opts...).ToFunc()
}

func U32EQ(v uint32) predicate.Sample {
	return sql.FieldEQ(FieldU32, v)
}

func U32NEQ(v uint32) predicate.Sample {
	return sql.FieldNEQ(FieldU32, v)
}

func U32GT(v uint32) predicate.Sample {
	return sql.FieldGT(FieldU32, v)
}

func U32GTE(v uint32) predicate.Sample {
	return sql.FieldGTE(FieldU32, v)
}

func U32LT(v uint32) predicate.Sample {
	return sql.FieldLT(FieldU32, v)
}

func U32LTE(v uint32) predicate.Sample {
	return sql.FieldLTE(FieldU32, v)
}

func U32In(vs ...uint32) predicate.Sample {
	return sql.FieldIn(FieldU32, vs...)
}

func U32NotIn(vs ...uint32) predicate.Sample {
	return sql.FieldNotIn(FieldU32, vs...)
}

// ByU32 sorts by u32.
func ByU32(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldU32, opts...).ToFunc()
}

func U64EQ(v uint64) predicate.Sample {
	return sql.FieldEQ(FieldU64, v)
}

func U64NEQ(v uint64) predicate.Sample {
	return sql.FieldNEQ(FieldU64, v)
}

func U64GT(v uint64) predicate.Sample {
	return sql.FieldGT(FieldU64, v)
}

func U64GTE(v uint64) predicate.Sample {
	return sql.FieldGTE(FieldU64, v)
}

func U64LT(v uint64) predicate.Sample {
	return sql.FieldLT(FieldU64, v)
}

func U64LTE(v uint64) predicate.Sample {
	return sql.FieldLTE(FieldU64, v)
}

func U64In(vs ...uint64) predicate.Sample {
	return sql.FieldIn(FieldU64, vs...)
}

func U64NotIn(vs ...uint64) predicate.Sample {
	return sql.FieldNotIn(FieldU64, vs...)
}

// ByU64 sorts by u64.
func ByU64(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldU64, opts...).ToFunc()
}

func F32EQ(v float32) predicate.Sample {
	return sql.FieldEQ(FieldF32, v)
}

func F32NEQ(v float32) predicate.Sample {
	return sql.FieldNEQ(FieldF32, v)
}

func F32GT(v float32) predicate.Sample {
	return sql.FieldGT(FieldF32, v)
}

func F32GTE(v float32) predicate.Sample {
	return sql.FieldGTE(FieldF32, v)
}

func F32LT(v float32) predicate.Sample {
	return sql.FieldLT(FieldF32, v)
}

func F32LTE(v float32) predicate.Sample {
	return sql.FieldLTE(FieldF32, v)
}

func F32In(vs ...float32) predicate.Sample {
	return sql.FieldIn(FieldF32, vs...)
}

func F32NotIn(vs ...float32) predicate.Sample {
	return sql.FieldNotIn(FieldF32, vs...)
}

// ByF32 sorts by f32.
func ByF32(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldF32, opts...).ToFunc()
}

func F64EQ(v float64) predicate.Sample {
	return sql.FieldEQ(FieldF64, v)
}

func F64NEQ(v float64) predicate.Sample {
	return sql.FieldNEQ(FieldF64, v)
}

func F64GT(v float64) predicate.Sample {
	return sql.FieldGT(FieldF64, v)
}

func F64GTE(v float64) predicate.Sample {
	return sql.FieldGTE(FieldF64, v)
}

func F64LT(v float64) predicate.Sample {
	return sql.FieldLT(FieldF64, v)
}

func F64LTE(v float64) predicate.Sample {
	return sql.FieldLTE(FieldF64, v)
}

func F64In(vs ...float64) predicate.Sample {
	return sql.FieldIn(FieldF64, vs...)
}

func F64NotIn(vs ...float64) predicate.Sample {
	return sql.FieldNotIn(FieldF64, vs...)
}

// ByF64 sorts by f64.
func ByF64(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldF64, opts...).ToFunc()
}

func FlagEQ(v bool) predicate.Sample {
	return sql.FieldEQ(FieldFlag, v)
}

func FlagNEQ(v bool) predicate.Sample {
	return sql.FieldNEQ(FieldFlag, v)
}

func FlagIn(vs ...bool) predicate.Sample {
	return sql.FieldIn(FieldFlag, vs...)
}

func FlagNotIn(vs ...bool) predicate.Sample {
	return sql.FieldNotIn(FieldFlag, vs...)
}

// ByFlag sorts by flag.
func ByFlag(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldFlag, opts...).ToFunc()
}

func KindEQ(v dbpb.Kind) predicate.Sample {
	return sql.FieldEQ(FieldKind, v)
}

func KindNEQ(v dbpb.Kind) predicate.Sample {
	return sql.FieldNEQ(FieldKind, v)
}

func KindIn(vs ...dbpb.Kind) predicate.Sample {
	return sql.FieldIn(FieldKind, vs...)
}

func KindNotIn(vs ...dbpb.Kind) predicate.Sample {
	return sql.FieldNotIn(FieldKind, vs...)
}

// ByKind sorts by kind.
func ByKind(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldKind, opts...).ToFunc()
}

func StatusEQ(v dbpb.Status) predicate.Sample {
	return sql.FieldEQ(FieldStatus, enums.Status.String(v))
}

func StatusNEQ(v dbpb.Status) predicate.Sample {
	return sql.FieldNEQ(FieldStatus, enums.Status.String(v))
}

func StatusIn(vs ...dbpb.Status) predicate.Sample {
	return sql.FieldIn(FieldStatus, enums.Status.Strings(vs...)...)
}

func StatusNotIn(vs ...dbpb.Status) predicate.Sample {
	return sql.FieldNotIn(FieldStatus, enums.Status.Strings(vs...)...)
}

// ByStatus sorts by status.
func ByStatus(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldStatus, opts...).ToFunc()
}

func OptStrEQ(v string) predicate.Sample {
	return sql.FieldEQ(FieldOptStr, v)
}

func OptStrNEQ(v string) predicate.Sample {
	return sql.FieldNEQ(FieldOptStr, v)
}

func OptStrGT(v string) predicate.Sample {
	return sql.FieldGT(FieldOptStr, v)
}

func OptStrGTE(v string) predicate.Sample {
	return sql.FieldGTE(FieldOptStr, v)
}

func OptStrLT(v string) predicate.Sample {
	return sql.FieldLT(FieldOptStr, v)
}

func OptStrLTE(v string) predicate.Sample {
	return sql.FieldLTE(FieldOptStr, v)
}

func OptStrIn(vs ...string) predicate.Sample {
	return sql.FieldIn(FieldOptStr, vs...)
}

func OptStrNotIn(vs ...string) predicate.Sample {
	return sql.FieldNotIn(FieldOptStr, vs...)
}

func OptStrContains(v string) predicate.Sample {
	return sql.FieldContains(FieldOptStr, v)
}

func OptStrHasPrefix(v string) predicate.Sample {
	return sql.FieldHasPrefix(FieldOptStr, v)
}

func OptStrHasSuffix(v string) predicate.Sample {
	return sql.FieldHasSuffix(FieldOptStr, v)
}

func OptStrEqualFold(v string) predicate.Sample {
	return sql.FieldEqualFold(FieldOptStr, v)
}

func OptStrContainsFold(v string) predicate.Sample {
	return sql.FieldContainsFold(FieldOptStr, v)
}

// ByOptStr sorts by opt_str.
func ByOptStr(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldOptStr, opts...).ToFunc()
}

func OptStrIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptStr)
}

func OptStrNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptStr)
}

func OptI64EQ(v int64) predicate.Sample {
	return sql.FieldEQ(FieldOptI64, v)
}

func OptI64NEQ(v int64) predicate.Sample {
	return sql.FieldNEQ(FieldOptI64, v)
}

func OptI64GT(v int64) predicate.Sample {
	return sql.FieldGT(FieldOptI64, v)
}

func OptI64GTE(v int64) predicate.Sample {
	return sql.FieldGTE(FieldOptI64, v)
}

func OptI64LT(v int64) predicate.Sample {
	return sql.FieldLT(FieldOptI64, v)
}

func OptI64LTE(v int64) predicate.Sample {
	return sql.FieldLTE(FieldOptI64, v)
}

func OptI64In(vs ...int64) predicate.Sample {
	return sql.FieldIn(FieldOptI64, vs...)
}

func OptI64NotIn(vs ...int64) predicate.Sample {
	return sql.FieldNotIn(FieldOptI64, vs...)
}

// ByOptI64 sorts by opt_i64.
func ByOptI64(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldOptI64, opts...).ToFunc()
}

func OptI64IsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptI64)
}

func OptI64NotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptI64)
}

func OptFlagEQ(v bool) predicate.Sample {
	return sql.FieldEQ(FieldOptFlag, v)
}

func OptFlagNEQ(v bool) predicate.Sample {
	return sql.FieldNEQ(FieldOptFlag, v)
}

func OptFlagIn(vs ...bool) predicate.Sample {
	return sql.FieldIn(FieldOptFlag, vs...)
}

func OptFlagNotIn(vs ...bool) predicate.Sample {
	return sql.FieldNotIn(FieldOptFlag, vs...)
}

// ByOptFlag sorts by opt_flag.
func ByOptFlag(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldOptFlag, opts...).ToFunc()
}

func OptFlagIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptFlag)
}

func OptFlagNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptFlag)
}

func OptBlobIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptBlob)
}

func OptBlobNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptBlob)
}

func OptKindEQ(v dbpb.Kind) predicate.Sample {
	return sql.FieldEQ(FieldOptKind, v)
}

func OptKindNEQ(v dbpb.Kind) predicate.Sample {
	return sql.FieldNEQ(FieldOptKind, v)
}

func OptKindIn(vs ...dbpb.Kind) predicate.Sample {
	return sql.FieldIn(FieldOptKind, vs...)
}

func OptKindNotIn(vs ...dbpb.Kind) predicate.Sample {
	return sql.FieldNotIn(FieldOptKind, vs...)
}

// ByOptKind sorts by opt_kind.
func ByOptKind(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldOptKind, opts...).ToFunc()
}

func OptKindIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptKind)
}

func OptKindNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptKind)
}

func OptStatusEQ(v dbpb.Status) predicate.Sample {
	return sql.FieldEQ(FieldOptStatus, enums.Status.String(v))
}

func OptStatusNEQ(v dbpb.Status) predicate.Sample {
	return sql.FieldNEQ(FieldOptStatus, enums.Status.String(v))
}

func OptStatusIn(vs ...dbpb.Status) predicate.Sample {
	return sql.FieldIn(FieldOptStatus, enums.Status.Strings(vs...)...)
}

func OptStatusNotIn(vs ...dbpb.Status) predicate.Sample {
	return sql.FieldNotIn(FieldOptStatus, enums.Status.Strings(vs...)...)
}

// ByOptStatus sorts by opt_status.
func ByOptStatus(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldOptStatus, opts...).ToFunc()
}

func OptStatusIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldOptStatus)
}

func OptStatusNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldOptStatus)
}

func AtEQ(v time.Time) predicate.Sample {
	return sql.FieldEQ(FieldAt, orm.Time(v))
}

func AtNEQ(v time.Time) predicate.Sample {
	return sql.FieldNEQ(FieldAt, orm.Time(v))
}

func AtGT(v time.Time) predicate.Sample {
	return sql.FieldGT(FieldAt, orm.Time(v))
}

func AtGTE(v time.Time) predicate.Sample {
	return sql.FieldGTE(FieldAt, orm.Time(v))
}

func AtLT(v time.Time) predicate.Sample {
	return sql.FieldLT(FieldAt, orm.Time(v))
}

func AtLTE(v time.Time) predicate.Sample {
	return sql.FieldLTE(FieldAt, orm.Time(v))
}

func AtIn(vs ...time.Time) predicate.Sample {
	return sql.FieldIn(FieldAt, orm.Times(vs...)...)
}

func AtNotIn(vs ...time.Time) predicate.Sample {
	return sql.FieldNotIn(FieldAt, orm.Times(vs...)...)
}

// ByAt sorts by at.
func ByAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldAt, opts...).ToFunc()
}

func AtIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldAt)
}

func AtNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldAt)
}

func ProfileIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldProfile)
}

func ProfileNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldProfile)
}

func ExtraIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldExtra)
}

func ExtraNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldExtra)
}

func ParentIdEQ(v int64) predicate.Sample {
	return sql.FieldEQ(FieldParentId, v)
}

func ParentIdNEQ(v int64) predicate.Sample {
	return sql.FieldNEQ(FieldParentId, v)
}

func ParentIdGT(v int64) predicate.Sample {
	return sql.FieldGT(FieldParentId, v)
}

func ParentIdGTE(v int64) predicate.Sample {
	return sql.FieldGTE(FieldParentId, v)
}

func ParentIdLT(v int64) predicate.Sample {
	return sql.FieldLT(FieldParentId, v)
}

func ParentIdLTE(v int64) predicate.Sample {
	return sql.FieldLTE(FieldParentId, v)
}

func ParentIdIn(vs ...int64) predicate.Sample {
	return sql.FieldIn(FieldParentId, vs...)
}

func ParentIdNotIn(vs ...int64) predicate.Sample {
	return sql.FieldNotIn(FieldParentId, vs...)
}

// ByParentId sorts by parent_id.
func ByParentId(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldParentId, opts...).ToFunc()
}

var refParentId = orm.Reference{Table: Table, Key: FieldId, Column: FieldParentId, RefTable: "samples", RefKey: "id"}

// HasParentId matches the rows whose parent_id points to an existing Sample.
func HasParentId() predicate.Sample {
	return orm.HasReferenced[predicate.Sample](refParentId)
}

// HasParentIdWith matches the rows whose parent_id points to a Sample that matches
// all predicates.
func HasParentIdWith(ps ...predicate.Sample) predicate.Sample {
	return orm.HasReferenced(refParentId, ps...)
}

func CreatedAtEQ(v time.Time) predicate.Sample {
	return sql.FieldEQ(FieldCreatedAt, orm.Time(v))
}

func CreatedAtNEQ(v time.Time) predicate.Sample {
	return sql.FieldNEQ(FieldCreatedAt, orm.Time(v))
}

func CreatedAtGT(v time.Time) predicate.Sample {
	return sql.FieldGT(FieldCreatedAt, orm.Time(v))
}

func CreatedAtGTE(v time.Time) predicate.Sample {
	return sql.FieldGTE(FieldCreatedAt, orm.Time(v))
}

func CreatedAtLT(v time.Time) predicate.Sample {
	return sql.FieldLT(FieldCreatedAt, orm.Time(v))
}

func CreatedAtLTE(v time.Time) predicate.Sample {
	return sql.FieldLTE(FieldCreatedAt, orm.Time(v))
}

func CreatedAtIn(vs ...time.Time) predicate.Sample {
	return sql.FieldIn(FieldCreatedAt, orm.Times(vs...)...)
}

func CreatedAtNotIn(vs ...time.Time) predicate.Sample {
	return sql.FieldNotIn(FieldCreatedAt, orm.Times(vs...)...)
}

// ByCreatedAt sorts by created_at.
func ByCreatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldCreatedAt, opts...).ToFunc()
}

func CreatedAtIsNil() predicate.Sample {
	return sql.FieldIsNull(FieldCreatedAt)
}

func CreatedAtNotNil() predicate.Sample {
	return sql.FieldNotNull(FieldCreatedAt)
}

func UpdatedAtEQ(v int64) predicate.Sample {
	return sql.FieldEQ(FieldUpdatedAt, v)
}

func UpdatedAtNEQ(v int64) predicate.Sample {
	return sql.FieldNEQ(FieldUpdatedAt, v)
}

func UpdatedAtGT(v int64) predicate.Sample {
	return sql.FieldGT(FieldUpdatedAt, v)
}

func UpdatedAtGTE(v int64) predicate.Sample {
	return sql.FieldGTE(FieldUpdatedAt, v)
}

func UpdatedAtLT(v int64) predicate.Sample {
	return sql.FieldLT(FieldUpdatedAt, v)
}

func UpdatedAtLTE(v int64) predicate.Sample {
	return sql.FieldLTE(FieldUpdatedAt, v)
}

func UpdatedAtIn(vs ...int64) predicate.Sample {
	return sql.FieldIn(FieldUpdatedAt, vs...)
}

func UpdatedAtNotIn(vs ...int64) predicate.Sample {
	return sql.FieldNotIn(FieldUpdatedAt, vs...)
}

// ByUpdatedAt sorts by updated_at.
func ByUpdatedAt(opts ...sql.OrderTermOption) func(*sql.Selector) {
	return sql.OrderByField(FieldUpdatedAt, opts...).ToFunc()
}

var refSampleParentId = orm.Reference{Table: "samples", Key: "id", Column: "parent_id", RefTable: Table, RefKey: FieldId}

// HasSampleByParentId matches the rows that the parent_id of a Sample points to.
func HasSampleByParentId() predicate.Sample {
	return orm.HasReferencing[predicate.Sample](refSampleParentId)
}

// HasSampleByParentIdWith matches the rows that the parent_id of a Sample matching
// all predicates points to.
func HasSampleByParentIdWith(ps ...predicate.Sample) predicate.Sample {
	return orm.HasReferencing(refSampleParentId, ps...)
}
