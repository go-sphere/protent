// Hand-written model of the code protoc-gen-sphere-orm will generate.

package db

import (
	"entgo.io/ent/dialect"
	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/db/setting"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

var settingTable = orm.NewTable(setting.Table, func(m *dbpb.Setting) *string { return &m.Id },
	&orm.Column[dbpb.Setting]{
		Name:     setting.FieldId,
		Codec:    orm.Scalar(func(m *dbpb.Setting) *string { return &m.Id }),
		Required: true,
	},
	&orm.Column[dbpb.Setting]{
		Name:  setting.FieldValue,
		Codec: orm.Bytes(func(m *dbpb.Setting) *[]byte { return &m.Value }),
	},
)

type (
	settingClient    = orm.TableClient[dbpb.Setting, predicate.Setting, string]
	settingCreate    = orm.Create[dbpb.Setting, string]
	settingUpdate    = orm.Update[dbpb.Setting, predicate.Setting, string]
	settingUpdateOne = orm.UpdateOne[dbpb.Setting, predicate.Setting, string]
	settingUpsert    = orm.Upsert[dbpb.Setting, string]
)

// SettingQuery builds a query on settings.
type SettingQuery = orm.Query[dbpb.Setting, predicate.Setting, string]

// SettingClient reads and writes settings.
type SettingClient struct {
	*settingClient
	drv dialect.Driver
}

func newSettingClient(drv dialect.Driver) *SettingClient {
	return &SettingClient{settingClient: orm.NewTableClient[dbpb.Setting, predicate.Setting](drv, settingTable), drv: drv}
}

// Create starts an INSERT of one row.
func (c *SettingClient) Create() *SettingCreate {
	b := &SettingCreate{settingCreate: orm.NewCreate(c.drv, settingTable)}
	b.settingSetters = settingSetters[*SettingCreate]{b.Mutation(), b}
	return b
}

// CreateBulk inserts the rows of several builders with one statement.
func (c *SettingClient) CreateBulk(builders ...*SettingCreate) *orm.CreateBulk[dbpb.Setting, string] {
	creates := make([]*orm.Create[dbpb.Setting, string], len(builders))
	for i, b := range builders {
		creates[i] = b.settingCreate
	}
	return orm.NewCreateBulk(c.drv, settingTable, creates)
}

// Update starts an UPDATE of every row that matches.
func (c *SettingClient) Update() *SettingUpdate {
	b := &SettingUpdate{settingUpdate: orm.NewUpdate[dbpb.Setting, predicate.Setting](c.drv, settingTable)}
	b.settingSetters = settingSetters[*SettingUpdate]{b.Mutation(), b}
	return b
}

// UpdateOneID starts an UPDATE of the row with the given primary key.
func (c *SettingClient) UpdateOneID(id string) *SettingUpdateOne {
	b := &SettingUpdateOne{settingUpdateOne: orm.NewUpdateOne[dbpb.Setting, predicate.Setting](c.drv, settingTable, id)}
	b.settingSetters = settingSetters[*SettingUpdateOne]{b.Mutation(), b}
	return b
}

// SettingCreate builds an INSERT of one row.
type SettingCreate struct {
	*settingCreate
	settingSetters[*SettingCreate]
}

// SetId sets id.
func (b *SettingCreate) SetId(v string) *SettingCreate {
	b.Mutation().Set(setting.FieldId, func(m *dbpb.Setting) { m.Id = v })
	return b
}

// OnConflictColumns updates or keeps the existing row if one of the unique
// columns is taken. MySQL and MariaDB ignore the columns: a conflict on any
// unique key counts.
func (b *SettingCreate) OnConflictColumns(columns ...string) *SettingUpsert {
	u := &SettingUpsert{settingUpsert: orm.NewUpsert(b.settingCreate, columns...)}
	u.settingSetters = settingSetters[*SettingUpsert]{u.Mutation(), u}
	return u
}

// SettingUpsert selects what happens to an existing row. Setters change it.
type SettingUpsert struct {
	*settingUpsert
	settingSetters[*SettingUpsert]
}

// UpdateNewValues writes the columns set on the create builder to the existing
// row, except the primary key and immutable columns.
func (u *SettingUpsert) UpdateNewValues() *SettingUpsert {
	u.UseNewValues()
	return u
}

// Ignore keeps the existing row as it is.
func (u *SettingUpsert) Ignore() *SettingUpsert {
	u.KeepExisting()
	return u
}

// SettingUpdate builds an UPDATE of every row that matches.
type SettingUpdate struct {
	*settingUpdate
	settingSetters[*SettingUpdate]
}

// Where adds predicates. All of them must match.
func (b *SettingUpdate) Where(ps ...predicate.Setting) *SettingUpdate {
	b.Filter(ps...)
	return b
}

// SettingUpdateOne builds an UPDATE of one row.
type SettingUpdateOne struct {
	*settingUpdateOne
	settingSetters[*SettingUpdateOne]
}

// Where adds predicates. All of them must match.
func (b *SettingUpdateOne) Where(ps ...predicate.Setting) *SettingUpdateOne {
	b.Filter(ps...)
	return b
}

// settingSetters holds the setters that the builder B shares with the others.
type settingSetters[B any] struct {
	mu *orm.Mutation[dbpb.Setting]
	b  B
}

// SetSetting copies the fields of a message, which is neither changed nor kept.
// See orm.Mutation.SetMessage for the fields that are left out.
func (s settingSetters[B]) SetSetting(m *dbpb.Setting, opts ...orm.SetOption) B {
	s.mu.SetMessage(m, opts...)
	return s.b
}

// SetValue sets value.
func (s settingSetters[B]) SetValue(v []byte) B {
	s.mu.Set(setting.FieldValue, func(m *dbpb.Setting) { m.Value = v })
	return s.b
}
