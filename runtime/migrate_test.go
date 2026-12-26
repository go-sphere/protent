package runtime

import (
	"reflect"
	"testing"

	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
)

func TestFitsMySQL(t *testing.T) {
	for _, tt := range []struct {
		typ   field.Type
		own   string
		value any
		want  bool
	}{
		{field.TypeString, "", "a", true},
		{field.TypeString, "varchar(10)", "", true},
		{field.TypeString, "ENUM('a','b')", "a", true},
		{field.TypeString, "ENUM('a','b')", "", false},
		{field.TypeString, "decimal(10,2)", "", false},
		{field.TypeString, "json", "{}", false},
		{field.TypeString, "MEDIUMTEXT", "a", false},
		{field.TypeBool, "tinyint(1)", false, true},
		{field.TypeBool, "bit(1)", false, false},
		{field.TypeBytes, "binary(16)", "", false},
		{field.TypeBytes, "varbinary(16)", "", true},
		{field.TypeInt64, "int unsigned", 0, true},
	} {
		c := &schema.Column{Type: tt.typ, SchemaType: map[string]string{dialect.MySQL: tt.own}, Default: tt.value}
		if got := fitsMySQL(c); got != tt.want {
			t.Errorf("fitsMySQL(%s %q default %#v) = %t", tt.typ, tt.own, tt.value, got)
		}
	}
}

func TestLongDefaults(t *testing.T) {
	text := &atlas.StringType{T: "longtext"}
	for _, tt := range []struct {
		version string
		typ     atlas.Type
		value   any
		want    string // empty for no default
	}{
		{"8.0.13", text, "a b", "(_utf8mb4'a b')"},
		{"8.4.9-log", text, "it's", "(0x69742773)"},
		{"8.4.9", text, "é", "(0xc3a9)"},
		{"8.0.12", text, "a", ""},
		{"5.7.44", text, "a", ""},
		{"11.4.2-MariaDB-ubu2404", text, `it's \`, `'it''s \'`},
		{"8.4.9", &atlas.JSONType{T: "json"}, "[]", "(_utf8mb4'[]')"},
		{"8.4.9", &atlas.JSONType{T: "json"}, "", ""},
		{"8.4.9", &atlas.BinaryType{T: "blob"}, "", "(_utf8mb4'')"},
		{"8.4.9", &atlas.StringType{T: "varchar"}, "a", ""},
		{"8.4.9", text, nil, ""},
	} {
		tables := []*schema.Table{{Name: "t", Columns: []*schema.Column{{Name: "c", Default: tt.value}}}}
		c := atlas.NewColumn("c").SetType(tt.typ)
		desired := atlas.New("app").AddTables(atlas.NewTable("t").AddColumns(c))
		diff := longDefaults(tables, tt.version)(schema.DiffFunc(func(_, _ *atlas.Schema) ([]atlas.Change, error) { return nil, nil }))
		if _, err := diff.Diff(atlas.New("app"), desired); err != nil {
			t.Fatal(err)
		}
		got := ""
		if x, ok := c.Default.(*atlas.RawExpr); ok {
			got = x.X
		}
		if got != tt.want {
			t.Errorf("%s, %T, %#v: %s, want %s", tt.version, tt.typ, tt.value, got, tt.want)
		}
	}
}

func TestFitPostgres(t *testing.T) {
	name := &schema.Column{Name: "name", Type: field.TypeString, Collation: "utf8mb4_bin", Default: "a"}
	price := &schema.Column{Name: "price", Type: field.TypeString, SchemaType: map[string]string{dialect.Postgres: "numeric"}, Default: ""}
	blob := &schema.Column{Name: "blob", Type: field.TypeBytes, Default: "é"}
	long := map[string]uint{"name": 10}
	index := func(ant entsql.IndexAnnotation, columns ...*schema.Column) *schema.Index {
		return &schema.Index{Columns: columns, Annotation: &ant}
	}
	table := &schema.Table{
		Columns: []*schema.Column{name, price, blob},
		Indexes: []*schema.Index{
			index(entsql.IndexAnnotation{PrefixColumns: long, DescColumns: map[string]bool{"name": true}}, name, price),
			index(entsql.IndexAnnotation{PrefixColumns: long, DescColumns: map[string]bool{"price": true}}, price, name, blob),
			index(entsql.IndexAnnotation{Where: "price > 0"}, name, price),
		},
	}
	fitPostgres(table)
	if name.Collation != "" || name.Default != "a" || price.Default != nil || blob.Default != `\xc3a9` {
		t.Errorf("columns: %+v, %+v, %+v", name, price, blob)
	}
	want := []*schema.Index{
		index(entsql.IndexAnnotation{Type: "HASH"}, name),
		index(entsql.IndexAnnotation{DescColumns: map[string]bool{"price": true}}, price),
		index(entsql.IndexAnnotation{Where: "price > 0"}, name, price),
	}
	for i := range want {
		if got := table.Indexes[i]; !reflect.DeepEqual(got.Columns, want[i].Columns) || !reflect.DeepEqual(got.Annotation, want[i].Annotation) {
			t.Errorf("index %d: %d columns, %+v", i, len(got.Columns), got.Annotation)
		}
	}
}

func TestMissed(t *testing.T) {
	enum := &atlas.EnumType{T: "enum", Values: []string{"a"}}
	for _, tt := range []struct {
		typ   atlas.Type
		value any
		want  bool
	}{
		{&atlas.StringType{T: "text"}, "", false},
		{&atlas.StringType{T: "text"}, "a", true},
		{enum, "", true},
		{&atlas.JSONType{T: "json"}, "[]", false},
		{&atlas.IntegerType{T: "int"}, 0, false},
		{&atlas.IntegerType{T: "int"}, 5, true},
		{&atlas.BoolType{T: "bool"}, false, false},
		{&atlas.StringType{T: "text"}, nil, false},
	} {
		if got := missed(atlas.NewColumn("c").SetType(tt.typ), tt.value); got != tt.want {
			t.Errorf("missed(%T, %#v) = %t", tt.typ, tt.value, got)
		}
	}
}
