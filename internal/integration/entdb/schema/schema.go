// Package schema defines two tables of the contract tests in ent. The tests
// create a database with the code ent generates from it, and take it over.
package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/go-sphere/protent/internal/integration/dbpb"
)

type Admin struct {
	ent.Schema
}

func (Admin) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id").Unique().Immutable(),
		field.String("username").Unique().MinLen(1),
		field.String("nickname").Default(""),
		field.String("avatar").Optional(),
		field.String("password").Sensitive(),
		field.Strings("roles").Default([]string{}),
		field.Int64("created_at").Optional().Immutable().DefaultFunc(func() int64 { return time.Now().Unix() }),
		field.Int64("updated_at").Optional().DefaultFunc(func() int64 { return time.Now().Unix() }),
	}
}

type Sample struct {
	ent.Schema
}

func (Sample) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("code").Unique().MaxLen(32),
		field.Text("note").Optional(),
		field.String("lang").Default("en"),
		field.Int32("i32"),
		field.Int64("i64"),
		field.Uint32("u32"),
		field.Uint64("u64"),
		field.Float32("f32"),
		field.Float("f64"),
		field.Bool("flag").Default(false),
		field.Bytes("blob").Optional(),
		field.Int32("kind").Default(0),
		field.Enum("status").Values("paid", "closed").Optional(),
		field.String("opt_str").Optional().Nillable(),
		field.Int64("opt_i64").Optional().Nillable(),
		field.Bool("opt_flag").Optional().Nillable(),
		field.Enum("opt_status").Values("paid", "closed").Optional().Nillable(),
		field.Time("at").Optional(),
		field.JSON("profile", &dbpb.Profile{}).Optional(),
		field.JSON("extra", map[string]any{}).Optional(),
		field.Strings("tags").Optional(),
		field.JSON("nums", []int64{}),
		field.JSON("counts", map[string]int64{}).Optional(),
		field.Int64("parent_id").Optional(),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (Sample) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("children", Sample.Type).From("parent").Field("parent_id").Unique(),
	}
}

func (Sample) Indexes() []ent.Index {
	return []ent.Index{index.Fields("kind", "i64")}
}
