package protent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/tablectx"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

// ProtoEnum returns the proto enum value name as protojson stores it in a
// Message JSON column (rather than enum_string used in repeated/map columns).
func ProtoEnum(v protoreflect.Enum) string {
	if v == nil {
		return ""
	}
	if vd := v.Descriptor().Values().ByNumber(v.Number()); vd != nil {
		return string(vd.Name())
	}
	return strconv.Itoa(int(v.Number()))
}

// JSONHasKey matches rows where the JSON column has a value (including JSON null)
// at path. With an empty path, it matches rows where the column is not SQL NULL.
//
// All JSON* path predicates accept string object keys and non-negative integer
// array indexes. Note: MariaDB rejects quoted negative-number object keys such
// as "-1" in its JSONPath parser ($."-1").
func JSONHasKey(column string, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		if len(segs) == 0 {
			s.Where(sql.NotNull(s.C(column)))
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				writePGNode(b, col, segs)
				b.WriteOp(sql.OpNotNull)
			case dialect.MySQL:
				b.WriteString("JSON_CONTAINS_PATH(").Ident(col).Comma().WriteString("'one'").Comma().Arg(jsonPath).WriteString(") = 1")
			default:
				writeSQLiteType(b, col, jsonPath)
				b.WriteOp(sql.OpNotNull)
			}
		}))
	}
}

// JSONIsNull matches rows where the JSON value at path (or column root when path
// is empty) is JSON null. Rows where the column is SQL NULL or the path does not
// exist do not match.
func JSONIsNull(column string, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				writePGNode(b, col, segs)
				b.WriteString(" = 'null'::jsonb")
			case dialect.MySQL:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'NULL'")
			default:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" = 'null'")
			}
		}))
	}
}

// JSONIsNotNull matches rows where a JSON value exists at path (or column root
// when path is empty) and is not JSON null.
func JSONIsNotNull(column string, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				b.WriteByte('(')
				writePGNode(b, col, segs)
				b.WriteString(" IS NOT NULL AND ")
				writePGNode(b, col, segs)
				b.WriteString(" <> 'null'::jsonb)")
			case dialect.MySQL:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" <> 'NULL'")
			default:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" <> 'null'")
			}
		}))
	}
}

// JSONEQ matches rows where the JSON value at path equals value.
func JSONEQ(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpEQ, path)
}

// JSONNEQ matches rows where the JSON value at path has the same JSON type as
// value and does not equal value. Missing paths, SQL NULL, JSON null, and
// values of another JSON type do not match.
func JSONNEQ(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpNEQ, path)
}

// JSONGT matches rows where the JSON value at path is greater than value.
func JSONGT(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpGT, path)
}

// JSONGTE matches rows where the JSON value at path is greater than or equal to value.
func JSONGTE(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpGTE, path)
}

// JSONLT matches rows where the JSON value at path is less than value.
func JSONLT(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpLT, path)
}

// JSONLTE matches rows where the JSON value at path is less than or equal to value.
func JSONLTE(column string, value any, path ...any) func(*sql.Selector) {
	return jsonCompare(column, value, sql.OpLTE, path)
}

// JSONIn matches rows where the JSON value at path equals any element of values.
// An empty slice matches no rows.
func JSONIn[T any](column string, values []T, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		if len(values) == 0 {
			s.Where(sql.False())
			return
		}
		vals := make([]jsonVal, len(values))
		for i, v := range values {
			jv, err := encodeJSONValue(v)
			if err != nil {
				addJSONValidationError(s, column, err)
				return
			}
			vals[i] = jv
		}
		col := s.C(column)
		preds := make([]*sql.Predicate, len(vals))
		for i, jv := range vals {
			preds[i] = jsonComparePredicate(s, column, col, segs, jsonPath, jv, sql.OpEQ)
		}
		if len(preds) == 1 {
			s.Where(preds[0])
			return
		}
		s.Where(sql.Or(preds...))
	}
}

