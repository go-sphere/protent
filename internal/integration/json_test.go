package integration_test

import (
	"math"
	"testing"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/internal/integration/dbpb"
)

func mustStruct(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	s, err := structpb.NewStruct(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJSONQueries(t *testing.T) {
	client := open(t)
	ctx := t.Context()

	whereCodes := func(t *testing.T, preds ...func(*db.SampleQuery)) string {
		t.Helper()
		q := client.Sample.Query().Order(sample.ByCode())
		for _, fn := range preds {
			fn(q)
		}
		ms, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return codes(ms)
	}

	const bigInt64 = int64(9007199254740993) // > 2^53, exact int64 precision
	const bigUint64 = uint64(math.MaxUint64 - 7)

	// Seed rows covering protojson Message columns, List/Map columns, mixed-type Struct,
	// hostile keys, bool vs int, enum_string vs ProtoEnum, missing vs JSON null vs SQL NULL.
	rows := []*db.SampleCreate{
		client.Sample.Create().
			SetCode("a").
			SetProfile(&dbpb.Profile{
				Bio:    "Alpha 50%_\\end",
				Score:  bigInt64,
				Friend: &dbpb.Profile{Bio: "nested-a", Score: -42},
			}).
			SetProfiles([]*dbpb.Profile{{Bio: "p0", Score: 10}, {Bio: "p1", Score: 20}}).
			SetTags([]string{"go", "sql", "50%_\\x"}).
			SetNums([]int64{10, bigInt64}).
			SetStatuses([]dbpb.Status{dbpb.Status_STATUS_PAID, dbpb.Status_STATUS_CLOSED}).
			SetCounts(map[string]int64{"hits": bigInt64, "neg": -42}).
			SetStatusById(map[int64]dbpb.Status{-1: dbpb.Status_STATUS_CLOSED, 2: dbpb.Status_STATUS_PAID}).
			SetExtra(mustStruct(t, map[string]any{
				"k":            nil,
				"s":            "Abc",
				"val":          42,
				"flag":         true,
				"kind":         2,
				"proto_status": protent.ProtoEnum(dbpb.Status_STATUS_PAID),
				"arr":          []any{"x", "y"},
				"empty":        []any{},
				"0":            "key-zero",
				"a.b":          "dot",
				"it's":         "quote",
				`q"uote`:       "dquote",
				`b\slash`:      "slash",
				"arr[0]":       "bracket",
				"$root":        "dollar",
				"<a>&b":        "html",
				"中文 🔑":         "unicode",
				"u64str":       "18446744073709551608",
				"neg_int":      5,
			})).
			SetAnyJson(structpb.NewListValue(&structpb.ListValue{Values: []*structpb.Value{
				structpb.NewStringValue("root-item"),
				structpb.NewNumberValue(7),
			}})),
		client.Sample.Create().
			SetCode("b").
			SetProfile(&dbpb.Profile{
				Bio:   "abc",
				Score: 100,
			}).
			SetTags([]string{"rust", "go"}).
			SetNums([]int64{5, 10}).
			SetStatuses([]dbpb.Status{dbpb.Status_STATUS_CLOSED}).
			SetCounts(map[string]int64{"hits": 100}).
			SetExtra(mustStruct(t, map[string]any{
				"s":       "abc",
				"val":     "not-a-number",
				"flag":    1,
				"num":     1.5,
				"empty":   []any{1, 2, 3},
				"obj":     map[string]any{"x": 1},
				"neg_int": -5,
			})).
			SetAnyJson(structpb.NewNullValue()),
		client.Sample.Create().
			SetCode("c").
			SetProfile(&dbpb.Profile{
				Bio:   "Gamma",
				Score: -42,
			}).
			SetTags([]string{}).
			SetNums([]int64{-42}).
			SetStatuses([]dbpb.Status{dbpb.Status_STATUS_UNSPECIFIED}).
			SetCounts(map[string]int64{"hits": -42}).
			SetExtra(mustStruct(t, map[string]any{
				"val":     "123",
				"flag":    false,
				"num":     0,
				"arr":     "not-an-array",
				"neg_int": "-5",
			})).
			SetAnyJson(structpb.NewStringValue("scalar-root")),
		client.Sample.Create().
			SetCode("d").
			SetExtra(mustStruct(t, map[string]any{
				"val":     3.5,
				"flag":    0,
				"obj":     "scalar",
				"neg_int": "7",
			})),
		// Row "e": Extra and AnyJson are SQL NULL, Profile/Tags/Nums/Statuses/Counts unset.
		client.Sample.Create().
			SetCode("e"),
	}
	if err := client.Sample.CreateBulk(rows...).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	_ = client
	check := func(name, want string, pred func(*db.SampleQuery)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			if got := whereCodes(t, pred); got != want {
				t.Errorf("%s: got %q, want %q", name, got, want)
			}
		})
	}

	// Missing key vs JSON null vs SQL NULL & root checks.
	check("HasKey missing vs json null vs sql null", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONHasKey(sample.FieldExtra, "k"))
	})
	check("IsNull json null only", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONIsNull(sample.FieldExtra, "k"))
	})
	check("IsNotNull", "abcd", func(q *db.SampleQuery) {
		q.Where(protent.JSONIsNotNull(sample.FieldExtra, "val"))
	})
	check("HasKey root", "abc", func(q *db.SampleQuery) {
		q.Where(protent.JSONHasKey(sample.FieldAnyJson))
	})
	check("IsNull root", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONIsNull(sample.FieldAnyJson))
	})
	check("IsNotNull root", "ac", func(q *db.SampleQuery) {
		q.Where(protent.JSONIsNotNull(sample.FieldAnyJson))
	})

	// String comparisons (case-sensitive across all dialects including MySQL/MariaDB).
	check("EQ string case sensitive Abc", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, "Abc", "s"))
	})
	check("EQ string case sensitive abc", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, "abc", "s"))
	})
	check("NEQ string excludes missing and null", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONNEQ(sample.FieldExtra, "Abc", "s"))
	})

	// bool vs int separation.
	check("EQ bool true ignores 1", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, true, "flag"))
	})
	check("EQ int 1 ignores true", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, 1, "flag"))
	})
	check("EQ bool false ignores 0", "c", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, false, "flag"))
	})
	check("EQ int 0 ignores false", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, 0, "flag"))
	})

	// protojson int64 string encoding (Message) vs JSON number (List/Map).
	check("EQ int64 in protojson Message", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldProfile, bigInt64, "score"))
	})
	check("EQ int64 in protojson nested Message", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldProfile, int64(-42), "friend", "score"))
	})
	check("EQ int64 in protojson array element", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldProfiles, int64(20), 1, "score"))
	})
	check("EQ int64 in List", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldNums, bigInt64, 1))
	})
	check("EQ int64 in Map", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldCounts, bigInt64, "hits"))
	})
	check("GT int64 in protojson Message", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONGT(sample.FieldProfile, int64(0), "score"))
	})
	check("LTE int64 in Map", "bc", func(q *db.SampleQuery) {
		q.Where(protent.JSONLTE(sample.FieldCounts, int64(100), "hits"))
	})
	check("EQ uint64 large string", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, bigUint64, "u64str"))
	})
	if !onSQLite {
		check("GTE uint64 large non-SQLite", "a", func(q *db.SampleQuery) {
			q.Where(protent.JSONGTE(sample.FieldExtra, bigUint64, "u64str"))
		})
	} else {
		t.Run("GTE uint64 > MaxInt64 validation on SQLite", func(t *testing.T) {
			_, err := client.Sample.Query().Where(protent.JSONGTE(sample.FieldExtra, bigUint64, "u64str")).All(ctx)
			if !protent.IsValidationError(err) {
				t.Errorf("expected ValidationError, got %v", err)
			}
		})
	}

	// Mixed-type Struct rows: range queries and NEQ must not raise 22P02 / 1292 errors.
	check("mixed-type Struct GT int", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONGT(sample.FieldExtra, 10, "val"))
	})
	check("mixed-type Struct LT float", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONLT(sample.FieldExtra, 10.0, "val"))
	})
	check("mixed-type Struct GTE int64 matches number and numeric string", "ac", func(q *db.SampleQuery) {
		q.Where(protent.JSONGTE(sample.FieldExtra, int64(42), "val"))
	})
	check("mixed-type Struct GT int64 ignores float", "ac", func(q *db.SampleQuery) {
		q.Where(protent.JSONGT(sample.FieldExtra, int64(3), "val"))
	})
	check("mixed-type Struct GT string", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONGT(sample.FieldExtra, "2", "val"))
	})
	check("mixed-type Struct NEQ int ignores strings and nulls", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONNEQ(sample.FieldExtra, 42, "val"))
	})
	check("mixed-type Struct NEQ int64 excludes non-numeric strings", "c", func(q *db.SampleQuery) {
		q.Where(protent.JSONNEQ(sample.FieldExtra, int64(42), "val"))
	})

	// enum_string lists/maps vs numeric enum vs ProtoEnum.
	check("EQ enum_string in List", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldStatuses, dbpb.Status_STATUS_PAID, 0))
	})
	check("EQ enum_string zero value in List", "c", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldStatuses, dbpb.Status_STATUS_UNSPECIFIED, 0))
	})
	check("EQ enum_string in Map", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldStatusById, dbpb.Status_STATUS_PAID, "2"))
	})
	if !onMySQL || databaseName(t, client.Driver().(*sql.Driver)) != "mariadb" {
		// MariaDB 11.4 JSON_EXTRACT returns NULL on quoted negative-number keys like $."-1".
		check("EQ enum_string in Map negative key", "a", func(q *db.SampleQuery) {
			q.Where(protent.JSONEQ(sample.FieldStatusById, dbpb.Status_STATUS_CLOSED, "-1"))
		})
	}
	check("EQ numeric enum", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, dbpb.Kind_KIND_EXTRA, "kind"))
	})
	check("EQ ProtoEnum", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldExtra, protent.ProtoEnum(dbpb.Status_STATUS_PAID), "proto_status"))
	})

	// Hostile keys and array index vs object key "0".
	for key, wantVal := range map[string]string{
		"0":       "key-zero",
		"a.b":     "dot",
		"it's":    "quote",
		`q"uote`:  "dquote",
		`b\slash`: "slash",
		"arr[0]":  "bracket",
		"$root":   "dollar",
		"<a>&b":   "html",
		"中文 🔑":    "unicode",
	} {
		check("hostile key "+key, "a", func(q *db.SampleQuery) {
			q.Where(protent.JSONEQ(sample.FieldExtra, wantVal, key))
		})
	}
	check("array index 0 on root AnyJson", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONEQ(sample.FieldAnyJson, "root-item", 0))
	})

	// JSONIn / JSONNotIn.
	check("JSONIn int64", "ac", func(q *db.SampleQuery) {
		q.Where(protent.JSONIn(sample.FieldProfile, []int64{bigInt64, -42}, "score"))
	})
	check("JSONIn empty", "", func(q *db.SampleQuery) {
		q.Where(protent.JSONIn(sample.FieldExtra, []string{}, "s"))
	})
	check("JSONNotIn strings", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []string{"abc", "other"}, "s"))
	})
	check("JSONNotIn empty", "abcde", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []string{}, "s"))
	})
	check("JSONNotIn int mixed-type", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []int{42}, "val"))
	})
	check("uint64 LT rejects negative ints and strings", "ad", func(q *db.SampleQuery) {
		q.Where(protent.JSONLT(sample.FieldExtra, uint64(10), "neg_int"))
	})
	check("uint64 NEQ rejects negative ints and strings", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONNEQ(sample.FieldExtra, uint64(5), "neg_int"))
	})
	check("uint64 NotIn rejects negative ints and strings", "d", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []uint64{5}, "neg_int"))
	})
	check("JSONNotIn bool mixed-type", "c", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []bool{true}, "flag"))
	})
	check("JSONNotIn float mixed-type", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONNotIn(sample.FieldExtra, []float64{3.5}, "val"))
	})
	check("Or mixed-type int and bool", "ad", func(q *db.SampleQuery) {
		q.Where(sample.Or(
			protent.JSONEQ(sample.FieldExtra, 42, "val"),
			protent.JSONEQ(sample.FieldExtra, 3.5, "val"),
			protent.JSONEQ(sample.FieldExtra, true, "flag"),
		))
	})

	// JSONContains (including non-array guard).
	check("JSONContains string array", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldTags, "go"))
	})
	check("JSONContains int64 array", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldNums, bigInt64))
	})
	check("JSONContains enum_string array", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldStatuses, dbpb.Status_STATUS_CLOSED))
	})
	check("JSONContains nested array", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldExtra, "y", "arr"))
	})
	check("JSONContains root AnyJson", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldAnyJson, 7))
	})
	check("JSONContains non-array scalar/object returns false", "", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldExtra, 1, "obj"))
	})
	check("JSONContains non-array string returns false", "", func(q *db.SampleQuery) {
		q.Where(protent.JSONContains(sample.FieldExtra, "not-an-array", "arr"))
	})

	// JSONStringContains / HasPrefix / HasSuffix (wildcards escaped & case-sensitive).
	check("JSONStringContains escaped wildcards", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONStringContains(sample.FieldProfile, "50%_\\", "bio"))
	})
	wantPrefix := "b"
	if onSQLite {
		wantPrefix = "ab" // SQLite LIKE is ASCII case-insensitive by default
	}
	check("JSONStringHasPrefix case sensitivity", wantPrefix, func(q *db.SampleQuery) {
		q.Where(protent.JSONStringHasPrefix(sample.FieldExtra, "ab", "s"))
	})
	check("JSONStringHasSuffix", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONStringHasSuffix(sample.FieldProfile, "\\end", "bio"))
	})
	check("JSONStringContains ignores non-string", "", func(q *db.SampleQuery) {
		q.Where(protent.JSONStringContains(sample.FieldExtra, "42", "val"))
	})

	// JSONLenEQ .. JSONLenLTE (Tags has default '[]', so rows d and e have length 0; Extra.empty has missing/NULL on d and e).
	check("JSONLenEQ 0 on Tags", "cde", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenEQ(sample.FieldTags, 0))
	})
	check("JSONLenEQ 0 on nullable Extra.empty", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenEQ(sample.FieldExtra, 0, "empty"))
	})
	check("JSONLenNEQ 0", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenNEQ(sample.FieldTags, 0))
	})
	check("JSONLenGT 2", "a", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenGT(sample.FieldTags, 2))
	})
	check("JSONLenGTE 2", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenGTE(sample.FieldTags, 2))
	})
	check("JSONLenLT 3 on Tags", "bcde", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenLT(sample.FieldTags, 3))
	})
	check("JSONLenLTE 2 on Tags", "bcde", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenLTE(sample.FieldTags, 2))
	})
	check("JSONLenLTE 3 on nullable Extra.empty", "ab", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenLTE(sample.FieldExtra, 3, "empty"))
	})
	check("JSONLenNEQ ignores non-array object/scalar", "", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenNEQ(sample.FieldExtra, 0, "obj"))
	})
	check("JSONLenEQ on nested array", "b", func(q *db.SampleQuery) {
		q.Where(protent.JSONLenEQ(sample.FieldExtra, 3, "empty"))
	})

	t.Run("validation errors", func(t *testing.T) {
		for name, pred := range map[string]func(*sql.Selector){
			"bad column":      protent.JSONEQ("nope", "x", "a"),
			"negative index":  protent.JSONEQ(sample.FieldTags, "x", -1),
			"bad path type":   protent.JSONHasKey(sample.FieldExtra, 1.5),
			"nil value":       protent.JSONEQ(sample.FieldExtra, nil, "a"),
			"bool range":      protent.JSONGT(sample.FieldExtra, true, "flag"),
			"negative length": protent.JSONLenEQ(sample.FieldTags, -1),
		} {
			if _, err := client.Sample.Query().Where(pred).All(ctx); !protent.IsValidationError(err) {
				t.Errorf("%s: got %v, want ValidationError", name, err)
			}
		}
		if got := protent.ProtoEnum(nil); got != "" {
			t.Errorf("ProtoEnum(nil) = %q", got)
		}
	})
}
