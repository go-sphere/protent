package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

type options struct {
	Package, GoPackage, ImportPath string
	Dialects                       []string
}

// schema is what the programs in helper write, which describe the fields.
type schema struct {
	Package string
	Schemas []string
	Tables  []*table
	Views   []string

	Fields   map[string]map[string]*info
	Messages map[string]*jsonMessage

	Docs map[string]string // the comments of the types
}

type table struct {
	Name, Message, Comment, Problem string
	Columns                         []*column
	Indexes                         []index
	Checks                          []check
	Notes                           []string
}

type column struct {
	Name, Field, Type, GoType, Comment    string
	Nullable, Nillable, Unique, Immutable bool
	Sensitive, HasDefault, DefaultExpr    bool
	Default                               any
	Enums                                 []string
	SchemaType                            map[string]string
	Collation, References, OnDelete       string
	Number                                int
}

type index struct {
	Name    string
	Columns []string
	Unique  bool
	Desc    []string
	Prefix  map[string]uint
	Where   string
	Ignored bool
}

type check struct{ Name, Expr string }

type info struct {
	Size                   int
	Default, UpdateDefault *function
	RejectsZero            bool
	Validators             []string
	JSON                   *jsonType
}

type function struct {
	Name, Type, Now string
	Zero            bool
}

type jsonType struct{ Label, Key, Type, Message, Import, Inexact string }

type jsonMessage struct {
	Name, GoType string
	Fields       []struct {
		Key  string
		Type *jsonType
	}
}

const (
	maxVarchar  = 16381 // the longest varchar of MySQL that protent accepts
	defaultSize = 255   // the size of a string in protent
	timestamp   = "google.protobuf.Timestamp"
	anyJSON     = "google.protobuf.Value"
)

// result is the proto file, the parameters of the plugin, the buf.gen.yaml snippet, and the notes for the reader.
type result struct {
	Proto      string
	Params     []string
	BufGenYAML string
	Notes      []string
}

type converter struct {
	*schema
	opts    options
	mysql   bool
	names   map[string]bool // the messages and enums of the file
	enums   map[string]string
	json    map[string]string
	pending []string // keys of the JSON messages to write
	funcs   map[string]*registered
	imports map[string]bool
	tables  map[string]*table
	notes   []string
	body    strings.Builder
}

func convert(s *schema, opts options) result {
	c := &converter{
		schema:  s,
		opts:    opts,
		mysql:   slices.Contains(opts.Dialects, "mysql"),
		names:   make(map[string]bool),
		enums:   make(map[string]string),
		json:    make(map[string]string),
		funcs:   make(map[string]*registered),
		imports: map[string]bool{"sphere/protent/protent.proto": true},
		tables:  make(map[string]*table),
	}
	for _, t := range s.Tables {
		if t.Problem == "" {
			c.names[t.Message], c.tables[t.Message] = true, t
		}
	}
	for _, t := range s.Tables {
		if t.Problem != "" {
			c.notef("the table %s is left out: %s. Migrate leaves it alone; read and write it with ExecContext and QueryContext, or give it a key named id", t.Name, t.Problem)
			continue
		}
		c.table(t)
	}
	for _, v := range s.Views {
		c.notef("the view %s is left out: read it with QueryAs", v)
	}
	for len(c.pending) > 0 {
		key := c.pending[0]
		c.pending = c.pending[1:]
		c.jsonMessage(s.Messages[key], c.json[key])
	}
	c.general()

	var b strings.Builder
	fmt.Fprintf(&b, "syntax = \"proto3\";\n\npackage %s;\n\n", opts.Package)
	for _, path := range slices.Sorted(maps.Keys(c.imports)) {
		fmt.Fprintf(&b, "import %q;\n", path)
	}
	if opts.GoPackage != "" {
		fmt.Fprintf(&b, "\noption go_package = %q;\n", opts.GoPackage)
	}
	b.WriteString(c.body.String())

	r := result{Proto: b.String(), Notes: c.notes}
	for _, d := range opts.Dialects {
		r.Params = append(r.Params, "dialect="+d)
	}
	for _, name := range slices.Sorted(maps.Keys(c.funcs)) {
		r.Params = append(r.Params, "func."+name+"="+c.funcs[name].target)
	}
	r.BufGenYAML = buildBufGenYAML(defaultImportPath(opts), r.Params)
	return r
}

