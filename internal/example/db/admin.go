// Hand-written model of the code protoc-gen-sphere-orm will generate.

package db

import (
	"time"

	"entgo.io/ent/dialect"
	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/db/admin"
	"github.com/go-sphere/orm/internal/example/db/predicate"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

var adminTable = orm.NewTable(admin.Table, func(m *dbpb.Admin) *int64 { return &m.Id },
	&orm.Column[dbpb.Admin]{
		Name:     admin.FieldId,
		Codec:    orm.Scalar(func(m *dbpb.Admin) *int64 { return &m.Id }),
		OnCreate: func(m *dbpb.Admin, _ time.Time) { m.Id = defaultNextid() },
	},
	&orm.Column[dbpb.Admin]{
		Name:     admin.FieldUsername,
		Codec:    orm.Scalar(func(m *dbpb.Admin) *string { return &m.Username }),
		Required: true,
	},
	&orm.Column[dbpb.Admin]{
		Name:  admin.FieldNickname,
		Codec: orm.Scalar(func(m *dbpb.Admin) *string { return &m.Nickname }),
	},
	&orm.Column[dbpb.Admin]{
		Name:  admin.FieldAvatar,
		Codec: orm.Scalar(func(m *dbpb.Admin) *string { return &m.Avatar }),
	},
	&orm.Column[dbpb.Admin]{
		Name:      admin.FieldPassword,
		Codec:     orm.Scalar(func(m *dbpb.Admin) *string { return &m.Password }),
		Sensitive: true,
		Required:  true,
	},
	&orm.Column[dbpb.Admin]{
		Name:  admin.FieldRoles,
		Codec: orm.List(func(m *dbpb.Admin) *[]string { return &m.Roles }),
	},
	&orm.Column[dbpb.Admin]{
		Name:     admin.FieldCreatedAt,
		Codec:    orm.Scalar(func(m *dbpb.Admin) *int64 { return &m.CreatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.Admin, now time.Time) { m.CreatedAt = now.Unix() },
	},
	&orm.Column[dbpb.Admin]{
		Name:     admin.FieldUpdatedAt,
		Codec:    orm.Scalar(func(m *dbpb.Admin) *int64 { return &m.UpdatedAt }),
		AutoTime: true,
		OnCreate: func(m *dbpb.Admin, now time.Time) { m.UpdatedAt = now.Unix() },
		OnUpdate: func(m *dbpb.Admin, now time.Time) { m.UpdatedAt = now.Unix() },
	},
)

type (
	adminClient    = orm.TableClient[dbpb.Admin, predicate.Admin, int64]
	adminCreate    = orm.Create[dbpb.Admin, int64]
	adminUpdate    = orm.Update[dbpb.Admin, predicate.Admin, int64]
	adminUpdateOne = orm.UpdateOne[dbpb.Admin, predicate.Admin, int64]
	adminUpsert    = orm.Upsert[dbpb.Admin, int64]
)

// AdminQuery builds a query on admins.
type AdminQuery = orm.Query[dbpb.Admin, predicate.Admin, int64]

// AdminClient reads and writes admins.
type AdminClient struct {
	*adminClient
	drv dialect.Driver
}

func newAdminClient(drv dialect.Driver) *AdminClient {
	return &AdminClient{adminClient: orm.NewTableClient[dbpb.Admin, predicate.Admin](drv, adminTable), drv: drv}
}

// Create starts an INSERT of one row.
func (c *AdminClient) Create() *AdminCreate {
	b := &AdminCreate{adminCreate: orm.NewCreate(c.drv, adminTable)}
	b.adminSetters = adminSetters[*AdminCreate]{b.Mutation(), b}
	return b
}

// CreateBulk inserts the rows of several builders with one statement.
func (c *AdminClient) CreateBulk(builders ...*AdminCreate) *orm.CreateBulk[dbpb.Admin, int64] {
	creates := make([]*orm.Create[dbpb.Admin, int64], len(builders))
	for i, b := range builders {
		creates[i] = b.adminCreate
	}
	return orm.NewCreateBulk(c.drv, adminTable, creates)
}

// Update starts an UPDATE of every row that matches.
func (c *AdminClient) Update() *AdminUpdate {
	b := &AdminUpdate{adminUpdate: orm.NewUpdate[dbpb.Admin, predicate.Admin](c.drv, adminTable)}
	b.adminSetters = adminSetters[*AdminUpdate]{b.Mutation(), b}
	return b
}

// UpdateOneID starts an UPDATE of the row with the given primary key.
func (c *AdminClient) UpdateOneID(id int64) *AdminUpdateOne {
	b := &AdminUpdateOne{adminUpdateOne: orm.NewUpdateOne[dbpb.Admin, predicate.Admin](c.drv, adminTable, id)}
	b.adminSetters = adminSetters[*AdminUpdateOne]{b.Mutation(), b}
	return b
}

// AdminCreate builds an INSERT of one row.
type AdminCreate struct {
	*adminCreate
	adminSetters[*AdminCreate]
}

// SetId sets id.
func (b *AdminCreate) SetId(v int64) *AdminCreate {
	b.Mutation().Set(admin.FieldId, func(m *dbpb.Admin) { m.Id = v })
	return b
}

// OnConflictColumns updates or keeps the existing row if one of the unique
// columns is taken. MySQL and MariaDB ignore the columns: a conflict on any
// unique key counts.
func (b *AdminCreate) OnConflictColumns(columns ...string) *AdminUpsert {
	u := &AdminUpsert{adminUpsert: orm.NewUpsert(b.adminCreate, columns...)}
	u.adminSetters = adminSetters[*AdminUpsert]{u.Mutation(), u}
	return u
}

// AdminUpsert selects what happens to an existing row. Setters change it.
type AdminUpsert struct {
	*adminUpsert
	adminSetters[*AdminUpsert]
}

// UpdateNewValues writes the columns set on the create builder to the existing
// row, except the primary key and immutable columns.
func (u *AdminUpsert) UpdateNewValues() *AdminUpsert {
	u.UseNewValues()
	return u
}

// Ignore keeps the existing row as it is.
func (u *AdminUpsert) Ignore() *AdminUpsert {
	u.KeepExisting()
	return u
}

// AdminUpdate builds an UPDATE of every row that matches.
type AdminUpdate struct {
	*adminUpdate
	adminSetters[*AdminUpdate]
}

// Where adds predicates. All of them must match.
func (b *AdminUpdate) Where(ps ...predicate.Admin) *AdminUpdate {
	b.Filter(ps...)
	return b
}

// AdminUpdateOne builds an UPDATE of one row.
type AdminUpdateOne struct {
	*adminUpdateOne
	adminSetters[*AdminUpdateOne]
}

// Where adds predicates. All of them must match.
func (b *AdminUpdateOne) Where(ps ...predicate.Admin) *AdminUpdateOne {
	b.Filter(ps...)
	return b
}

// adminSetters holds the setters that the builder B shares with the others.
type adminSetters[B any] struct {
	mu *orm.Mutation[dbpb.Admin]
	b  B
}

// SetAdmin copies the fields of a message, which is neither changed nor kept.
// See orm.Mutation.SetMessage for the fields that are left out.
func (s adminSetters[B]) SetAdmin(m *dbpb.Admin, opts ...orm.SetOption) B {
	s.mu.SetMessage(m, opts...)
	return s.b
}

// SetUsername sets username.
func (s adminSetters[B]) SetUsername(v string) B {
	s.mu.Set(admin.FieldUsername, func(m *dbpb.Admin) { m.Username = v })
	return s.b
}

// SetNickname sets nickname.
func (s adminSetters[B]) SetNickname(v string) B {
	s.mu.Set(admin.FieldNickname, func(m *dbpb.Admin) { m.Nickname = v })
	return s.b
}

// SetAvatar sets avatar.
func (s adminSetters[B]) SetAvatar(v string) B {
	s.mu.Set(admin.FieldAvatar, func(m *dbpb.Admin) { m.Avatar = v })
	return s.b
}

// SetPassword sets password.
func (s adminSetters[B]) SetPassword(v string) B {
	s.mu.Set(admin.FieldPassword, func(m *dbpb.Admin) { m.Password = v })
	return s.b
}

// SetRoles sets roles.
func (s adminSetters[B]) SetRoles(v []string) B {
	s.mu.Set(admin.FieldRoles, func(m *dbpb.Admin) { m.Roles = v })
	return s.b
}

// SetCreatedAt sets created_at.
func (s adminSetters[B]) SetCreatedAt(v int64) B {
	s.mu.Set(admin.FieldCreatedAt, func(m *dbpb.Admin) { m.CreatedAt = v })
	return s.b
}

// SetUpdatedAt sets updated_at.
func (s adminSetters[B]) SetUpdatedAt(v int64) B {
	s.mu.Set(admin.FieldUpdatedAt, func(m *dbpb.Admin) { m.UpdatedAt = v })
	return s.b
}
