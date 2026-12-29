package protent_test

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

func jsonWhere(t *testing.T, d string, pred func(*sql.Selector)) (string, []any) {
	t.Helper()
	b := sql.Dialect(d)
	s := b.Select("*").From(b.Table("items"))
	pred(s)
	query, args := s.Query()
	if err := s.Err(); err != nil {
		t.Fatalf("%s: unexpected selector error: %v (query=%q)", d, err, query)
	}
	_, cond, _ := strings.Cut(query, " WHERE ")
	return cond, args
}

func makeTestEnums(t *testing.T) (strEnum, numEnum protoreflect.EnumType) {
	t.Helper()
	optsPaid := &descriptorpb.EnumValueOptions{}
	proto.SetExtension(optsPaid, protentpb.E_EnumString, "paid")
	optsClosed := &descriptorpb.EnumValueOptions{}
	proto.SetExtension(optsClosed, protentpb.E_EnumString, "closed")

	fdp := &descriptorpb.FileDescriptorProto{
		Name:    proto.String("test_enum.proto"),
		Package: proto.String("test"),
		Syntax:  proto.String("proto3"),
		EnumType: []*descriptorpb.EnumDescriptorProto{
			{
				Name: proto.String("PayStatus"),
				Value: []*descriptorpb.EnumValueDescriptorProto{
					{Name: proto.String("PAY_STATUS_UNSPECIFIED"), Number: proto.Int32(0)},
					{Name: proto.String("PAY_STATUS_PAID"), Number: proto.Int32(1), Options: optsPaid},
					{Name: proto.String("PAY_STATUS_CLOSED"), Number: proto.Int32(2), Options: optsClosed},
				},
			},
			{
				Name: proto.String("Priority"),
				Value: []*descriptorpb.EnumValueDescriptorProto{
					{Name: proto.String("PRIORITY_UNSPECIFIED"), Number: proto.Int32(0)},
					{Name: proto.String("PRIORITY_HIGH"), Number: proto.Int32(1)},
				},
			},
		},
	}
	fd, err := protodesc.NewFile(fdp, nil)
	if err != nil {
		t.Fatal(err)
	}
	return dynamicpb.NewEnumType(fd.Enums().Get(0)), dynamicpb.NewEnumType(fd.Enums().Get(1))
}