func defaultImportPath(opts options) string {
	if opts.ImportPath != "" {
		return opts.ImportPath
	}
	if opts.GoPackage != "" {
		pkgPath, _, _ := strings.Cut(opts.GoPackage, ";")
		pkgPath = strings.TrimRight(pkgPath, "/")
		if pkgPath != "" {
			return pkgPath + "/internal/pkg/database/db"
		}
	}
	return "example.com/app/internal/pkg/database/db"
}

func buildBufGenYAML(importPath string, params []string) string {
	var b strings.Builder
	b.WriteString("version: v2\n")
	b.WriteString("plugins:\n")
	b.WriteString("  - local: [\"go\", \"tool\", \"protoc-gen-go\"]\n")
	b.WriteString("    out: api\n")
	b.WriteString("    opt: paths=source_relative\n")
	b.WriteString("  - local: [\"go\", \"tool\", \"protoc-gen-protent\"]\n")
	b.WriteString("    out: internal/pkg/database/db\n")
	b.WriteString("    strategy: all\n")
	b.WriteString("    opt:\n")
	fmt.Fprintf(&b, "      - import_path=%s\n", importPath)
	for _, p := range params {
		fmt.Fprintf(&b, "      - %s\n", p)
	}
	return b.String()
}

func (c *converter) notef(format string, args ...any) {
	c.notes = append(c.notes, fmt.Sprintf(format, args...))
}

// general adds the notes that concern no single field.
func (c *converter) general() {
	for _, name := range slices.Sorted(maps.Keys(c.funcs)) {
		f := c.funcs[name]
		switch fields := strings.Join(f.fields, ", "); {
		case strings.HasPrefix(f.target, "TODO;"):
			c.notef("the parameter func.%s stands for %s, which is not an exported function that returns %s: write one without parameters for %s", name, f.source, f.typ, fields)
		case strings.HasPrefix(f.target, c.Package+";"):
			c.notef("the parameter func.%s names a function of the schema package: move it to a package that stays without ent. It is for %s", name, fields)
		}
	}
	some := func(match func(*column) bool) bool {
		for _, t := range c.tables {
			if slices.ContainsFunc(t.Columns, match) {
				return true
			}
		}
		return false
	}
	if c.mysql && len(c.opts.Dialects) > 1 && some(func(col *column) bool { return col.Type == "string" && len(col.SchemaType) == 0 }) {
		c.notef("a string without MaxLen has at most %d characters, as ent has it on MySQL; on the other databases ent had no limit, so set size or text where values are longer", defaultSize)
	}
	if some(func(col *column) bool { return col.OnDelete != "" }) {
		c.notef("on_delete makes the foreign keys that ent makes; if the project migrates with protent.WithoutForeignKeys(), remove every on_delete")
	}
}

// message is a message to write.
type message struct {
	Comment, Name string
	Options       []string // of the table
	Fields        []*field
}

type field struct {
	Comment, Type, Name string
	Number              int
	JSONName            string
	Column              []string // options of the column
}

func (c *converter) table(t *table) {
	for _, n := range t.Notes {
		c.notef("%s %s", t.Message, n)
	}
	var validators []string
	for _, col := range t.Columns {
		if in := c.Fields[t.Message][col.Field]; in != nil && len(in.Validators) > 0 {
			validators = append(validators, col.Field+" ("+strings.Join(in.Validators, ", ")+")")
		}
	}
	if len(validators) > 0 {
		c.notef("%s has validators that protent does not have, so check these fields before a write: %s", t.Message, strings.Join(validators, ", "))
	}
	m := &message{Comment: cmp.Or(c.Docs[t.Message], t.Comment), Name: t.Message}
	fields := make(map[string]string) // by column
	for _, col := range t.Columns {
		fields[col.Name] = col.Field
	}
	for i, col := range t.Columns {
		f := c.column(t, col)
		f.Number = i + 1
		m.Fields = append(m.Fields, f)
	}
	numbered := make(map[int]bool)
	for _, col := range t.Columns {
		if col.Field == "id" {
			col.Number = cmp.Or(col.Number, 1) // the one of entproto
		}
		if col.Number > 0 {
			numbered[col.Number] = true
		}
	}
	if len(numbered) == len(t.Columns) {
		for i, col := range t.Columns {
			m.Fields[i].Number = col.Number
		}
		slices.SortStableFunc(m.Fields, func(a, b *field) int { return cmp.Compare(a.Number, b.Number) })
	}

	m.Options = append(m.Options, option("name", t.Name))
	var indexes, checks []string
	for _, i := range t.Indexes {
		indexes = append(indexes, c.index(t, i, fields))
	}
	for _, col := range t.Columns {
		starts := func(i index) bool { return i.Columns[0] == col.Name && i.Where == "" && len(i.Prefix) == 0 }
		if c.foreignKey(col) && !col.Unique && col.Field != "id" && !slices.ContainsFunc(t.Indexes, starts) {
			indexes = append(indexes, block([]string{list("fields", []string{col.Field})}))
			c.notef("%s.%s has a new index: protent asks for one on every foreign key", t.Message, col.Field)
		}
	}
	for _, ch := range t.Checks {
		checks = append(checks, block([]string{option("name", ch.Name), option("expr", ch.Expr)}))
	}
	if len(indexes) > 0 {
		m.Options = append(m.Options, "indexes: "+blocks(indexes))
	}
	if len(checks) > 0 {
		m.Options = append(m.Options, "checks: "+blocks(checks))
	}
	c.write(m)
}

