// Hand-written model of the code protoc-gen-sphere-orm will generate.

package db

import (
	"time"

	"entgo.io/ent/dialect"
	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/adminsession"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

var adminSessionTable = orm.NewTable(adminsession.Table, func(m *dbpb.AdminSession) *int64 { return &m.Id },
	&orm.Column[dbpb.AdminSession]{
		Name:     adminsession.FieldId,
		Codec:    orm.Scalar(func(m *dbpb.AdminSession) *int64 { return &m.Id }),
		OnCreate: func(m *dbpb.AdminSession, _ time.Time) { m.Id = defaultNextid() },
	},
	&orm.Column[dbpb.AdminSession]{
		Name:      adminsession.FieldUid,
		Codec:     orm.Scalar(func(m *dbpb.AdminSession) *int64 { return &m.Uid }),
		Immutable: true,
	},
	&orm.Column[dbpb.AdminSession]{
		Name:      adminsession.FieldSessionKey,
		Codec:     orm.Scalar(func(m *dbpb.AdminSession) *string { return &m.SessionKey }),
		Immutable: true,
		Sensitive: true,
		Size:      36,
	},
	&orm.Column[dbpb.AdminSession]{
		Name:      adminsession.FieldExpires,
		Codec:     orm.Scalar(func(m *dbpb.AdminSession) *int64 { return &m.Expires }),
		Immutable: true,
	},
	&orm.Column[dbpb.AdminSession]{
		Name:  adminsession.FieldIsRevoked,
		Codec: orm.Scalar(func(m *dbpb.AdminSession) *bool { return &m.IsRevoked }),
	},
	&orm.Column[dbpb.AdminSession]{
		Name:     adminsession.FieldCreatedAt,
		Codec:    orm.Scalar(func(m *dbpb.AdminSession) *int64 { return &m.CreatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.AdminSession, now time.Time) { m.CreatedAt = now.Unix() },
	},
	&orm.Column[dbpb.AdminSession]{
		Name:     adminsession.FieldUpdatedAt,
		Codec:    orm.Scalar(func(m *dbpb.AdminSession) *int64 { return &m.UpdatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.AdminSession, now time.Time) { m.UpdatedAt = now.Unix() },
		OnUpdate: func(m *dbpb.AdminSession, now time.Time) { m.UpdatedAt = now.Unix() },
	},
)

type (
	adminSessionClient    = orm.TableClient[dbpb.AdminSession, predicate.AdminSession, int64]
	adminSessionCreate    = orm.Create[dbpb.AdminSession, int64]
	adminSessionUpdate    = orm.Update[dbpb.AdminSession, predicate.AdminSession, int64]
	adminSessionUpdateOne = orm.UpdateOne[dbpb.AdminSession, predicate.AdminSession, int64]
	adminSessionUpsert    = orm.Upsert[dbpb.AdminSession, int64]
)

// AdminSessionQuery builds a query on admin_sessions.
type AdminSessionQuery = orm.Query[dbpb.AdminSession, predicate.AdminSession, int64]

// AdminSessionClient reads and writes admin_sessions.
type AdminSessionClient struct {
	*adminSessionClient
	drv dialect.Driver
}

func newAdminSessionClient(drv dialect.Driver) *AdminSessionClient {
	return &AdminSessionClient{adminSessionClient: orm.NewTableClient[dbpb.AdminSession, predicate.AdminSession](drv, adminSessionTable), drv: drv}
}

// Create starts an INSERT of one row.
func (c *AdminSessionClient) Create() *AdminSessionCreate {
	b := &AdminSessionCreate{adminSessionCreate: orm.NewCreate(c.drv, adminSessionTable)}
	b.adminSessionSetters = adminSessionSetters[*AdminSessionCreate]{b.Mutation(), b}
	return b
}

// CreateBulk inserts the rows of several builders with one statement.
func (c *AdminSessionClient) CreateBulk(builders ...*AdminSessionCreate) *orm.CreateBulk[dbpb.AdminSession, int64] {
	creates := make([]*orm.Create[dbpb.AdminSession, int64], len(builders))
	for i, b := range builders {
		creates[i] = b.adminSessionCreate
	}
	return orm.NewCreateBulk(c.drv, adminSessionTable, creates)
}

// Update starts an UPDATE of every row that matches.
func (c *AdminSessionClient) Update() *AdminSessionUpdate {
	b := &AdminSessionUpdate{adminSessionUpdate: orm.NewUpdate[dbpb.AdminSession, predicate.AdminSession](c.drv, adminSessionTable)}
	b.adminSessionSetters = adminSessionSetters[*AdminSessionUpdate]{b.Mutation(), b}
	return b
}

// UpdateOneID starts an UPDATE of the row with the given primary key.
func (c *AdminSessionClient) UpdateOneID(id int64) *AdminSessionUpdateOne {
	b := &AdminSessionUpdateOne{adminSessionUpdateOne: orm.NewUpdateOne[dbpb.AdminSession, predicate.AdminSession](c.drv, adminSessionTable, id)}
	b.adminSessionSetters = adminSessionSetters[*AdminSessionUpdateOne]{b.Mutation(), b}
	return b
}

// AdminSessionCreate builds an INSERT of one row.
type AdminSessionCreate struct {
	*adminSessionCreate
	adminSessionSetters[*AdminSessionCreate]
}

// SetId sets id.
func (b *AdminSessionCreate) SetId(v int64) *AdminSessionCreate {
	b.Mutation().Set(adminsession.FieldId, func(m *dbpb.AdminSession) { m.Id = v })
	return b
}

// SetUid sets uid.
func (b *AdminSessionCreate) SetUid(v int64) *AdminSessionCreate {
	b.Mutation().Set(adminsession.FieldUid, func(m *dbpb.AdminSession) { m.Uid = v })
	return b
}

// SetSessionKey sets session_key.
func (b *AdminSessionCreate) SetSessionKey(v string) *AdminSessionCreate {
	b.Mutation().Set(adminsession.FieldSessionKey, func(m *dbpb.AdminSession) { m.SessionKey = v })
	return b
}

// SetExpires sets expires.
func (b *AdminSessionCreate) SetExpires(v int64) *AdminSessionCreate {
	b.Mutation().Set(adminsession.FieldExpires, func(m *dbpb.AdminSession) { m.Expires = v })
	return b
}

// OnConflictColumns updates or keeps the existing row if one of the unique
// columns is taken. MySQL and MariaDB ignore the columns: a conflict on any
// unique key counts.
func (b *AdminSessionCreate) OnConflictColumns(columns ...string) *AdminSessionUpsert {
	u := &AdminSessionUpsert{adminSessionUpsert: orm.NewUpsert(b.adminSessionCreate, columns...)}
	u.adminSessionSetters = adminSessionSetters[*AdminSessionUpsert]{u.Mutation(), u}
	return u
}

// AdminSessionUpsert selects what happens to an existing row. Setters change it.
type AdminSessionUpsert struct {
	*adminSessionUpsert
	adminSessionSetters[*AdminSessionUpsert]
}

// UpdateNewValues writes the columns set on the create builder to the existing
// row, except the primary key and immutable columns.
func (u *AdminSessionUpsert) UpdateNewValues() *AdminSessionUpsert {
	u.UseNewValues()
	return u
}

// Ignore keeps the existing row as it is.
func (u *AdminSessionUpsert) Ignore() *AdminSessionUpsert {
	u.KeepExisting()
	return u
}

// AdminSessionUpdate builds an UPDATE of every row that matches.
type AdminSessionUpdate struct {
	*adminSessionUpdate
	adminSessionSetters[*AdminSessionUpdate]
}

// Where adds predicates. All of them must match.
func (b *AdminSessionUpdate) Where(ps ...predicate.AdminSession) *AdminSessionUpdate {
	b.Filter(ps...)
	return b
}

// AdminSessionUpdateOne builds an UPDATE of one row.
type AdminSessionUpdateOne struct {
	*adminSessionUpdateOne
	adminSessionSetters[*AdminSessionUpdateOne]
}

// Where adds predicates. All of them must match.
func (b *AdminSessionUpdateOne) Where(ps ...predicate.AdminSession) *AdminSessionUpdateOne {
	b.Filter(ps...)
	return b
}

// adminSessionSetters holds the setters that the builder B shares with the others.
type adminSessionSetters[B any] struct {
	mu *orm.Mutation[dbpb.AdminSession]
	b  B
}

// SetAdminSession copies the fields of a message, which is neither changed nor kept.
// See orm.Mutation.SetMessage for the fields that are left out.
func (s adminSessionSetters[B]) SetAdminSession(m *dbpb.AdminSession, opts ...orm.SetOption) B {
	s.mu.SetMessage(m, opts...)
	return s.b
}

// SetIsRevoked sets is_revoked.
func (s adminSessionSetters[B]) SetIsRevoked(v bool) B {
	s.mu.Set(adminsession.FieldIsRevoked, func(m *dbpb.AdminSession) { m.IsRevoked = v })
	return s.b
}

// SetCreatedAt sets created_at.
func (s adminSessionSetters[B]) SetCreatedAt(v int64) B {
	s.mu.Set(adminsession.FieldCreatedAt, func(m *dbpb.AdminSession) { m.CreatedAt = v })
	return s.b
}

// SetUpdatedAt sets updated_at.
func (s adminSessionSetters[B]) SetUpdatedAt(v int64) B {
	s.mu.Set(adminsession.FieldUpdatedAt, func(m *dbpb.AdminSession) { m.UpdatedAt = v })
	return s.b
}
