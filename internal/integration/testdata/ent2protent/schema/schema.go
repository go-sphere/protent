// Package schema has what TestEnt2Protent converts: one of each kind that ent has and
// protent stores in another way.
package schema

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	entschema "entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"entgo.io/ent/schema/mixin"
	"github.com/google/uuid"
)

// Now is registered by its name.
func Now() int64 { return time.Now().UnixMilli() }

// Token is registered by its name.
func Token() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }

func noSpace(name string) func(string) error {
	return func(s string) error {
		if strings.Contains(s, " ") {
			return errors.New(name + " has a space")
		}
		return nil
	}
}

// Times has the times of a row in milliseconds.
type Times struct{ mixin.Schema }

func (Times) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("created_at").DefaultFunc(Now).Immutable(),
		field.Int64("updated_at").DefaultFunc(Now).UpdateDefault(Now),
	}
}

// User is a person who can log in.
//
// It has the edges.
type User struct{ ent.Schema }

func (User) Mixin() []ent.Mixin { return []ent.Mixin{Times{}} }

func (User) Annotations() []entschema.Annotation {
	return []entschema.Annotation{
		entsql.Annotation{Table: "people", Checks: map[string]string{"age": "age >= 0"}},
	}
}

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").NotEmpty().MaxLen(40).Comment("The name others see."),
		field.String("email").Unique().Annotations(entsql.Annotation{Collation: "utf8mb4_general_ci"}),
		field.String("phone").Optional().NotEmpty(),
		field.String("code").Match(regexp.MustCompile("^[a-z]+$")).StorageKey("user_code"),
		field.String("token").DefaultFunc(Token).Sensitive(),
		field.String("invite").DefaultFunc(func() string { return "i" + Token() }),
		field.String("alias").MinLen(2).Validate(noSpace("alias")).Validate(func(s string) error { return nil }),
		field.Int("age").NonNegative(),
		field.Int8("level").Default(3),
		field.Int("points").Optional().Default(0),
		field.Bool("active").Default(true),
		field.Bool("banned").Default(false),
		field.Bool("notify").Optional().Default(true),
		field.Int64("seen_at").DefaultFunc(Now),
		field.Int64("polled_at").DefaultFunc(func() int64 { return time.Now().Unix() }),
		field.Enum("role").Values("admin", "read-only").Default("read-only"),
		field.Enum("plan").NamedValues("Free", "FREE", "Paid", "PAID"),
		field.Uint64("quota").Default(1 << 63),
		field.Text("bio").Optional(),
	}
}

func (User) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("pets", Pet.Type).Annotations(entsql.OnDelete(entsql.Cascade)),
		edge.To("groups", Group.Type),
		edge.To("friends", User.Type).Through("friendships", Friendship.Type),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("role", "seen_at").Annotations(entsql.DescColumns("seen_at")),
		index.Fields("name").StorageKey("by_name").Annotations(entsql.Prefix(8)),
		index.Fields("phone").Unique().Annotations(entsql.IndexWhere("phone IS NOT NULL")),
	}
}

type Pet struct{ ent.Schema }

func (Pet) Mixin() []ent.Mixin { return []ent.Mixin{mixin.Time{}} }

func (Pet) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).Default(uuid.New),
		field.Other("price", Price("")).SchemaType(map[string]string{
			dialect.MySQL: "decimal(10,2)", dialect.Postgres: "numeric(10,2)", dialect.SQLite: "real",
		}),
		field.Time("born"),
		field.Time("fed_at").Default(time.Now),
		field.Bytes("photo").MaxLen(1 << 20).Optional(),
		field.Bytes("chip").DefaultFunc(func() []byte { return []byte{} }),
		field.JSON("tag", &Tag{}).Optional(),
		field.JSON("tags", map[string][]Tag{}).Optional(),
		field.JSON("raw", json.RawMessage{}).Optional(),
		field.JSON("sizes", []int{}).Default([]int{1}),
		field.UUID("mother_id", uuid.UUID{}).Optional().Nillable(),
	}
}

func (Pet) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).Ref("pets").Unique().Required(),
		edge.To("kittens", Pet.Type).From("mother").Field("mother_id").Unique(),
	}
}

func (Pet) Hooks() []ent.Hook {
	return []ent.Hook{func(next ent.Mutator) ent.Mutator { return next }}
}

type Group struct{ ent.Schema }

func (Group) Edges() []ent.Edge {
	return []ent.Edge{edge.From("users", User.Type).Ref("groups")}
}

// Friendship has no id.
type Friendship struct{ ent.Schema }

func (Friendship) Annotations() []entschema.Annotation {
	return []entschema.Annotation{field.ID("user_id", "friend_id")}
}

func (Friendship) Fields() []ent.Field {
	return []ent.Field{field.Int("user_id"), field.Int("friend_id")}
}

func (Friendship) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("user", User.Type).Unique().Required().Field("user_id"),
		edge.To("friend", User.Type).Unique().Required().Field("friend_id"),
	}
}

type Adult struct{ ent.View }

func (Adult) Fields() []ent.Field { return []ent.Field{field.String("name")} }

// Price is a type that only ent stores.
type Price string

func (p *Price) Scan(v any) error {
	s, ok := v.(string)
	if !ok {
		return errors.New("not a string")
	}
	*p = Price(s)
	return nil
}

func (p Price) Value() (driver.Value, error) { return string(p), nil }

type Base struct {
	Name string
	ID   int64 `json:"ID"`
}

type Tag struct {
	Base
	ShortText string            `json:"shortText,omitempty"`
	At        *time.Time        `json:"at"`
	Count     *int              `json:"count"`
	Labels    map[string]string `json:"x-labels"`
	Parent    *Tag              `json:"parent"`
	Any       any               `json:"any"`
	Matrix    [][]int           `json:"matrix"`
	Hidden    string            `json:"-"`
}