func TestJSONDialectsSQL(t *testing.T) {
	strEnum, numEnum := makeTestEnums(t)

	for name, tt := range map[string]struct {
		dialect string
		pred    func(*sql.Selector)
		want    string
		args    []any
	}{
		"HasKey empty path": {
			dialect.Postgres,
			protent.JSONHasKey("meta"),
			`"items"."meta" IS NOT NULL`,
			nil,
		},
		"HasKey Postgres": {
			dialect.Postgres,
			protent.JSONHasKey("meta", "user", 0, "a.b"),
			`("items"."meta" -> CAST($1 AS text) -> CAST($2 AS integer) -> CAST($3 AS text)) IS NOT NULL`,
			[]any{"user", int64(0), "a.b"},
		},
		"HasKey MySQL": {
			dialect.MySQL,
			protent.JSONHasKey("meta", "user", 0, "a.b"),
			"JSON_CONTAINS_PATH(`items`.`meta`, 'one', ?) = 1",
			[]any{`$."user"[0]."a.b"`},
		},
		"HasKey SQLite": {
			dialect.SQLite,
			protent.JSONHasKey("meta", "user", 0, "a.b"),
			"JSON_TYPE(`items`.`meta`, ?) IS NOT NULL",
			[]any{`$."user"[0]."a.b"`},
		},
		"IsNull Postgres": {
			dialect.Postgres,
			protent.JSONIsNull("meta", "k"),
			`("items"."meta" -> CAST($1 AS text)) = 'null'::jsonb`,
			[]any{"k"},
		},
		"IsNotNull MySQL": {
			dialect.MySQL,
			protent.JSONIsNotNull("meta", "k"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) <> 'NULL'",
			[]any{`$."k"`},
		},
		"IsNotNull Postgres": {
			dialect.Postgres,
			protent.JSONIsNotNull("meta", "k"),
			`(("items"."meta" -> CAST($1 AS text)) IS NOT NULL AND ("items"."meta" -> CAST($2 AS text)) <> 'null'::jsonb)`,
			[]any{"k", "k"},
		},
		"EQ string MySQL": {
			dialect.MySQL,
			protent.JSONEQ("meta", "alice", "name"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) = 'STRING' AND JSON_UNQUOTE(JSON_EXTRACT(`items`.`meta`, ?)) COLLATE utf8mb4_bin = ?",
			[]any{`$."name"`, `$."name"`, "alice"},
		},
		"EQ string Postgres root": {
			dialect.Postgres,
			protent.JSONEQ("meta", "alice"),
			`jsonb_typeof("items"."meta") = 'string' AND ("items"."meta" #>> '{}') = $1`,
			[]any{"alice"},
		},
		"EQ bool SQLite": {
			dialect.SQLite,
			protent.JSONEQ("meta", true, "active"),
			"JSON_TYPE(`items`.`meta`, ?) = 'true'",
			[]any{`$."active"`},
		},
		"NEQ bool SQLite": {
			dialect.SQLite,
			protent.JSONNEQ("meta", true, "active"),
			"JSON_TYPE(`items`.`meta`, ?) = 'false'",
			[]any{`$."active"`},
		},
		"NEQ bool MySQL": {
			dialect.MySQL,
			protent.JSONNEQ("meta", true, "active"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) = 'BOOLEAN' AND (CASE WHEN JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) = 'BOOLEAN' THEN JSON_UNQUOTE(JSON_EXTRACT(`items`.`meta`, ?)) END) <> ?",
			[]any{`$."active"`, `$."active"`, `$."active"`, "true"},
		},
		"EQ bool Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONEQ("meta", true, "active"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'boolean' THEN (("items"."meta" ->> CAST($2 AS text)))::boolean END) = $3`,
			[]any{"active", "active", true},
		},
		"NEQ bool Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONNEQ("meta", true, "active"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'boolean' THEN (("items"."meta" ->> CAST($2 AS text)))::boolean END) <> $3`,
			[]any{"active", "active", true},
		},
		"EQ int32 Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONEQ("meta", int32(7), "count"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'number' THEN (("items"."meta" ->> CAST($2 AS text)))::numeric END) = $3`,
			[]any{"count", "count", int32(7)},
		},
		"NEQ float64 Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONNEQ("meta", 9.5, "price"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'number' THEN (("items"."meta" ->> CAST($2 AS text)))::double precision END) <> $3`,
			[]any{"price", "price", 9.5},
		},
		"EQ int32 MySQL includes UNSIGNED INTEGER": {
			dialect.MySQL,
			protent.JSONEQ("meta", int32(7), "count"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) IN ('INTEGER', 'UNSIGNED INTEGER', 'DOUBLE', 'DECIMAL') AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."count"`, `$."count"`, int32(7)},
		},
		"GT float64 Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONGT("meta", 9.5, "price"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'number' THEN (("items"."meta" ->> CAST($2 AS text)))::double precision END) > $3`,
			[]any{"price", "price", 9.5},
		},
		"EQ int64 protojson-aware SQLite": {
			dialect.SQLite,
			protent.JSONEQ("meta", int64(42), "user_id"),
			"JSON_TYPE(`items`.`meta`, ?) IN ('integer', 'text') AND CAST(JSON_EXTRACT(`items`.`meta`, ?) AS TEXT) = ?",
			[]any{`$."user_id"`, `$."user_id"`, "42"},
		},
		"GT int64 Postgres CASE guard": {
			dialect.Postgres,
			protent.JSONGT("meta", int64(42), "user_id"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) IN ('number', 'string') AND ("items"."meta" ->> CAST($2 AS text)) ~ $3 THEN (("items"."meta" ->> CAST($4 AS text)))::numeric END) > CAST($5 AS numeric)`,
			[]any{"user_id", "user_id", "^-?[0-9]+$", "user_id", "42"},
		},
		"NEQ int64 Postgres rejects float guard": {
			dialect.Postgres,
			protent.JSONNEQ("meta", int64(42), "user_id"),
			`(jsonb_typeof(("items"."meta" -> CAST($1 AS text))) IN ('number', 'string') AND ("items"."meta" ->> CAST($2 AS text)) ~ $3) AND ("items"."meta" ->> CAST($4 AS text)) <> $5`,
			[]any{"user_id", "user_id", "^-?[0-9]+$", "user_id", "42"},
		},
		"LTE uint64 MySQL DECIMAL guard": {
			dialect.MySQL,
			protent.JSONLTE("meta", uint64(99), "seq"),
			"(CASE WHEN (JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) IN ('INTEGER', 'UNSIGNED INTEGER', 'STRING') AND JSON_UNQUOTE(JSON_EXTRACT(`items`.`meta`, ?)) COLLATE utf8mb4_bin REGEXP ?) THEN CAST(JSON_UNQUOTE(JSON_EXTRACT(`items`.`meta`, ?)) AS DECIMAL(65, 0)) END) <= CAST(? AS DECIMAL(65, 0))",
			[]any{`$."seq"`, `$."seq"`, "^[0-9]+$", `$."seq"`, "99"},
		},
		"Contains int64 Postgres": {
			dialect.Postgres,
			protent.JSONContains("tags", int64(42)),
			`jsonb_typeof("items"."tags") = 'array' AND ("items"."tags" @> CAST($1 AS jsonb) OR "items"."tags" @> CAST($2 AS jsonb))`,
			[]any{"[42]", `["42"]`},
		},
		"Contains string MySQL": {
			dialect.MySQL,
			protent.JSONContains("tags", "go", "items"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`tags`, ?)) = 'ARRAY' AND JSON_CONTAINS(`items`.`tags`, ?, ?) = 1",
			[]any{`$."items"`, `"go"`, `$."items"`},
		},
		"Contains string SQLite": {
			dialect.SQLite,
			protent.JSONContains("tags", "go"),
			"JSON_TYPE(`items`.`tags`, ?) = 'array' AND EXISTS (SELECT 1 FROM JSON_EACH(`items`.`tags`, ?) WHERE type = 'text' AND value = ?)",
			[]any{"$", "$", "go"},
		},
		"StringContains SQLite escaped": {
			dialect.SQLite,
			protent.JSONStringContains("meta", `a%_\b`, "bio"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) LIKE ? ESCAPE ?",
			[]any{`$."bio"`, `$."bio"`, `%a\%\_\\b%`, `\`},
		},
		"StringHasPrefix MySQL collate": {
			dialect.MySQL,
			protent.JSONStringHasPrefix("meta", "Go_", "title"),
			"JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) = 'STRING' AND JSON_UNQUOTE(JSON_EXTRACT(`items`.`meta`, ?)) COLLATE utf8mb4_bin LIKE ?",
			[]any{`$."title"`, `$."title"`, `Go\_%`},
		},
		"StringHasSuffix Postgres": {
			dialect.Postgres,
			protent.JSONStringHasSuffix("meta", ".go", "path"),
			`jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'string' AND ("items"."meta" ->> CAST($2 AS text)) LIKE $3 ESCAPE $4`,
			[]any{"path", "path", "%.go", `\`},
		},
		"LenEQ Postgres": {
			dialect.Postgres,
			protent.JSONLenEQ("meta", 3, "tags"),
			`(CASE WHEN jsonb_typeof(("items"."meta" -> CAST($1 AS text))) = 'array' THEN jsonb_array_length(("items"."meta" -> CAST($2 AS text))) END) = $3`,
			[]any{"tags", "tags", 3},
		},
		"LenGT MySQL": {
			dialect.MySQL,
			protent.JSONLenGT("meta", 0),
			"(CASE WHEN JSON_TYPE(JSON_EXTRACT(`items`.`meta`, ?)) = 'ARRAY' THEN JSON_LENGTH(`items`.`meta`, ?) END) > ?",
			[]any{"$", "$", 0},
		},
		"LenLTE SQLite": {
			dialect.SQLite,
			protent.JSONLenLTE("meta", 5, "arr"),
			"(CASE WHEN JSON_TYPE(`items`.`meta`, ?) = 'array' THEN JSON_ARRAY_LENGTH(`items`.`meta`, ?) END) <= ?",
			[]any{`$."arr"`, `$."arr"`, 5},
		},
		"In empty": {
			dialect.SQLite,
			protent.JSONIn("meta", []string{}, "k"),
			"FALSE",
			nil,
		},
		"NotIn empty": {
			dialect.SQLite,
			protent.JSONNotIn("meta", []string{}, "k"),
			"NOT (FALSE)",
			nil,
		},
		"In non-empty SQLite": {
			dialect.SQLite,
			protent.JSONIn("meta", []string{"a", "b"}, "k"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ? OR JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."k"`, `$."k"`, "a", `$."k"`, `$."k"`, "b"},
		},
		"NotIn non-empty SQLite": {
			dialect.SQLite,
			protent.JSONNotIn("meta", []string{"a", "b"}, "k"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND (NOT (JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ? OR JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ?))",
			[]any{`$."k"`, `$."k"`, `$."k"`, "a", `$."k"`, `$."k"`, "b"},
		},
		"Enum with enum_string": {
			dialect.SQLite,
			protent.JSONEQ("meta", strEnum.New(1), "status"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."status"`, `$."status"`, "paid"},
		},
		"Enum zero without enum_string": {
			dialect.SQLite,
			protent.JSONEQ("meta", strEnum.New(0), "status"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."status"`, `$."status"`, ""},
		},
		"Enum without enum_string": {
			dialect.SQLite,
			protent.JSONEQ("meta", numEnum.New(1), "prio"),
			"JSON_TYPE(`items`.`meta`, ?) IN ('integer', 'real') AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."prio"`, `$."prio"`, int32(1)},
		},
		"ProtoEnum for protojson Message column": {
			dialect.SQLite,
			protent.JSONEQ("meta", protent.ProtoEnum(strEnum.New(1)), "status"),
			"JSON_TYPE(`items`.`meta`, ?) = 'text' AND JSON_EXTRACT(`items`.`meta`, ?) = ?",
			[]any{`$."status"`, `$."status"`, "PAY_STATUS_PAID"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, args := jsonWhere(t, tt.dialect, tt.pred)
			if got != tt.want || len(args) != len(tt.args) || len(args) > 0 && !reflect.DeepEqual(args, tt.args) {
				t.Errorf("\ngot:  %s %#v\nwant: %s %#v", got, args, tt.want, tt.args)
			}
		})
	}
}