func (c *converter) index(t *table, i index, fields map[string]string) string {
	names := func(columns []string) []string {
		var out []string
		for _, col := range columns {
			out = append(out, fields[col])
		}
		return out
	}
	opts := []string{list("fields", names(i.Columns))}
	if i.Unique {
		opts = append(opts, "unique: true")
	}
	if i.Name != strings.ToLower(strings.ReplaceAll(t.Message, "_", ""))+"_"+strings.Join(i.Columns, "_") {
		opts = append(opts, option("name", i.Name))
	}
	if len(i.Desc) > 0 {
		opts = append(opts, list("desc", names(i.Desc)))
	}
	// Only MySQL has a prefix in ent.
	for _, col := range slices.Sorted(maps.Keys(i.Prefix)) {
		if c.mysql {
			opts = append(opts, "prefix: "+block([]string{option("key", fields[col]), fmt.Sprintf("value: %d", i.Prefix[col])}))
		}
	}
	if i.Where != "" {
		opts = append(opts, option("where", i.Where))
	}
	if i.Ignored {
		c.notef("the index %s has a type, an operator class or included columns, which protent does not have", i.Name)
	}
	return block(opts)
}

// foreignKey reports whether the column points to a table that is in the file.
func (c *converter) foreignKey(col *column) bool {
	return c.tables[col.References] != nil && col.OnDelete != ""
}

var scalars = map[string]string{
	"bool": "bool", "string": "string", "bytes": "bytes", "uuid": "string", "other": "string", "time": timestamp,
	"int": "int64", "int8": "int32", "int16": "int32", "int32": "int32", "int64": "int64",
	"uint": "uint64", "uint8": "uint32", "uint16": "uint32", "uint32": "uint32", "uint64": "uint64",
	"float32": "float", "float64": "double",
}

// goTypes are the types that a function must return to be registered.
var goTypes = map[string]string{
	"bool": "bool", "string": "string", "bytes": "[]uint8", "int32": "int32", "int64": "int64",
	"uint32": "uint32", "uint64": "uint64", "float": "float32", "double": "float64",
}