// JSONNotIn matches rows where the JSON value at path matches the type of at
// least one element of values and does not equal any element of values. An
// empty slice matches all rows. Missing paths, SQL NULL, and JSON null do not
// match non-empty slices.
func JSONNotIn[T any](column string, values []T, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		if len(values) == 0 {
			s.Where(sql.Not(sql.False()))
			return
		}
		vals := make([]jsonVal, len(values))
		for i, v := range values {
			jv, err := encodeJSONValue(v)
			if err != nil {
				addJSONValidationError(s, column, err)
				return
			}
			vals[i] = jv
		}
		col := s.C(column)
		seenKinds := make(map[jsonValKind]bool, len(vals))
		var guardPreds []*sql.Predicate
		eqPreds := make([]*sql.Predicate, len(vals))
		for i, jv := range vals {
			if !seenKinds[jv.kind] {
				seenKinds[jv.kind] = true
				guardPreds = append(guardPreds, jsonTypeGuardPredicate(col, segs, jsonPath, jv.kind))
			}
			eqPreds[i] = jsonComparePredicate(s, column, col, segs, jsonPath, jv, sql.OpEQ)
		}
		guard := guardPreds[0]
		if len(guardPreds) > 1 {
			guard = sql.Or(guardPreds...)
		}
		eq := eqPreds[0]
		if len(eqPreds) > 1 {
			eq = sql.Or(eqPreds...)
		}
		s.Where(sql.And(guard, sql.Not(eq)))
	}
}

// JSONContains matches rows where the JSON array at path (or column root when
// path is empty) contains value. Non-array JSON values do not match.
func JSONContains(column string, value any, path ...any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		jv, err := encodeJSONValue(value)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				b.WriteString("jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'array' AND ")
				switch jv.kind {
				case jsonValInt64, jsonValUint64:
					numDoc := "[" + jv.str + "]"
					strJSON, _ := json.Marshal([]string{jv.str})
					b.WriteByte('(')
					writePGNode(b, col, segs)
					b.WriteString(" @> CAST(").Arg(numDoc).WriteString(" AS jsonb) OR ")
					writePGNode(b, col, segs)
					b.WriteString(" @> CAST(").Arg(string(strJSON)).WriteString(" AS jsonb))")
				default:
					elem := jv.jsonElement()
					doc, _ := json.Marshal([]any{elem})
					writePGNode(b, col, segs)
					b.WriteString(" @> CAST(").Arg(string(doc)).WriteString(" AS jsonb)")
				}
			case dialect.MySQL:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'ARRAY' AND ")
				switch jv.kind {
				case jsonValInt64, jsonValUint64:
					strJSON, _ := json.Marshal(jv.str)
					b.WriteString("(JSON_CONTAINS(").Ident(col).Comma().Arg(jv.str).Comma().Arg(jsonPath).WriteString(") = 1 OR ")
					b.WriteString("JSON_CONTAINS(").Ident(col).Comma().Arg(string(strJSON)).Comma().Arg(jsonPath).WriteString(") = 1)")
				default:
					doc, _ := json.Marshal(jv.jsonElement())
					b.WriteString("JSON_CONTAINS(").Ident(col).Comma().Arg(string(doc)).Comma().Arg(jsonPath).WriteString(") = 1")
				}
			default:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" = 'array' AND EXISTS (SELECT 1 FROM JSON_EACH(").Ident(col).Comma().Arg(jsonPath).WriteString(") WHERE ")
				writeSQLiteEachMatch(b, jv)
				b.WriteByte(')')
			}
		}))
	}
}

// JSONStringContains matches rows where the JSON string at path contains substr.
func JSONStringContains(column, substr string, path ...any) func(*sql.Selector) {
	return jsonStringLike(column, "%"+likeEscaper.Replace(substr)+"%", path)
}

// JSONStringHasPrefix matches rows where the JSON string at path starts with prefix.
func JSONStringHasPrefix(column, prefix string, path ...any) func(*sql.Selector) {
	return jsonStringLike(column, likeEscaper.Replace(prefix)+"%", path)
}

// JSONStringHasSuffix matches rows where the JSON string at path ends with suffix.
func JSONStringHasSuffix(column, suffix string, path ...any) func(*sql.Selector) {
	return jsonStringLike(column, "%"+likeEscaper.Replace(suffix), path)
}