func TestJSONHostileKeysParameterized(t *testing.T) {
	hostileKeys := []string{
		"",
		"a.b",
		`a"b`,
		`a\b`,
		"a[0]",
		"$*",
		"<script>alert(1)</script>&x",
		"key' OR '1'='1",
		"键",
	}
	for _, k := range hostileKeys {
		// Postgres: key is bound as CAST($1 AS text), never interpolated.
		pgCond, pgArgs := jsonWhere(t, dialect.Postgres, protent.JSONEQ("meta", "v", k))
		if strings.Contains(pgCond, k) && k != "" {
			t.Fatalf("Postgres SQL interpolated key %q: %s", k, pgCond)
		}
		if len(pgArgs) < 2 || pgArgs[0] != k || pgArgs[1] != k {
			t.Fatalf("Postgres args = %#v, want key %q bound", pgArgs, k)
		}

		// MySQL / SQLite: JSONPath is bound as ? and must NOT HTML-escape <, >, &.
		sqCond, sqArgs := jsonWhere(t, dialect.SQLite, protent.JSONEQ("meta", "v", k))
		if strings.Contains(sqCond, k) && k != "" {
			t.Fatalf("SQLite SQL interpolated key %q: %s", k, sqCond)
		}
		if len(sqArgs) != 3 || sqArgs[0] != sqArgs[1] || sqArgs[2] != "v" {
			t.Fatalf("SQLite args = %#v", sqArgs)
		}
		if strings.Contains(sqArgs[0].(string), `\u003c`) {
			t.Fatalf("JSONPath HTML-escaped %q: %s", k, sqArgs[0])
		}
	}
}