func (c *converter) column(t *table, col *column) *field {
	at := t.Message + "." + col.Field
	key := col.Field == "id"
	in := c.Fields[t.Message][col.Field]
	if in == nil {
		in = &info{} // the column of an edge without a field, or an id that ent adds
	}
	f := &field{Comment: col.Comment, Name: col.Field, Type: scalars[col.Type]}
	add := func(opts ...string) { f.Column = append(f.Column, opts...) }

	if col.Name != col.Field {
		add(option("name", col.Name))
	}
	if col.Unique {
		add("unique: true")
	}
	if col.Immutable && !key {
		add("immutable: true")
	}
	if col.Sensitive {
		add("sensitive: true")
	}

	value, zero := literal(col.Default)
	if in.Default != nil && in.Default.Zero {
		zero, in.Default = true, nil
	}
	switch col.Type {
	case "enum":
		f.Type = c.enum(t, col)
		if value != "" {
			value = enumValue(f.Type, value)
		}
	case "json":
		f.Type = c.jsonField(at, in.JSON)
	}
	json := col.Type == "json"
	auto := c.autoTime(at, f.Type, in, key, col.Immutable)
	// A list or a message has no optional, and a value that every create sets needs none.
	set := !col.Nillable && (zero || auto != nil)
	// A message cannot say false for a bool with the default true otherwise.
	alwaysSet := col.Type == "bool" && value == "true" && !col.Nullable
	optional := col.Nullable && !json && col.Type != "time" && !set || alwaysSet
	if optional {
		f.Type = "optional " + f.Type
	}

	missing := !col.Nullable && !col.HasDefault // ent rejects a create without the field
	switch {
	case alwaysSet:
		add("required: true")
	case json || key && col.Type != "string" || col.Type == "bool":
	case optional:
		if in.RejectsZero {
			c.notef("%s rejects the zero value in ent; in protent, zero is a value of an optional field", at)
		}
	case in.RejectsZero,
		col.Type == "enum" && !col.Nullable,
		missing && (key || col.Type == "time" || col.Type == "uuid" || col.Type == "other" || c.foreignKey(col)):
		add("required: true")
	}

	switch size := in.Size; {
	case col.Type == "string" && (size > maxVarchar && c.mysql || size >= 1<<31-1 || size == 0 && !c.mysql && !key):
		add("text: true")
	case size > 0 && (col.Type == "string" || col.Type == "bytes"):
		add(fmt.Sprintf("size: %d", size))
	}

	switch {
	case auto != nil:
		add(auto...)
	case in.Default != nil:
		add(option("default_func", c.function(at, f.Type, in.Default)))
	case value != "" && !zero && !json && col.Type != "time":
		add(option("default", value))
	case col.HasDefault && !zero:
		c.notef("%s has a default that protent cannot have as a literal: use default_func", at)
	}
	if auto == nil && in.UpdateDefault != nil {
		add(option("update_func", c.function(at, f.Type, in.UpdateDefault)))
	}

	switch {
	case col.References == "":
	case c.tables[col.References] == nil:
		c.notef("%s points to %s, which is left out", at, col.References)
	default:
		add(option("references", c.opts.Package+"."+col.References))
		if c.foreignKey(col) {
			switch col.OnDelete {
			case "CASCADE":
				add("on_delete: ON_DELETE_CASCADE")
			case "SET NULL":
				add("on_delete: ON_DELETE_SET_NULL")
			default: // NO ACTION and RESTRICT
				add("on_delete: ON_DELETE_RESTRICT")
			}
		}
	}
	add(c.sqlType(at, col)...)
	if c.mysql && col.Collation != "" {
		add(option("collation", col.Collation))
	}

	if col.GoType != "" && !json && col.Type != "uuid" {
		c.notef("%s has the Go type %s in ent, and %s in protent", at, col.GoType, cmp.Or(goTypes[scalars[col.Type]], "that of the proto field"))
	}
	if col.DefaultExpr {
		c.notef("%s has a default of its own in the database, which protent does not keep", at)
	}
	return f
}

// autoTime returns the options of a column that the current time fills, or nil.
func (c *converter) autoTime(at, typ string, in *info, key, immutable bool) []string {
	now := func(f *function) string {
		if f == nil || key || typ != "int64" && typ != timestamp {
			return ""
		}
		return f.Now
	}
	created, updated := now(in.Default), now(in.UpdateDefault)
	unit := func(opts ...string) []string {
		if created == "milli" || updated == "milli" {
			opts = append(opts, "time_unit: TIME_UNIT_MILLI")
		}
		return opts
	}
	switch {
	case updated != "" && (created == updated || in.Default == nil):
		if created == "" {
			c.notef("%s gets the time also on creation, not only on an update", at)
		}
		return unit("auto_time: AUTO_TIME_UPDATE")
	case created != "" && in.UpdateDefault == nil:
		if !immutable {
			if _, ok := registrable(typ, in.Default); ok {
				return nil // default_func, which an upsert writes as well
			}
			c.notef("%s gets the time on creation only, as in ent, and an upsert with UpdateNewValues does not write it: for the time of the last change, use AUTO_TIME_UPDATE", at)
		}
		return unit("auto_time: AUTO_TIME_CREATE")
	}
	return nil
}

// registered is a function of default_func or update_func.
type registered struct {
	target string // import/path;Ident
	source string // the function of ent
	typ    string
	fields []string
}

var funcName = regexp.MustCompile(`^(.*?[^./]*)\.([A-Z]\w*)$`)

// registrable returns the plugin parameter for a function that returns the type of a
// field, as import/path;Ident.
func registrable(typ string, f *function) (string, bool) {
	m := funcName.FindStringSubmatch(f.Name)
	if m == nil || f.Type != goTypes[typ] {
		return "", false
	}
	path, err := url.PathUnescape(m[1])
	return path + ";" + m[2], err == nil
}