// JSONLenEQ matches rows where the JSON array at path has length equal to length.
func JSONLenEQ(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpEQ, path)
}

// JSONLenNEQ matches rows where the JSON array at path has length not equal to length.
func JSONLenNEQ(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpNEQ, path)
}

// JSONLenGT matches rows where the JSON array at path has length greater than length.
func JSONLenGT(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpGT, path)
}

// JSONLenGTE matches rows where the JSON array at path has length greater than or equal to length.
func JSONLenGTE(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpGTE, path)
}

// JSONLenLT matches rows where the JSON array at path has length less than length.
func JSONLenLT(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpLT, path)
}

// JSONLenLTE matches rows where the JSON array at path has length less than or equal to length.
func JSONLenLTE(column string, length int, path ...any) func(*sql.Selector) {
	return jsonLenCompare(column, length, sql.OpLTE, path)
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

type jsonPathSeg struct {
	key     string
	index   int64
	isIndex bool
}

func parseJSONPath(path []any) ([]jsonPathSeg, string, error) {
	if len(path) == 0 {
		return nil, "$", nil
	}
	segs := make([]jsonPathSeg, len(path))
	var sb strings.Builder
	sb.WriteByte('$')
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for i, raw := range path {
		switch v := raw.(type) {
		case string:
			segs[i] = jsonPathSeg{key: v}
			buf.Reset()
			if err := enc.Encode(v); err != nil {
				return nil, "", fmt.Errorf("invalid JSON path key %q: %w", v, err)
			}
			sb.WriteByte('.')
			sb.WriteString(strings.TrimSuffix(buf.String(), "\n"))
		case int:
			if v < 0 {
				return nil, "", fmt.Errorf("negative JSON path index %d", v)
			}
			if int64(v) > math.MaxInt32 {
				return nil, "", fmt.Errorf("JSON path index %d overflows int32", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case int8:
			if v < 0 {
				return nil, "", fmt.Errorf("negative JSON path index %d", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case int16:
			if v < 0 {
				return nil, "", fmt.Errorf("negative JSON path index %d", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case int32:
			if v < 0 {
				return nil, "", fmt.Errorf("negative JSON path index %d", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case int64:
			if v < 0 {
				return nil, "", fmt.Errorf("negative JSON path index %d", v)
			}
			if v > math.MaxInt32 {
				return nil, "", fmt.Errorf("JSON path index %d overflows int32", v)
			}
			segs[i] = jsonPathSeg{index: v, isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case uint:
			if uint64(v) > math.MaxInt32 {
				return nil, "", fmt.Errorf("JSON path index %d overflows int32", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case uint8:
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case uint16:
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case uint32:
			if v > math.MaxInt32 {
				return nil, "", fmt.Errorf("JSON path index %d overflows int32", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		case uint64:
			if v > math.MaxInt32 {
				return nil, "", fmt.Errorf("JSON path index %d overflows int32", v)
			}
			segs[i] = jsonPathSeg{index: int64(v), isIndex: true}
			fmt.Fprintf(&sb, "[%d]", v)
		default:
			return nil, "", fmt.Errorf("unsupported JSON path segment %T", raw)
		}
	}
	return segs, sb.String(), nil
}

type jsonValKind uint8

const (
	jsonValString jsonValKind = iota
	jsonValBool
	jsonValInt
	jsonValFloat
	jsonValInt64
	jsonValUint64
)

type jsonVal struct {
	kind    jsonValKind
	str     string
	boolVal bool
	arg     any
	int64V  int64
	uint64V uint64
}

func (v jsonVal) jsonElement() any {
	switch v.kind {
	case jsonValString:
		return v.str
	case jsonValBool:
		return v.boolVal
	default:
		return v.arg
	}
}

func encodeJSONValue(value any) (jsonVal, error) {
	if value == nil {
		return jsonVal{}, errors.New("cannot compare JSON value with nil; use JSONIsNull or JSONIsNotNull")
	}
	switch v := value.(type) {
	case protoreflect.Enum:
		resolved, err := resolveEnumValue(v)
		if err != nil {
			return jsonVal{}, err
		}
		if s, ok := resolved.(string); ok {
			return jsonVal{kind: jsonValString, str: s}, nil
		}
		n := resolved.(int32)
		return jsonVal{kind: jsonValInt, arg: n}, nil
	case string:
		return jsonVal{kind: jsonValString, str: v}, nil
	case bool:
		return jsonVal{kind: jsonValBool, boolVal: v}, nil
	case int:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case int8:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case int16:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case int32:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case uint:
		if uint64(v) > math.MaxInt64 {
			return jsonVal{kind: jsonValUint64, str: strconv.FormatUint(uint64(v), 10), uint64V: uint64(v)}, nil
		}
		return jsonVal{kind: jsonValInt, arg: int64(v)}, nil
	case uint8:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case uint16:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case uint32:
		return jsonVal{kind: jsonValInt, arg: v}, nil
	case float32:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return jsonVal{}, errors.New("JSON number cannot be NaN or Inf")
		}
		return jsonVal{kind: jsonValFloat, arg: v}, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return jsonVal{}, errors.New("JSON number cannot be NaN or Inf")
		}
		return jsonVal{kind: jsonValFloat, arg: v}, nil
	case int64:
		return jsonVal{kind: jsonValInt64, str: strconv.FormatInt(v, 10), int64V: v}, nil
	case uint64:
		return jsonVal{kind: jsonValUint64, str: strconv.FormatUint(v, 10), uint64V: v}, nil
	default:
		return jsonVal{}, fmt.Errorf("unsupported JSON value type %T", value)
	}
}

func resolveEnumValue(v protoreflect.Enum) (any, error) {
	ed := v.Descriptor()
	var byNum map[protoreflect.EnumNumber]string
	values := ed.Values()
	for i := range values.Len() {
		ev := values.Get(i)
		if s := proto.GetExtension(ev.Options(), protentpb.E_EnumString).(string); s != "" {
			if byNum == nil {
				byNum = map[protoreflect.EnumNumber]string{0: ""}
			}
			byNum[ev.Number()] = s
		}
	}
	if byNum == nil {
		return int32(v.Number()), nil
	}
	if s, ok := byNum[v.Number()]; ok {
		return s, nil
	}
	return nil, fmt.Errorf("%d is not a value of %s", v.Number(), ed.FullName())
}

func jsonCompare(column string, value any, op sql.Op, path []any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		jv, err := encodeJSONValue(value)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		isRange := op == sql.OpGT || op == sql.OpGTE || op == sql.OpLT || op == sql.OpLTE
		if isRange && jv.kind == jsonValBool {
			addJSONValidationError(s, column, errors.New("range comparison is not supported for bool"))
			return
		}
		if isRange && jv.kind == jsonValUint64 && jv.uint64V > math.MaxInt64 && s.Dialect() == dialect.SQLite {
			addJSONValidationError(s, column, fmt.Errorf("uint64 value %d overflows SQLite int64", jv.uint64V))
			return
		}
		col := s.C(column)
		s.Where(jsonComparePredicate(s, column, col, segs, jsonPath, jv, op))
	}
}

func jsonComparePredicate(s *sql.Selector, column, col string, segs []jsonPathSeg, jsonPath string, jv jsonVal, op sql.Op) *sql.Predicate {
	return sql.P(func(b *sql.Builder) {
		isRange := op == sql.OpGT || op == sql.OpGTE || op == sql.OpLT || op == sql.OpLTE
		switch b.Dialect() {
		case dialect.Postgres:
			writePGCompare(b, col, segs, jv, op, isRange)
		case dialect.MySQL:
			writeMySQLCompare(b, col, jsonPath, jv, op, isRange)
		default:
			if isRange && jv.kind == jsonValUint64 && jv.uint64V > math.MaxInt64 {
				addJSONValidationError(s, column, fmt.Errorf("uint64 value %d overflows SQLite int64", jv.uint64V))
				return
			}
			writeSQLiteCompare(b, col, jsonPath, jv, op, isRange)
		}
	})
}

func writePGCompare(b *sql.Builder, col string, segs []jsonPathSeg, jv jsonVal, op sql.Op, isRange bool) {
	switch jv.kind {
	case jsonValString:
		if isRange {
			b.WriteString("(CASE WHEN jsonb_typeof(")
			writePGNode(b, col, segs)
			b.WriteString(") = 'string' THEN ")
			writePGText(b, col, segs)
			b.WriteString(" END)").WriteOp(op).Arg(jv.str)
			return
		}
		b.WriteString("jsonb_typeof(")
		writePGNode(b, col, segs)
		b.WriteString(") = 'string' AND ")
		writePGText(b, col, segs)
		b.WriteOp(op).Arg(jv.str)
	case jsonValBool:
		b.WriteString("(CASE WHEN jsonb_typeof(")
		writePGNode(b, col, segs)
		b.WriteString(") = 'boolean' THEN (")
		writePGText(b, col, segs)
		b.WriteString(")::boolean END)").WriteOp(op).Arg(jv.boolVal)
	case jsonValInt, jsonValFloat:
		cast := "numeric"
		if jv.kind == jsonValFloat {
			cast = "double precision"
		}
		b.WriteString("(CASE WHEN jsonb_typeof(")
		writePGNode(b, col, segs)
		b.WriteString(") = 'number' THEN (")
		writePGText(b, col, segs)
		b.WriteString(")::" + cast + " END)").WriteOp(op).Arg(jv.arg)
	case jsonValInt64, jsonValUint64:
		regex := "^-?[0-9]+$"
		if jv.kind == jsonValUint64 {
			regex = "^[0-9]+$"
		}
		if isRange {
			b.WriteString("(CASE WHEN jsonb_typeof(")
			writePGNode(b, col, segs)
			b.WriteString(") IN ('number', 'string') AND ")
			writePGText(b, col, segs)
			b.WriteString(" ~ ").Arg(regex).WriteString(" THEN (")
			writePGText(b, col, segs)
			b.WriteString(")::numeric END)").WriteOp(op).WriteString("CAST(").Arg(jv.str).WriteString(" AS numeric)")
			return
		}
		if op == sql.OpNEQ {
			writePGIntStringGuard(b, col, segs, regex)
			b.WriteString(" AND ")
		} else {
			b.WriteString("jsonb_typeof(")
			writePGNode(b, col, segs)
			b.WriteString(") IN ('number', 'string') AND ")
		}
		writePGText(b, col, segs)
		b.WriteOp(op).Arg(jv.str)
	}
}

func writeMySQLCompare(b *sql.Builder, col, jsonPath string, jv jsonVal, op sql.Op, isRange bool) {
	switch jv.kind {
	case jsonValString:
		if isRange {
			b.WriteString("(CASE WHEN ")
			writeMySQLType(b, col, jsonPath)
			b.WriteString(" = 'STRING' THEN ")
			writeMySQLUnquote(b, col, jsonPath)
			b.WriteString(" COLLATE utf8mb4_bin END)").WriteOp(op).Arg(jv.str)
			return
		}
		writeMySQLType(b, col, jsonPath)
		b.WriteString(" = 'STRING' AND ")
		writeMySQLUnquote(b, col, jsonPath)
		b.WriteString(" COLLATE utf8mb4_bin").WriteOp(op).Arg(jv.str)
	case jsonValBool:
		writeMySQLType(b, col, jsonPath)
		b.WriteString(" = 'BOOLEAN' AND (CASE WHEN ")
		writeMySQLType(b, col, jsonPath)
		b.WriteString(" = 'BOOLEAN' THEN ")
		writeMySQLUnquote(b, col, jsonPath)
		b.WriteString(" END)").WriteOp(op).Arg(strconv.FormatBool(jv.boolVal))
	case jsonValInt, jsonValFloat:
		if isRange {
			b.WriteString("(CASE WHEN ")
			writeMySQLType(b, col, jsonPath)
			b.WriteString(" IN ('INTEGER', 'UNSIGNED INTEGER', 'DOUBLE', 'DECIMAL') THEN ")
			writeMySQLExtract(b, col, jsonPath)
			b.WriteString(" END)").WriteOp(op).Arg(jv.arg)
			return
		}
		writeMySQLType(b, col, jsonPath)
		b.WriteString(" IN ('INTEGER', 'UNSIGNED INTEGER', 'DOUBLE', 'DECIMAL') AND ")
		writeMySQLExtract(b, col, jsonPath)
		b.WriteOp(op).Arg(jv.arg)
	case jsonValInt64, jsonValUint64:
		regex := "^-?[0-9]+$"
		if jv.kind == jsonValUint64 {
			regex = "^[0-9]+$"
		}
		if isRange {
			b.WriteString("(CASE WHEN ")
			writeMySQLIntStringGuard(b, col, jsonPath, regex)
			b.WriteString(" THEN CAST(")
			writeMySQLUnquote(b, col, jsonPath)
			b.WriteString(" AS DECIMAL(65, 0)) END)").WriteOp(op).WriteString("CAST(").Arg(jv.str).WriteString(" AS DECIMAL(65, 0))")
			return
		}
		if op == sql.OpNEQ {
			writeMySQLIntStringGuard(b, col, jsonPath, regex)
			b.WriteString(" AND ")
		} else {
			writeMySQLType(b, col, jsonPath)
			b.WriteString(" IN ('INTEGER', 'UNSIGNED INTEGER', 'STRING') AND ")
		}
		writeMySQLUnquote(b, col, jsonPath)
		b.WriteString(" COLLATE utf8mb4_bin").WriteOp(op).Arg(jv.str)
	}
}

func writeSQLiteCompare(b *sql.Builder, col, jsonPath string, jv jsonVal, op sql.Op, isRange bool) {
	switch jv.kind {
	case jsonValString:
		if isRange {
			b.WriteString("(CASE WHEN ")
			writeSQLiteType(b, col, jsonPath)
			b.WriteString(" = 'text' THEN ")
			writeSQLiteExtract(b, col, jsonPath)
			b.WriteString(" END)").WriteOp(op).Arg(jv.str)
			return
		}
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = 'text' AND ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteOp(op).Arg(jv.str)
	case jsonValBool:
		want := jv.boolVal
		if op == sql.OpNEQ {
			want = !want
		}
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = '").WriteString(strconv.FormatBool(want)).WriteByte('\'')
	case jsonValInt, jsonValFloat:
		if isRange {
			b.WriteString("(CASE WHEN ")
			writeSQLiteType(b, col, jsonPath)
			b.WriteString(" IN ('integer', 'real') THEN ")
			writeSQLiteExtract(b, col, jsonPath)
			b.WriteString(" END)").WriteOp(op).Arg(jv.arg)
			return
		}
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" IN ('integer', 'real') AND ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteOp(op).Arg(jv.arg)
	case jsonValInt64, jsonValUint64:
		if isRange {
			var arg int64
			if jv.kind == jsonValUint64 {
				arg = int64(jv.uint64V)
			} else {
				arg = jv.int64V
			}
			b.WriteString("(CASE WHEN ")
			writeSQLiteIntStringGuard(b, col, jsonPath, jv.kind == jsonValUint64)
			b.WriteString(" THEN CAST(")
			writeSQLiteExtract(b, col, jsonPath)
			b.WriteString(" AS INTEGER) END)").WriteOp(op).Arg(arg)
			return
		}
		if op == sql.OpNEQ {
			writeSQLiteIntStringGuard(b, col, jsonPath, jv.kind == jsonValUint64)
			b.WriteString(" AND ")
		} else {
			writeSQLiteType(b, col, jsonPath)
			b.WriteString(" IN ('integer', 'text') AND ")
		}
		b.WriteString("CAST(")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteString(" AS TEXT)").WriteOp(op).Arg(jv.str)
	}
}

func jsonTypeGuardPredicate(col string, segs []jsonPathSeg, jsonPath string, kind jsonValKind) *sql.Predicate {
	return sql.P(func(b *sql.Builder) {
		switch b.Dialect() {
		case dialect.Postgres:
			switch kind {
			case jsonValString:
				b.WriteString("jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'string'")
			case jsonValBool:
				b.WriteString("jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'boolean'")
			case jsonValInt, jsonValFloat:
				b.WriteString("jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'number'")
			case jsonValInt64:
				writePGIntStringGuard(b, col, segs, "^-?[0-9]+$")
			case jsonValUint64:
				writePGIntStringGuard(b, col, segs, "^[0-9]+$")
			}
		case dialect.MySQL:
			switch kind {
			case jsonValString:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'STRING'")
			case jsonValBool:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'BOOLEAN'")
			case jsonValInt, jsonValFloat:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" IN ('INTEGER', 'UNSIGNED INTEGER', 'DOUBLE', 'DECIMAL')")
			case jsonValInt64:
				writeMySQLIntStringGuard(b, col, jsonPath, "^-?[0-9]+$")
			case jsonValUint64:
				writeMySQLIntStringGuard(b, col, jsonPath, "^[0-9]+$")
			}
		default:
			switch kind {
			case jsonValString:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" = 'text'")
			case jsonValBool:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" IN ('true', 'false')")
			case jsonValInt, jsonValFloat:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" IN ('integer', 'real')")
			case jsonValInt64, jsonValUint64:
				writeSQLiteIntStringGuard(b, col, jsonPath, kind == jsonValUint64)
			}
		}
	})
}

func writePGIntStringGuard(b *sql.Builder, col string, segs []jsonPathSeg, regex string) {
	b.WriteString("(jsonb_typeof(")
	writePGNode(b, col, segs)
	b.WriteString(") IN ('number', 'string') AND ")
	writePGText(b, col, segs)
	b.WriteString(" ~ ").Arg(regex).WriteByte(')')
}

func writeMySQLIntStringGuard(b *sql.Builder, col, jsonPath, regex string) {
	b.WriteByte('(')
	writeMySQLType(b, col, jsonPath)
	b.WriteString(" IN ('INTEGER', 'UNSIGNED INTEGER', 'STRING') AND ")
	writeMySQLUnquote(b, col, jsonPath)
	b.WriteString(" COLLATE utf8mb4_bin REGEXP ").Arg(regex).WriteByte(')')
}

func writeSQLiteIntStringGuard(b *sql.Builder, col, jsonPath string, unsigned bool) {
	b.WriteByte('(')
	if unsigned {
		b.WriteByte('(')
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = 'integer' AND ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteString(" >= 0) OR (")
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = 'text' AND ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteString(" <> '' AND ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteString(" NOT GLOB '*[^0-9]*')")
	} else {
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = 'integer' OR (")
		writeSQLiteType(b, col, jsonPath)
		b.WriteString(" = 'text' AND CAST(CAST(")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteString(" AS INTEGER) AS TEXT) = ")
		writeSQLiteExtract(b, col, jsonPath)
		b.WriteByte(')')
	}
	b.WriteByte(')')
}

func writeSQLiteEachMatch(b *sql.Builder, jv jsonVal) {
	switch jv.kind {
	case jsonValString:
		b.WriteString("type = 'text' AND value = ").Arg(jv.str)
	case jsonValBool:
		b.WriteString("type = '").WriteString(strconv.FormatBool(jv.boolVal)).WriteByte('\'')
	case jsonValInt, jsonValFloat:
		b.WriteString("type IN ('integer', 'real') AND value = ").Arg(jv.arg)
	case jsonValInt64:
		b.WriteString("((type = 'integer' AND value = ").Arg(jv.int64V).WriteString(") OR (type = 'text' AND value = ").Arg(jv.str).WriteString("))")
	case jsonValUint64:
		if jv.uint64V <= math.MaxInt64 {
			b.WriteString("((type = 'integer' AND value = ").Arg(int64(jv.uint64V)).WriteString(") OR (type = 'text' AND value = ").Arg(jv.str).WriteString("))")
			return
		}
		b.WriteString("type = 'text' AND value = ").Arg(jv.str)
	}
}

func jsonStringLike(column, pattern string, path []any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				b.WriteString("jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'string' AND ")
				writePGText(b, col, segs)
				b.WriteString(" LIKE ").Arg(pattern).WriteString(" ESCAPE ").Arg(`\`)
			case dialect.MySQL:
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'STRING' AND ")
				writeMySQLUnquote(b, col, jsonPath)
				b.WriteString(" COLLATE utf8mb4_bin LIKE ").Arg(pattern)
			default:
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" = 'text' AND ")
				writeSQLiteExtract(b, col, jsonPath)
				b.WriteString(" LIKE ").Arg(pattern).WriteString(" ESCAPE ").Arg(`\`)
			}
		}))
	}
}

func jsonLenCompare(column string, length int, op sql.Op, path []any) func(*sql.Selector) {
	return func(s *sql.Selector) {
		if !tablectx.Check(s, column) {
			return
		}
		segs, jsonPath, err := parseJSONPath(path)
		if err != nil {
			addJSONValidationError(s, column, err)
			return
		}
		if length < 0 {
			addJSONValidationError(s, column, fmt.Errorf("negative JSON array length %d", length))
			return
		}
		col := s.C(column)
		s.Where(sql.P(func(b *sql.Builder) {
			switch b.Dialect() {
			case dialect.Postgres:
				b.WriteString("(CASE WHEN jsonb_typeof(")
				writePGNode(b, col, segs)
				b.WriteString(") = 'array' THEN jsonb_array_length(")
				writePGNode(b, col, segs)
				b.WriteString(") END)").WriteOp(op).Arg(length)
			case dialect.MySQL:
				b.WriteString("(CASE WHEN ")
				writeMySQLType(b, col, jsonPath)
				b.WriteString(" = 'ARRAY' THEN JSON_LENGTH(").Ident(col).Comma().Arg(jsonPath).WriteString(") END)").WriteOp(op).Arg(length)
			default:
				b.WriteString("(CASE WHEN ")
				writeSQLiteType(b, col, jsonPath)
				b.WriteString(" = 'array' THEN JSON_ARRAY_LENGTH(").Ident(col).Comma().Arg(jsonPath).WriteString(") END)").WriteOp(op).Arg(length)
			}
		}))
	}
}

func writePGNode(b *sql.Builder, col string, segs []jsonPathSeg) {
	if len(segs) == 0 {
		b.Ident(col)
		return
	}
	b.WriteByte('(').Ident(col)
	for _, seg := range segs {
		if seg.isIndex {
			b.WriteString(" -> CAST(").Arg(seg.index).WriteString(" AS integer)")
		} else {
			b.WriteString(" -> CAST(").Arg(seg.key).WriteString(" AS text)")
		}
	}
	b.WriteByte(')')
}

func writePGText(b *sql.Builder, col string, segs []jsonPathSeg) {
	if len(segs) == 0 {
		b.WriteByte('(').Ident(col).WriteString(" #>> '{}')")
		return
	}
	b.WriteByte('(').Ident(col)
	for i, seg := range segs {
		op := " -> "
		if i == len(segs)-1 {
			op = " ->> "
		}
		if seg.isIndex {
			b.WriteString(op).WriteString("CAST(").Arg(seg.index).WriteString(" AS integer)")
		} else {
			b.WriteString(op).WriteString("CAST(").Arg(seg.key).WriteString(" AS text)")
		}
	}
	b.WriteByte(')')
}

func writeMySQLExtract(b *sql.Builder, col, jsonPath string) {
	b.WriteString("JSON_EXTRACT(").Ident(col).Comma().Arg(jsonPath).WriteByte(')')
}

func writeMySQLType(b *sql.Builder, col, jsonPath string) {
	b.WriteString("JSON_TYPE(")
	writeMySQLExtract(b, col, jsonPath)
	b.WriteByte(')')
}

func writeMySQLUnquote(b *sql.Builder, col, jsonPath string) {
	b.WriteString("JSON_UNQUOTE(")
	writeMySQLExtract(b, col, jsonPath)
	b.WriteByte(')')
}

func writeSQLiteType(b *sql.Builder, col, jsonPath string) {
	b.WriteString("JSON_TYPE(").Ident(col).Comma().Arg(jsonPath).WriteByte(')')
}

func writeSQLiteExtract(b *sql.Builder, col, jsonPath string) {
	b.WriteString("JSON_EXTRACT(").Ident(col).Comma().Arg(jsonPath).WriteByte(')')
}

func addJSONValidationError(s *sql.Selector, column string, err error) {
	tablectx.AddError(s, &ValidationError{Table: s.TableName(), Column: column, Err: err})
}