func TestJSONValidationErrors(t *testing.T) {
	strEnum, _ := makeTestEnums(t)

	checkErr := func(t *testing.T, d string, pred func(*sql.Selector)) {
		t.Helper()
		b := sql.Dialect(d)
		s := b.Select("*").From(b.Table("items"))
		pred(s)
		_, _ = s.Query()
		if s.Err() == nil {
			t.Fatalf("%s: expected selector error, got nil", d)
		}
	}

	// Column validated via tablectx.
	b := sql.Dialect(dialect.SQLite)
	valErr := &protent.ValidationError{Table: "items", Column: "missing", Err: errors.New("no such column")}
	s := b.Select("*").From(b.Table("items")).WithContext(tablectx.With(t.Context(), "items", func(cols ...string) error {
		if cols[0] == "meta" {
			return nil
		}
		return valErr
	}))
	protent.JSONEQ("missing", "x")(s)
	if tablectx.Err(s) != valErr || !protent.IsValidationError(tablectx.Err(s)) {
		t.Fatalf("tablectx.Err = %v, want ValidationError", tablectx.Err(s))
	}

	// Invalid raw column name without tablectx.
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta; DROP TABLE items", "x"))
	checkErr(t, dialect.SQLite, protent.JSONHasKey(""))

	// Invalid path segments.
	checkErr(t, dialect.Postgres, protent.JSONHasKey("meta", -1))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", 1, int64(-2)))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", 1, uint64(math.MaxUint64)))
	checkErr(t, dialect.Postgres, protent.JSONEQ("meta", 1, int64(math.MaxInt32)+1))
	checkErr(t, dialect.Postgres, protent.JSONEQ("meta", 1, uint32(math.MaxInt32)+1))
	checkErr(t, dialect.Postgres, protent.JSONEQ("meta", 1, uint64(math.MaxInt32)+1))
	if math.MaxInt > math.MaxInt32 {
		checkErr(t, dialect.Postgres, protent.JSONEQ("meta", 1, math.MaxInt32+1))
	}
	checkErr(t, dialect.MySQL, protent.JSONEQ("meta", 1, 1.5))
	checkErr(t, dialect.MySQL, protent.JSONEQ("meta", 1, nil))
	checkErr(t, dialect.MySQL, protent.JSONIn("meta", []string{}, -1))
	checkErr(t, dialect.MySQL, protent.JSONNotIn("meta", []string{}, 1.5))

	// Deferred-dialect selector with tablectx preserves *ValidationError for SQLite uint64 > MaxInt64.
	deferred := sql.Select("*").From(sql.Table("items")).WithContext(tablectx.With(t.Context(), "items", func(cols ...string) error {
		return nil
	}))
	protent.JSONGT("meta", uint64(math.MaxUint64), "seq")(deferred)
	deferred.SetDialect(dialect.SQLite)
	_, _ = deferred.Query()
	if !protent.IsValidationError(tablectx.Err(deferred)) {
		t.Fatalf("deferred SQLite uint64 overflow tablectx.Err = %v, want ValidationError", tablectx.Err(deferred))
	}
	if deferred.Err() == nil || !strings.Contains(deferred.Err().Error(), "protent: items.meta:") {
		t.Fatalf("deferred SQLite uint64 overflow Err = %v, want protent: items.meta: ...", deferred.Err())
	}

	// Standalone sql.Select without tablectx still carries the formatted ValidationError text
	// (ent/dialect/sql.Builder.Err flattens concrete error types when no tablectx is attached).
	standalone := sql.Select("*").From(sql.Table("items"))
	protent.JSONGT("meta", uint64(math.MaxUint64), "seq")(standalone)
	standalone.SetDialect(dialect.SQLite)
	_, _ = standalone.Query()
	if standalone.Err() == nil || !strings.Contains(standalone.Err().Error(), "protent: items.meta:") {
		t.Fatalf("standalone SQLite uint64 overflow err = %v, want protent: items.meta: ...", standalone.Err())
	}

	// Invalid values.
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", nil))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", math.NaN()))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", math.Inf(1)))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", struct{}{}))
	checkErr(t, dialect.SQLite, protent.JSONGT("meta", true))
	checkErr(t, dialect.SQLite, protent.JSONGT("meta", uint64(math.MaxUint64)))
	checkErr(t, dialect.SQLite, protent.JSONEQ("meta", strEnum.New(99)))
	checkErr(t, dialect.SQLite, protent.JSONIn("meta", []any{"ok", nil}))
	checkErr(t, dialect.SQLite, protent.JSONNotIn("meta", []any{"ok", math.NaN()}))
	checkErr(t, dialect.SQLite, protent.JSONContains("meta", nil))
	checkErr(t, dialect.SQLite, protent.JSONLenEQ("meta", -1))
	checkErr(t, dialect.SQLite, protent.JSONLenLT("meta", -1))
}

func TestProtoEnum(t *testing.T) {
	strEnum, _ := makeTestEnums(t)
	if got := protent.ProtoEnum(nil); got != "" {
		t.Errorf("ProtoEnum(nil) = %q", got)
	}
	if got := protent.ProtoEnum(strEnum.New(1)); got != "PAY_STATUS_PAID" {
		t.Errorf("ProtoEnum(1) = %q", got)
	}
	if got := protent.ProtoEnum(strEnum.New(99)); got != "99" {
		t.Errorf("ProtoEnum(99) = %q", got)
	}
}
