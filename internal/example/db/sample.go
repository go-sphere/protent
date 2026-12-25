// Hand-written model of the code protoc-gen-sphere-orm will generate.

package db

import (
	"time"

	"entgo.io/ent/dialect"
	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/enums"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/db/sample"
	"github.com/go-sphere/orm/internal/example/dbpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var sampleTable = orm.NewTable(sample.Table, func(m *dbpb.Sample) *int64 { return &m.Id },
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldId,
		Codec: orm.Scalar(func(m *dbpb.Sample) *int64 { return &m.Id }),
	},
	&orm.Column[dbpb.Sample]{
		Name:     sample.FieldCode,
		Codec:    orm.Scalar(func(m *dbpb.Sample) *string { return &m.Code }),
		Required: true,
		Size:     32,
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldNote,
		Codec: orm.Scalar(func(m *dbpb.Sample) *string { return &m.Note }),
	},
	&orm.Column[dbpb.Sample]{
		Name:     sample.FieldLang,
		Codec:    orm.Scalar(func(m *dbpb.Sample) *string { return &m.Lang }),
		OnCreate: func(m *dbpb.Sample, _ time.Time) { m.Lang = "en" },
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldI32,
		Codec: orm.Scalar(func(m *dbpb.Sample) *int32 { return &m.I32 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldI64,
		Codec: orm.Scalar(func(m *dbpb.Sample) *int64 { return &m.I64 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldU32,
		Codec: orm.Scalar(func(m *dbpb.Sample) *uint32 { return &m.U32 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldU64,
		Codec: orm.Scalar(func(m *dbpb.Sample) *uint64 { return &m.U64 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldF32,
		Codec: orm.Scalar(func(m *dbpb.Sample) *float32 { return &m.F32 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldF64,
		Codec: orm.Scalar(func(m *dbpb.Sample) *float64 { return &m.F64 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldFlag,
		Codec: orm.Scalar(func(m *dbpb.Sample) *bool { return &m.Flag }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldBlob,
		Codec: orm.Bytes(func(m *dbpb.Sample) *[]byte { return &m.Blob }),
		Size:  100000,
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldKind,
		Codec: orm.Scalar(func(m *dbpb.Sample) *dbpb.Kind { return &m.Kind }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldStatus,
		Codec: orm.EnumString(enums.Status, func(m *dbpb.Sample) *dbpb.Status { return &m.Status }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptStr,
		Codec: orm.Optional(func(m *dbpb.Sample) **string { return &m.OptStr }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptI64,
		Codec: orm.Optional(func(m *dbpb.Sample) **int64 { return &m.OptI64 }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptFlag,
		Codec: orm.Optional(func(m *dbpb.Sample) **bool { return &m.OptFlag }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptBlob,
		Codec: orm.OptionalBytes(func(m *dbpb.Sample) *[]byte { return &m.OptBlob }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptKind,
		Codec: orm.Optional(func(m *dbpb.Sample) **dbpb.Kind { return &m.OptKind }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldOptStatus,
		Codec: orm.OptionalEnumString(enums.Status, func(m *dbpb.Sample) **dbpb.Status { return &m.OptStatus }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldAt,
		Codec: orm.Timestamp(func(m *dbpb.Sample) **timestamppb.Timestamp { return &m.At }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldProfile,
		Codec: orm.Message(func(m *dbpb.Sample) **dbpb.Profile { return &m.Profile }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldExtra,
		Codec: orm.Message(func(m *dbpb.Sample) **structpb.Struct { return &m.Extra }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldTags,
		Codec: orm.List(func(m *dbpb.Sample) *[]string { return &m.Tags }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldNums,
		Codec: orm.List(func(m *dbpb.Sample) *[]int64 { return &m.Nums }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldStatuses,
		Codec: orm.EnumStringList(enums.Status, func(m *dbpb.Sample) *[]dbpb.Status { return &m.Statuses }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldProfiles,
		Codec: orm.MessageList(func(m *dbpb.Sample) *[]*dbpb.Profile { return &m.Profiles }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldCounts,
		Codec: orm.Map(func(m *dbpb.Sample) *map[string]int64 { return &m.Counts }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldStatusById,
		Codec: orm.EnumStringMap(enums.Status, func(m *dbpb.Sample) *map[int64]dbpb.Status { return &m.StatusById }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldProfileByName,
		Codec: orm.MessageMap(func(m *dbpb.Sample) *map[string]*dbpb.Profile { return &m.ProfileByName }),
	},
	&orm.Column[dbpb.Sample]{
		Name:  sample.FieldParentId,
		Codec: orm.Scalar(func(m *dbpb.Sample) *int64 { return &m.ParentId }),
	},
	&orm.Column[dbpb.Sample]{
		Name:     sample.FieldCreatedAt,
		Codec:    orm.Timestamp(func(m *dbpb.Sample) **timestamppb.Timestamp { return &m.CreatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.Sample, now time.Time) { m.CreatedAt = timestamppb.New(now) },
	},
	&orm.Column[dbpb.Sample]{
		Name:     sample.FieldUpdatedAt,
		Codec:    orm.Scalar(func(m *dbpb.Sample) *int64 { return &m.UpdatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.Sample, now time.Time) { m.UpdatedAt = now.UnixMilli() },
		OnUpdate: func(m *dbpb.Sample, now time.Time) { m.UpdatedAt = now.UnixMilli() },
	},
)

type (
	sampleClient    = orm.TableClient[dbpb.Sample, predicate.Sample, int64]
	sampleCreate    = orm.Create[dbpb.Sample, int64]
	sampleUpdate    = orm.Update[dbpb.Sample, predicate.Sample, int64]
	sampleUpdateOne = orm.UpdateOne[dbpb.Sample, predicate.Sample, int64]
	sampleUpsert    = orm.Upsert[dbpb.Sample, int64]
)

// SampleQuery builds a query on samples.
type SampleQuery = orm.Query[dbpb.Sample, predicate.Sample, int64]

// SampleClient reads and writes samples.
type SampleClient struct {
	*sampleClient
	drv dialect.Driver
}

func newSampleClient(drv dialect.Driver) *SampleClient {
	return &SampleClient{sampleClient: orm.NewTableClient[dbpb.Sample, predicate.Sample](drv, sampleTable), drv: drv}
}

// Create starts an INSERT of one row.
func (c *SampleClient) Create() *SampleCreate {
	b := &SampleCreate{sampleCreate: orm.NewCreate(c.drv, sampleTable)}
	b.sampleSetters = sampleSetters[*SampleCreate]{b.Mutation(), b}
	return b
}

// CreateBulk inserts the rows of several builders with one statement.
func (c *SampleClient) CreateBulk(builders ...*SampleCreate) *orm.CreateBulk[dbpb.Sample, int64] {
	creates := make([]*orm.Create[dbpb.Sample, int64], len(builders))
	for i, b := range builders {
		creates[i] = b.sampleCreate
	}
	return orm.NewCreateBulk(c.drv, sampleTable, creates)
}

// Update starts an UPDATE of every row that matches.
func (c *SampleClient) Update() *SampleUpdate {
	b := &SampleUpdate{sampleUpdate: orm.NewUpdate[dbpb.Sample, predicate.Sample](c.drv, sampleTable)}
	b.sampleSetters = sampleSetters[*SampleUpdate]{b.Mutation(), b}
	b.sampleAdders = sampleAdders[*SampleUpdate]{b.Mutation(), b}
	return b
}

// UpdateOneID starts an UPDATE of the row with the given primary key.
func (c *SampleClient) UpdateOneID(id int64) *SampleUpdateOne {
	b := &SampleUpdateOne{sampleUpdateOne: orm.NewUpdateOne[dbpb.Sample, predicate.Sample](c.drv, sampleTable, id)}
	b.sampleSetters = sampleSetters[*SampleUpdateOne]{b.Mutation(), b}
	b.sampleAdders = sampleAdders[*SampleUpdateOne]{b.Mutation(), b}
	return b
}

// SampleCreate builds an INSERT of one row.
type SampleCreate struct {
	*sampleCreate
	sampleSetters[*SampleCreate]
}

// SetId sets id.
func (b *SampleCreate) SetId(v int64) *SampleCreate {
	b.Mutation().Set(sample.FieldId, func(m *dbpb.Sample) { m.Id = v })
	return b
}

// OnConflictColumns updates or keeps the existing row if one of the unique
// columns is taken. MySQL and MariaDB ignore the columns: a conflict on any
// unique key counts.
func (b *SampleCreate) OnConflictColumns(columns ...string) *SampleUpsert {
	u := &SampleUpsert{sampleUpsert: orm.NewUpsert(b.sampleCreate, columns...)}
	u.sampleSetters = sampleSetters[*SampleUpsert]{u.Mutation(), u}
	u.sampleAdders = sampleAdders[*SampleUpsert]{u.Mutation(), u}
	return u
}

// SampleUpsert selects what happens to an existing row. Setters change it.
type SampleUpsert struct {
	*sampleUpsert
	sampleSetters[*SampleUpsert]
	sampleAdders[*SampleUpsert]
}

// UpdateNewValues writes the columns set on the create builder to the existing
// row, except the primary key and immutable columns.
func (u *SampleUpsert) UpdateNewValues() *SampleUpsert {
	u.UseNewValues()
	return u
}

// Ignore keeps the existing row as it is.
func (u *SampleUpsert) Ignore() *SampleUpsert {
	u.KeepExisting()
	return u
}

// SampleUpdate builds an UPDATE of every row that matches.
type SampleUpdate struct {
	*sampleUpdate
	sampleSetters[*SampleUpdate]
	sampleAdders[*SampleUpdate]
}

// Where adds predicates. All of them must match.
func (b *SampleUpdate) Where(ps ...predicate.Sample) *SampleUpdate {
	b.Filter(ps...)
	return b
}

// SampleUpdateOne builds an UPDATE of one row.
type SampleUpdateOne struct {
	*sampleUpdateOne
	sampleSetters[*SampleUpdateOne]
	sampleAdders[*SampleUpdateOne]
}

// Where adds predicates. All of them must match.
func (b *SampleUpdateOne) Where(ps ...predicate.Sample) *SampleUpdateOne {
	b.Filter(ps...)
	return b
}

// sampleSetters holds the setters that the builder B shares with the others.
type sampleSetters[B any] struct {
	mu *orm.Mutation[dbpb.Sample]
	b  B
}

// SetSample copies the fields of a message, which is neither changed nor kept.
// See orm.Mutation.SetMessage for the fields that are left out.
func (s sampleSetters[B]) SetSample(m *dbpb.Sample, opts ...orm.SetOption) B {
	s.mu.SetMessage(m, opts...)
	return s.b
}

// SetCode sets code.
func (s sampleSetters[B]) SetCode(v string) B {
	s.mu.Set(sample.FieldCode, func(m *dbpb.Sample) { m.Code = v })
	return s.b
}

// SetNote sets note.
func (s sampleSetters[B]) SetNote(v string) B {
	s.mu.Set(sample.FieldNote, func(m *dbpb.Sample) { m.Note = v })
	return s.b
}

// SetLang sets lang.
func (s sampleSetters[B]) SetLang(v string) B {
	s.mu.Set(sample.FieldLang, func(m *dbpb.Sample) { m.Lang = v })
	return s.b
}

// SetI32 sets i32.
func (s sampleSetters[B]) SetI32(v int32) B {
	s.mu.Set(sample.FieldI32, func(m *dbpb.Sample) { m.I32 = v })
	return s.b
}

// SetI64 sets i64.
func (s sampleSetters[B]) SetI64(v int64) B {
	s.mu.Set(sample.FieldI64, func(m *dbpb.Sample) { m.I64 = v })
	return s.b
}

// SetU32 sets u32.
func (s sampleSetters[B]) SetU32(v uint32) B {
	s.mu.Set(sample.FieldU32, func(m *dbpb.Sample) { m.U32 = v })
	return s.b
}

// SetU64 sets u64.
func (s sampleSetters[B]) SetU64(v uint64) B {
	s.mu.Set(sample.FieldU64, func(m *dbpb.Sample) { m.U64 = v })
	return s.b
}

// SetF32 sets f32.
func (s sampleSetters[B]) SetF32(v float32) B {
	s.mu.Set(sample.FieldF32, func(m *dbpb.Sample) { m.F32 = v })
	return s.b
}

// SetF64 sets f64.
func (s sampleSetters[B]) SetF64(v float64) B {
	s.mu.Set(sample.FieldF64, func(m *dbpb.Sample) { m.F64 = v })
	return s.b
}

// SetFlag sets flag.
func (s sampleSetters[B]) SetFlag(v bool) B {
	s.mu.Set(sample.FieldFlag, func(m *dbpb.Sample) { m.Flag = v })
	return s.b
}

// SetBlob sets blob.
func (s sampleSetters[B]) SetBlob(v []byte) B {
	s.mu.Set(sample.FieldBlob, func(m *dbpb.Sample) { m.Blob = v })
	return s.b
}

// SetKind sets kind.
func (s sampleSetters[B]) SetKind(v dbpb.Kind) B {
	s.mu.Set(sample.FieldKind, func(m *dbpb.Sample) { m.Kind = v })
	return s.b
}

// SetStatus sets status.
func (s sampleSetters[B]) SetStatus(v dbpb.Status) B {
	s.mu.Set(sample.FieldStatus, func(m *dbpb.Sample) { m.Status = v })
	return s.b
}

// SetOptStr sets opt_str.
func (s sampleSetters[B]) SetOptStr(v string) B {
	s.mu.Set(sample.FieldOptStr, func(m *dbpb.Sample) { m.OptStr = &v })
	return s.b
}

// ClearOptStr sets opt_str to NULL.
func (s sampleSetters[B]) ClearOptStr() B {
	s.mu.Set(sample.FieldOptStr, func(m *dbpb.Sample) { m.OptStr = nil })
	return s.b
}

// SetOptI64 sets opt_i64.
func (s sampleSetters[B]) SetOptI64(v int64) B {
	s.mu.Set(sample.FieldOptI64, func(m *dbpb.Sample) { m.OptI64 = &v })
	return s.b
}

// ClearOptI64 sets opt_i64 to NULL.
func (s sampleSetters[B]) ClearOptI64() B {
	s.mu.Set(sample.FieldOptI64, func(m *dbpb.Sample) { m.OptI64 = nil })
	return s.b
}

// SetOptFlag sets opt_flag.
func (s sampleSetters[B]) SetOptFlag(v bool) B {
	s.mu.Set(sample.FieldOptFlag, func(m *dbpb.Sample) { m.OptFlag = &v })
	return s.b
}

// ClearOptFlag sets opt_flag to NULL.
func (s sampleSetters[B]) ClearOptFlag() B {
	s.mu.Set(sample.FieldOptFlag, func(m *dbpb.Sample) { m.OptFlag = nil })
	return s.b
}

// SetOptBlob sets opt_blob.
func (s sampleSetters[B]) SetOptBlob(v []byte) B {
	s.mu.Set(sample.FieldOptBlob, func(m *dbpb.Sample) { m.OptBlob = v })
	return s.b
}

// ClearOptBlob sets opt_blob to NULL.
func (s sampleSetters[B]) ClearOptBlob() B {
	s.mu.Set(sample.FieldOptBlob, func(m *dbpb.Sample) { m.OptBlob = nil })
	return s.b
}

// SetOptKind sets opt_kind.
func (s sampleSetters[B]) SetOptKind(v dbpb.Kind) B {
	s.mu.Set(sample.FieldOptKind, func(m *dbpb.Sample) { m.OptKind = &v })
	return s.b
}

// ClearOptKind sets opt_kind to NULL.
func (s sampleSetters[B]) ClearOptKind() B {
	s.mu.Set(sample.FieldOptKind, func(m *dbpb.Sample) { m.OptKind = nil })
	return s.b
}

// SetOptStatus sets opt_status.
func (s sampleSetters[B]) SetOptStatus(v dbpb.Status) B {
	s.mu.Set(sample.FieldOptStatus, func(m *dbpb.Sample) { m.OptStatus = &v })
	return s.b
}

// ClearOptStatus sets opt_status to NULL.
func (s sampleSetters[B]) ClearOptStatus() B {
	s.mu.Set(sample.FieldOptStatus, func(m *dbpb.Sample) { m.OptStatus = nil })
	return s.b
}

// SetAt sets at.
func (s sampleSetters[B]) SetAt(v *timestamppb.Timestamp) B {
	s.mu.Set(sample.FieldAt, func(m *dbpb.Sample) { m.At = v })
	return s.b
}

// ClearAt sets at to NULL.
func (s sampleSetters[B]) ClearAt() B {
	s.mu.Set(sample.FieldAt, func(m *dbpb.Sample) { m.At = nil })
	return s.b
}

// SetProfile sets profile.
func (s sampleSetters[B]) SetProfile(v *dbpb.Profile) B {
	s.mu.Set(sample.FieldProfile, func(m *dbpb.Sample) { m.Profile = v })
	return s.b
}

// ClearProfile sets profile to NULL.
func (s sampleSetters[B]) ClearProfile() B {
	s.mu.Set(sample.FieldProfile, func(m *dbpb.Sample) { m.Profile = nil })
	return s.b
}

// SetExtra sets extra.
func (s sampleSetters[B]) SetExtra(v *structpb.Struct) B {
	s.mu.Set(sample.FieldExtra, func(m *dbpb.Sample) { m.Extra = v })
	return s.b
}

// ClearExtra sets extra to NULL.
func (s sampleSetters[B]) ClearExtra() B {
	s.mu.Set(sample.FieldExtra, func(m *dbpb.Sample) { m.Extra = nil })
	return s.b
}

// SetTags sets tags.
func (s sampleSetters[B]) SetTags(v []string) B {
	s.mu.Set(sample.FieldTags, func(m *dbpb.Sample) { m.Tags = v })
	return s.b
}

// SetNums sets nums.
func (s sampleSetters[B]) SetNums(v []int64) B {
	s.mu.Set(sample.FieldNums, func(m *dbpb.Sample) { m.Nums = v })
	return s.b
}

// SetStatuses sets statuses.
func (s sampleSetters[B]) SetStatuses(v []dbpb.Status) B {
	s.mu.Set(sample.FieldStatuses, func(m *dbpb.Sample) { m.Statuses = v })
	return s.b
}

// SetProfiles sets profiles.
func (s sampleSetters[B]) SetProfiles(v []*dbpb.Profile) B {
	s.mu.Set(sample.FieldProfiles, func(m *dbpb.Sample) { m.Profiles = v })
	return s.b
}

// SetCounts sets counts.
func (s sampleSetters[B]) SetCounts(v map[string]int64) B {
	s.mu.Set(sample.FieldCounts, func(m *dbpb.Sample) { m.Counts = v })
	return s.b
}

// SetStatusById sets status_by_id.
func (s sampleSetters[B]) SetStatusById(v map[int64]dbpb.Status) B {
	s.mu.Set(sample.FieldStatusById, func(m *dbpb.Sample) { m.StatusById = v })
	return s.b
}

// SetProfileByName sets profile_by_name.
func (s sampleSetters[B]) SetProfileByName(v map[string]*dbpb.Profile) B {
	s.mu.Set(sample.FieldProfileByName, func(m *dbpb.Sample) { m.ProfileByName = v })
	return s.b
}

// SetParentId sets parent_id.
func (s sampleSetters[B]) SetParentId(v int64) B {
	s.mu.Set(sample.FieldParentId, func(m *dbpb.Sample) { m.ParentId = v })
	return s.b
}

// SetCreatedAt sets created_at.
func (s sampleSetters[B]) SetCreatedAt(v *timestamppb.Timestamp) B {
	s.mu.Set(sample.FieldCreatedAt, func(m *dbpb.Sample) { m.CreatedAt = v })
	return s.b
}

// ClearCreatedAt sets created_at to NULL.
func (s sampleSetters[B]) ClearCreatedAt() B {
	s.mu.Set(sample.FieldCreatedAt, func(m *dbpb.Sample) { m.CreatedAt = nil })
	return s.b
}

// SetUpdatedAt sets updated_at.
func (s sampleSetters[B]) SetUpdatedAt(v int64) B {
	s.mu.Set(sample.FieldUpdatedAt, func(m *dbpb.Sample) { m.UpdatedAt = v })
	return s.b
}

// sampleAdders holds the increments of the builders that update rows.
type sampleAdders[B any] struct {
	mu *orm.Mutation[dbpb.Sample]
	b  B
}

// AddI32 adds v to i32. NULL counts as 0.
func (s sampleAdders[B]) AddI32(v int32) B {
	s.mu.AddInt(sample.FieldI32, int64(v))
	return s.b
}

// AddI64 adds v to i64. NULL counts as 0.
func (s sampleAdders[B]) AddI64(v int64) B {
	s.mu.AddInt(sample.FieldI64, v)
	return s.b
}

// AddU32 adds v to u32. NULL counts as 0.
func (s sampleAdders[B]) AddU32(v int32) B {
	s.mu.AddInt(sample.FieldU32, int64(v))
	return s.b
}

// AddU64 adds v to u64. NULL counts as 0.
func (s sampleAdders[B]) AddU64(v int64) B {
	s.mu.AddInt(sample.FieldU64, v)
	return s.b
}

// AddF32 adds v to f32. NULL counts as 0.
func (s sampleAdders[B]) AddF32(v float32) B {
	s.mu.AddFloat(sample.FieldF32, float64(v))
	return s.b
}

// AddF64 adds v to f64. NULL counts as 0.
func (s sampleAdders[B]) AddF64(v float64) B {
	s.mu.AddFloat(sample.FieldF64, v)
	return s.b
}

// AddOptI64 adds v to opt_i64. NULL counts as 0.
func (s sampleAdders[B]) AddOptI64(v int64) B {
	s.mu.AddInt(sample.FieldOptI64, v)
	return s.b
}

// AddParentId adds v to parent_id. NULL counts as 0.
func (s sampleAdders[B]) AddParentId(v int64) B {
	s.mu.AddInt(sample.FieldParentId, v)
	return s.b
}