// function registers a function for default_func or update_func and returns its name.
func (c *converter) function(at, typ string, f *function) string {
	typ = strings.TrimPrefix(typ, "optional ")
	target, ok := registrable(typ, f)
	_, ident, _ := strings.Cut(target, ";")
	name := snake(ident)
	if !ok {
		// A function in a function has only a number.
		if name = snake(f.Name[strings.LastIndex(f.Name, ".")+1:]); strings.HasPrefix(name, "func") {
			name = snake(at)
		}
		target = "TODO;" + camel(name)
	}
	r := &registered{target: target, source: f.Name, typ: strings.ReplaceAll(cmp.Or(goTypes[typ], "the Go type of the field"), "uint8", "byte")}
	for base, n := name, 2; ; n++ {
		if c.funcs[name] == nil {
			c.funcs[name] = r
		}
		if old := c.funcs[name]; old.source == r.source && old.typ == r.typ {
			old.fields = append(old.fields, at)
			return name
		}
		name = base + "_" + strconv.Itoa(n)
	}
}

// sqlType returns the options for a type that ent would not choose by itself.
func (c *converter) sqlType(at string, col *column) []string {
	types := col.SchemaType
	if col.Type == "uuid" {
		types = map[string]string{"mysql": "char(36)", "postgres": "uuid", "sqlite3": "uuid"}
		maps.Copy(types, col.SchemaType)
		c.notef("%s is a UUID, and a string in protent", at)
	}
	var out []string
	for _, d := range slices.Sorted(maps.Keys(types)) {
		if slices.Contains(c.opts.Dialects, d) {
			out = append(out, "sql_type: "+block([]string{option("key", d), option("value", types[d])}))
		}
	}
	return out
}

// literal returns a default as text, and whether it is the zero value. It returns ""
// for one that has no literal.
func literal(v any) (text string, zero bool) {
	switch v := v.(type) {
	case string:
		return v, v == ""
	case bool:
		return strconv.FormatBool(v), !v
	case json.Number:
		n, err := v.Float64()
		return v.String(), err == nil && n == 0
	case []any:
		return "", len(v) == 0
	case map[string]any:
		return "", len(v) == 0
	}
	return "", false
}

// name returns a name for a message or an enum that the file does not have yet.
func (c *converter) name(name string) string {
	for c.names[name] {
		name += "Value"
	}
	c.names[name] = true
	return name
}

func enumSetKey(values []string) string {
	if len(values) == 0 {
		return ""
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	b, _ := json.Marshal(sorted)
	return string(b)
}

func (c *converter) enum(t *table, col *column) string {
	key := enumSetKey(col.Enums)
	if existing, ok := c.enums[key]; ok {
		return existing
	}
	name := c.name(t.Message + camel(col.Field))
	c.enums[key] = name
	fmt.Fprintf(&c.body, "\n// %s is the type of %s.%s.\nenum %s {\n  %s = 0;\n", name, t.Message, col.Field, name, enumValue(name, "unspecified"))
	seen := map[string]bool{enumValue(name, "unspecified"): true}
	for i, v := range col.Enums {
		value := enumValue(name, v)
		if seen[value] {
			c.notef("%s has two values for %s: rename one", name, value)
		}
		seen[value] = true
		fmt.Fprintf(&c.body, "  %s = %d [(sphere.protent.enum_string) = %s];\n", value, i+1, strconv.Quote(v))
	}
	c.body.WriteString("}\n")
	return name
}

func enumValue(enum, value string) string {
	return strings.ToUpper(snake(enum) + "_" + snake(value))
}

// jsonField returns the type of a JSON column.
func (c *converter) jsonField(at string, t *jsonType) string {
	// A single value would have a column of its own type.
	if t.Label != "repeated" && t.Key == "" && t.Message == "" && t.Import == "" && t.Type != "google.protobuf.Struct" {
		t = &jsonType{Type: anyJSON, Inexact: t.Inexact}
	}
	return c.jsonType(at, t)
}

func (c *converter) jsonType(at string, t *jsonType) string {
	if t.Inexact != "" {
		c.notef("%s has the Go type %s, which has no message: %s keeps any JSON", at, t.Inexact, anyJSON)
	}
	typ := t.Type
	switch {
	case t.Message != "":
		if c.json[t.Message] == "" {
			c.json[t.Message] = c.name(camel(c.Messages[t.Message].Name))
			c.pending = append(c.pending, t.Message)
		}
		typ = c.json[t.Message]
	case t.Import != "":
		c.imports[t.Import] = true
	case typ == timestamp:
		c.imports["google/protobuf/timestamp.proto"] = true
	case strings.HasPrefix(typ, "google.protobuf."):
		c.imports["google/protobuf/struct.proto"] = true
	}
	switch {
	case t.Key != "":
		return "map<" + t.Key + ", " + typ + ">"
	case t.Label != "":
		return t.Label + " " + typ
	}
	return typ
}

func (c *converter) jsonMessage(j *jsonMessage, name string) {
	c.notef("%s is the JSON of %s: protent writes the names of the proto fields, and an int64 as a string, so other readers of the column may need a change", name, j.GoType)
	m := &message{Comment: name + " is stored as JSON.", Name: name}
	seen := make(map[string]bool)
	for i, jf := range j.Fields {
		f := &field{Name: snake(jf.Key), Type: c.jsonType(name+"."+jf.Key, jf.Type), Number: i + 1}
		if f.Name == "" || unicode.IsDigit(rune(f.Name[0])) || seen[f.Name] {
			f.Name = "field_" + strconv.Itoa(i+1)
		}
		seen[f.Name] = true
		if jf.Key != f.Name && jf.Key != lowerCamel(f.Name) {
			f.JSONName = jf.Key
		}
		m.Fields = append(m.Fields, f)
	}
	c.write(m)
}

// write writes a message in the style of buf format.
func (c *converter) write(m *message) {
	b := &c.body
	b.WriteString("\n")
	comment(b, "", m.Comment)
	fmt.Fprintf(b, "message %s {\n", m.Name)
	if len(m.Options) > 0 {
		fmt.Fprintf(b, "  option (sphere.protent.table) = %s;\n\n", indent(braces(m.Options)))
	}
	for _, f := range m.Fields {
		if strings.HasSuffix(f.Type, timestamp) {
			c.imports["google/protobuf/timestamp.proto"] = true
		}
		comment(b, "  ", f.Comment)
		fmt.Fprintf(b, "  %s %s = %d", f.Type, f.Name, f.Number)
		switch {
		case f.JSONName != "":
			fmt.Fprintf(b, " [json_name = %s]", strconv.Quote(f.JSONName))
		case len(f.Column) > 0:
			fmt.Fprintf(b, " [(sphere.protent.column) = %s]", indent(braces(f.Column)))
		}
		b.WriteString(";\n")
	}
	b.WriteString("}\n")
}

func comment(b *strings.Builder, prefix, text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	for line := range strings.Lines(text) {
		b.WriteString(strings.TrimRight(prefix+"// "+strings.TrimSpace(line), " ") + "\n")
	}
}

func option(name, value string) string { return name + ": " + strconv.Quote(value) }

func indent(s string) string { return strings.ReplaceAll(s, "\n", "\n  ") }

// braces is block, on one line if it has only one.
func braces(lines []string) string {
	if len(lines) == 1 && !strings.Contains(lines[0], "\n") {
		return "{" + lines[0] + "}"
	}
	return block(lines)
}

func block(lines []string) string {
	return "{\n  " + indent(strings.Join(lines, "\n")) + "\n}"
}

func blocks(items []string) string {
	return "[\n  " + indent(strings.Join(items, ",\n")) + "\n]"
}

func list(name string, values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	if len(quoted) == 1 {
		return name + ": [" + quoted[0] + "]"
	}
	return name + ": [\n  " + strings.Join(quoted, ",\n  ") + "\n]"
}

// snake returns a name in snake case, with an underscore for what an identifier cannot have.
func snake(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			r = '_'
		}
		if unicode.IsUpper(r) && i > 0 {
			prev := runes[i-1]
			next := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || unicode.IsUpper(prev) && next {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return strings.Join(strings.FieldsFunc(b.String(), func(r rune) bool { return r == '_' }), "_")
}

func camel(s string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(snake(s), "_") {
		b.WriteString(upperFirst(part))
	}
	return b.String()
}

func lowerCamel(s string) string {
	s = camel(s)
	return strings.ToLower(s[:1]) + s[1:]
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// typeComments returns the comments of the types of a package.
func typeComments(dir string) (map[string]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	docs := make(map[string]string)
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, d := range file.Decls {
			decl, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range decl.Specs {
				if t, ok := s.(*ast.TypeSpec); ok {
					docs[t.Name.Name] = cmp.Or(t.Doc.Text(), decl.Doc.Text())
				}
			}
		}
	}
	return docs, nil
}
