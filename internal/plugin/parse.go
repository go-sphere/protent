package plugin

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	protentpb "github.com/go-sphere/protent/sphere/protent"
)

const (
	// maxVarchar and maxIndexed are limits of MySQL with utf8mb4, in characters. A
	// row has 65535 bytes, and the primary key takes some.
	maxVarchar = 16381
	maxIndexed = 768
	// maxKeyBytes is the limit of MySQL for all columns of an index.
	maxKeyBytes = 4 * maxIndexed
	// defaultSize is the size of a string column without the option, and of a
	// string enum.
	defaultSize = 255
	// maxKeyColumns is the limit of MySQL for the columns of an index.
	maxKeyColumns = 16
	// maxIdent is the limit of PostgreSQL. MySQL accepts one more.
	maxIdent = 63
	// maxTableComment and maxColumnComment are limits of MySQL, in characters.
	maxTableComment  = 2048
	maxColumnComment = 1024
	// withoutMySQL ends the errors that a project without MySQL can turn off.
	withoutMySQL = "; without MySQL, set the plugin parameter dialect"
)

var identifier = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

// parser builds the model and collects every problem it finds.
type parser struct {
	cfg    *Config
	errs   []error
	tables []*table
	enums  map[protoreflect.FullName]*enumStrings
	funcs  map[string]*column // the first column of each default_func
}

// failf records a problem of a message, a field or an enum value.
func (p *parser) failf(d protoreflect.Descriptor, format string, args ...any) {
	file := d.ParentFile()
	pos := file.Path()
	if loc := file.SourceLocations().ByDescriptor(d); loc.Path != nil {
		pos = fmt.Sprintf("%s:%d:%d", pos, loc.StartLine+1, loc.StartColumn+1)
	}
	p.errs = append(p.errs, fmt.Errorf("%s: %s: %s", pos, d.FullName(), fmt.Sprintf(format, args...)))
}

// parse returns the tables of the files to generate, or all problems at once.
func parse(files []*protogen.File, cfg *Config) (*parser, error) {
	p := &parser{
		cfg:   cfg,
		enums: make(map[protoreflect.FullName]*enumStrings),
		funcs: make(map[string]*column),
	}
	files = slices.Clone(files)
	slices.SortFunc(files, func(a, b *protogen.File) int { return cmp.Compare(a.Desc.Path(), b.Desc.Path()) })
	for _, f := range files {
		if !f.Generate {
			continue
		}
		for _, m := range f.Messages {
			p.findNested(m)
			if opts := tableOptions(m); opts != nil {
				p.parseTable(m, opts)
			}
		}
	}
	p.checkTableNames()
	p.checkEnumNames()
	for _, t := range p.tables {
		p.resolveReferences(t)
	}
	return p, errors.Join(p.errs...)
}

func tableOptions(m *protogen.Message) *protentpb.Table {
	return proto.GetExtension(m.Desc.Options(), protentpb.E_Table).(*protentpb.Table)
}

func columnOptions(f *protogen.Field) *protentpb.Column {
	return proto.GetExtension(f.Desc.Options(), protentpb.E_Column).(*protentpb.Column)
}

func (p *parser) findNested(m *protogen.Message) {
	for _, n := range m.Messages {
		if tableOptions(n) != nil {
			p.failf(n.Desc, "a nested message cannot be a table: move it to the top level")
		}
		p.findNested(n)
	}
}

func (p *parser) parseTable(m *protogen.Message, opts *protentpb.Table) {
	if m.Desc.ParentFile().Syntax() != protoreflect.Proto3 {
		p.failf(m.Desc, "a table must be in a proto3 file")
		return
	}
	t := &table{
		Msg:    m,
		GoName: m.GoIdent.GoName,
		Pkg:    strings.ToLower(strings.ReplaceAll(m.GoIdent.GoName, "_", "")),
		Name:   opts.GetName(),
	}
	if t.Name == "" {
		t.Name = tableName(t.GoName)
	}
	p.checkIdent(m.Desc, "table", t.Name)
	t.Comment = p.comment(m.Desc, m.Comments, maxTableComment)
	p.tables = append(p.tables, t)

	hasKey := false
	for _, f := range m.Fields {
		opts := columnOptions(f)
		if opts.GetSensitive() {
			t.Sensitive = append(t.Sensitive, f)
		}
		if f.Desc.Name() == "id" {
			hasKey = true
			p.checkKey(f, opts)
		}
		if opts.GetIgnore() {
			p.checkIgnored(f, opts)
			continue
		}
		c := p.parseColumn(t, f, opts)
		if c == nil {
			continue
		}
		if f.Desc.Name() == "id" {
			t.Columns = slices.Insert(t.Columns, 0, c)
		} else {
			t.Columns = append(t.Columns, c)
		}
	}
	if !hasKey {
		p.failf(m.Desc, "a table needs a primary key: add a field named id, an integer or a string")
	}
	byName := make(map[string]*column)
	for _, c := range t.Columns {
		// Column names are not case-sensitive in any supported database.
		name := strings.ToLower(c.Name)
		if other := byName[name]; other != nil {
			p.failf(c.Field.Desc, "the column name %q is already used by the field %s: set another name", c.Name, other.Field.Desc.Name())
		}
		byName[name] = c
	}
	for _, idx := range opts.GetIndexes() {
		p.parseIndex(t, idx)
	}
	p.parseChecks(t, opts.GetChecks())
}

// comment returns the first paragraph of a proto comment for the database, or nothing
// without the parameter.
func (p *parser) comment(d protoreflect.Descriptor, c protogen.CommentSet, limit int) string {
	if !p.cfg.Comments {
		return ""
	}
	var words []string
	for line := range strings.Lines(string(cmp.Or(c.Leading, c.Trailing))) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "buf:") {
			continue
		}
		if line == "" && len(words) > 0 {
			break
		}
		words = append(words, strings.Fields(line)...)
	}
	// The migration escapes what is not printable as Go does, not as SQL does, and MySQL
	// keeps comments in utf8mb3. Either way it would find a difference every time.
	text := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r > 0xFFFF {
			return -1
		}
		return r
	}, strings.Join(words, " "))
	// It also takes a text in quotes for one that is already escaped.
	if n := len(text); n > 1 && text[0] == text[n-1] && strings.ContainsRune("\"'", rune(text[0])) {
		text += "."
	}
	if n := utf8.RuneCountInString(text); n > limit {
		p.failf(d, "the first paragraph of the comment has %d characters, and MySQL keeps at most %d: shorten it", n, limit)
	}
	return text
}

func (p *parser) checkKey(f *protogen.Field, opts *protentpb.Column) {
	d := f.Desc
	integer := false
	switch scalarType(d.Kind()) {
	case "int32", "int64", "uint32", "uint64":
		integer = true
	}
	switch {
	case d.IsList() || d.IsMap() || !integer && d.Kind() != protoreflect.StringKind:
		p.failf(d, "the primary key must be an integer or a string")
	case d.HasOptionalKeyword():
		p.failf(d, "the primary key cannot be optional")
	}
	if opts.GetIgnore() || opts.GetSensitive() {
		p.failf(d, "the primary key cannot be ignored or sensitive")
	}
	if opts.GetUnique() {
		p.failf(d, "the primary key is always unique: remove the option")
	}
	if opts.GetDefault() != "" || opts.GetAutoTime() != 0 {
		p.failf(d, "the primary key cannot have default or auto_time: use default_func")
	}
	if opts.GetUpdateFunc() != "" {
		p.failf(d, "the primary key cannot have update_func: it never changes")
	}
}

// checkIgnored rejects options that have no effect without a column. sensitive
// has one: Redact clears the field.
func (p *parser) checkIgnored(f *protogen.Field, opts *protentpb.Column) {
	rest := proto.CloneOf(opts)
	rest.Ignore, rest.Sensitive = false, false
	if !proto.Equal(rest, &protentpb.Column{}) {
		p.failf(f.Desc, "ignore can only be combined with sensitive: the field has no column")
	}
}

func (p *parser) parseColumn(t *table, f *protogen.Field, opts *protentpb.Column) *column {
	d := f.Desc
	c := &column{
		Table:    t,
		Field:    f,
		Opts:     opts,
		Name:     cmp.Or(opts.GetName(), string(d.Name())),
		Optional: d.HasOptionalKeyword() && d.Message() == nil,
	}
	if f.Oneof != nil && !f.Oneof.Desc.IsSynthetic() {
		p.failf(d, "a member of a oneof cannot be stored: set ignore on it, or use separate fields")
		return nil
	}
	if d.IsMap() && d.MapKey().Kind() == protoreflect.BoolKind {
		p.failf(d, "a map with bool keys cannot be stored as JSON: use another key type")
		return nil
	}
	switch {
	case d.IsList():
		c.Kind = kindList
		c.Elem, c.Enum = p.valueKind(f)
	case d.IsMap():
		c.Kind = kindMap
		c.Elem, c.Enum = p.valueKind(f.Message.Fields[1])
	default:
		c.Kind, c.Enum = p.valueKind(f)
	}
	p.checkIdent(d, "column", c.Name)
	c.Comment = p.comment(d, f.Comments, maxColumnComment)
	if f.GoName == t.GoName {
		p.failf(d, "the method Set%s would exist twice, for the field and for the message: rename the field", f.GoName)
	}
	p.checkOptions(c)
	p.parseDefault(c)
	return c
}

// valueKind returns the kind of a field without regard to repeated.
func (p *parser) valueKind(f *protogen.Field) (kind, *enumStrings) {
	switch d := f.Desc; {
	case d.Enum() != nil:
		if e := p.enumStrings(f.Enum); e != nil {
			return kindEnumString, e
		}
		return kindEnum, nil
	case d.Message() != nil:
		if d.Message().FullName() == "google.protobuf.Timestamp" {
			return kindTimestamp, nil
		}
		return kindMessage, nil
	case d.Kind() == protoreflect.BytesKind:
		return kindBytes, nil
	}
	return kindScalar, nil
}

// enumStrings returns the strings of an enum, or nil if it is stored as a
// number. It checks an enum once.
func (p *parser) enumStrings(enum *protogen.Enum) *enumStrings {
	name := enum.Desc.FullName()
	if e, ok := p.enums[name]; ok {
		return e
	}
	text := func(v *protogen.EnumValue) string {
		return proto.GetExtension(v.Desc.Options(), protentpb.E_EnumString).(string)
	}
	has := func(v *protogen.EnumValue) bool { return proto.HasExtension(v.Desc.Options(), protentpb.E_EnumString) }
	if !slices.ContainsFunc(enum.Values, has) {
		p.enums[name] = nil
		return nil
	}
	e := &enumStrings{Enum: enum}
	p.enums[name] = e
	byNumber := make(map[protoreflect.EnumNumber]string)
	byText := make(map[string]*protogen.EnumValue)
	for _, v := range enum.Values {
		n := v.Desc.Number()
		if !has(v) {
			continue
		}
		s := text(v)
		switch other, ok := byNumber[n]; {
		case s == "":
			p.failf(v.Desc, "enum_string cannot be empty")
			continue
		case utf8.RuneCountInString(s) > defaultSize:
			p.failf(v.Desc, "enum_string is longer than %d characters", defaultSize)
		case ok && other != s:
			p.failf(v.Desc, "enum_string %q differs from %q of another name of the number %d", s, other, n)
			continue
		case ok:
			continue
		}
		// MySQL compares strings without regard to case by default.
		if other := byText[strings.ToLower(s)]; other != nil {
			p.failf(v.Desc, "enum_string %q is already used by %s, or differs only in case", s, other.Desc.Name())
			continue
		}
		byNumber[n] = s
		byText[strings.ToLower(s)] = v
		e.Values = append(e.Values, enumString{Value: v, Text: s})
	}
	for _, v := range enum.Values {
		if _, ok := byNumber[v.Desc.Number()]; !ok && !has(v) && v.Desc.Number() != 0 {
			p.failf(v.Desc, "enum_string is missing: other values of the enum have one, so every value except zero needs it")
		}
	}
	return e
}

func (p *parser) checkOptions(c *column) {
	d, o := c.Field.Desc, c.Opts
	if o.GetSize() != 0 && !c.IsString() && c.Kind != kindBytes {
		p.failf(d, "size is only for string and bytes")
	}
	if o.GetText() && !c.IsString() {
		p.failf(d, "text is only for string")
	}
	if o.GetText() && o.GetSize() != 0 {
		p.failf(d, "text and size exclude each other")
	}
	if p.cfg.mysql() && c.IsString() && o.GetSize() > maxVarchar && o.GetSqlType()["mysql"] == "" {
		p.failf(d, "size is more than the %d characters a MySQL varchar can hold: use text%s", maxVarchar, withoutMySQL)
	}
	switch {
	case c.IsKey():
		if c.IsString() {
			p.checkIndexable(c, d, "the primary key")
		}
	case o.GetUnique():
		p.checkIndexable(c, d, "unique")
	}
	if o.GetImmutable() && o.GetAutoTime() == protentpb.AutoTime_AUTO_TIME_UPDATE {
		p.failf(d, "immutable and AUTO_TIME_UPDATE exclude each other: use AUTO_TIME_CREATE")
	}
	if o.GetRequired() && c.Kind == kindScalar && c.GoKind() == "bool" && !c.Optional {
		p.failf(d, "required on a bool would reject false: remove it, or make the field optional")
	}
	if auto := o.GetAutoTime(); auto != 0 && c.Kind != kindTimestamp && (c.Kind != kindScalar || c.GoKind() != "int64") {
		p.failf(d, "auto_time is only for int64 and google.protobuf.Timestamp")
	}
	if o.GetTimeUnit() != 0 && (o.GetAutoTime() == 0 || c.Kind != kindScalar) {
		p.failf(d, "time_unit is only for an integer with auto_time")
	}
	if name := o.GetCollation(); name != "" {
		if !c.IsString() && c.Kind != kindEnumString {
			p.failf(d, "collation is only for string and for an enum with enum_string")
		} else if !identifier.MatchString(name) {
			p.failf(d, "the collation %q may only have letters, digits and underscores", name)
		}
	}
	if o.GetOnDelete() != 0 {
		p.checkForeignKey(c)
	}
	if o.GetUpdateFunc() != "" && (o.GetImmutable() || o.GetAutoTime() != 0) {
		p.failf(d, "update_func cannot be combined with immutable or auto_time")
	}
	for _, name := range slices.Sorted(maps.Keys(o.GetSqlType())) {
		if !slices.Contains(dialects, name) {
			p.failf(d, "sql_type has the unknown dialect %q: use mysql, which includes MariaDB, postgres or sqlite3", name)
		} else if o.GetSqlType()[name] == "" {
			p.failf(d, "sql_type of %s is empty", name)
		}
	}
	sources := 0
	for _, set := range []bool{o.GetDefault() != "", o.GetDefaultFunc() != "", o.GetAutoTime() != 0} {
		if set {
			sources++
		}
	}
	if sources > 1 {
		p.failf(d, "default, default_func and auto_time exclude each other")
	}
}

func (p *parser) checkForeignKey(c *column) {
	d, o := c.Field.Desc, c.Opts
	switch {
	case o.GetReferences() == "":
		p.failf(d, "on_delete needs references")
	case o.GetOnDelete() == protentpb.OnDelete_ON_DELETE_SET_NULL && !c.Nullable():
		p.failf(d, "ON_DELETE_SET_NULL needs a field that is optional and not required")
	case !c.Optional && !o.GetRequired() && !c.IsKey():
		p.failf(d, "a column with on_delete must be optional or required: an unset field is stored as zero, and there is no such row")
	}
}

// checkIndexable rejects columns that MySQL cannot index without a prefix
// length. An own sql_type is trusted.
func (p *parser) checkIndexable(c *column, d protoreflect.Descriptor, what string) {
	if !p.cfg.mysql() || c.Opts.GetSqlType()["mysql"] != "" {
		return
	}
	switch {
	case c.IsJSON() || c.Kind == kindBytes || c.Opts.GetText():
		p.failf(d, "%s needs an index, and MySQL cannot index the JSON, bytes or text column %s%s", what, c.Name, withoutMySQL)
	case c.Opts.GetSize() > maxIndexed && c.IsString():
		p.failf(d, "%s needs an index, and MySQL cannot index the column %s with more than %d characters%s", what, c.Name, maxIndexed, withoutMySQL)
	}
}

// useFunc records that an option of the column names a registered function.
func (p *parser) useFunc(c *column, option, name string) {
	d := c.Field.Desc
	if name == "" {
		return
	}
	if _, ok := p.cfg.Funcs[name]; !ok {
		p.failf(d, "%s %q is not registered: add the plugin parameter func.%s=import/path;Ident", option, name, name)
	} else if first := p.funcs[name]; first == nil {
		p.funcs[name] = c
	} else if !sameType(first, c) {
		p.failf(d, "%s %q already returns the type of %s, which differs: register another function", option, name, first.Field.Desc.FullName())
	}
}

func (p *parser) parseDefault(c *column) {
	d := c.Field.Desc
	p.useFunc(c, "default_func", c.Opts.GetDefaultFunc())
	p.useFunc(c, "update_func", c.Opts.GetUpdateFunc())
	raw := c.Opts.GetDefault()
	if raw == "" {
		if c.Kind == kindEnumString && !c.Optional {
			p.checkText(c, c.Enum.text(0)) // the default in the database
		}
		return
	}
	var err error
	switch {
	case c.Kind == kindEnum || c.Kind == kindEnumString:
		i := slices.IndexFunc(c.Field.Enum.Values, func(v *protogen.EnumValue) bool { return string(v.Desc.Name()) == raw })
		if i < 0 {
			p.failf(d, "default %q is not a value of %s: use the name of one", raw, c.Field.Enum.Desc.FullName())
			return
		}
		v := c.Field.Enum.Values[i]
		c.EnumDefault = v
		c.DBLiteral = strconv.Itoa(int(v.Desc.Number()))
		if c.Kind == kindEnumString {
			text := c.Enum.text(v.Desc.Number())
			p.checkText(c, text)
			c.DBLiteral = strconv.Quote(text)
		}
		return
	case c.Kind != kindScalar:
		p.failf(d, "default is only for scalars and enums: use default_func")
		return
	case c.IsString():
		if n := c.MaxLength(); n != 0 && utf8.RuneCountInString(raw) > n {
			p.failf(d, "default is longer than the %d characters of the column", n)
		}
		p.checkText(c, raw)
		c.Literal = strconv.Quote(raw)
	case c.GoKind() == "bool":
		var v bool
		v, err = strconv.ParseBool(raw)
		c.Literal = strconv.FormatBool(v)
		if v && !c.Optional {
			p.failf(d, "a message cannot say false for a bool with the default true, because it would look unset: make the field optional, and also required if the column should not accept NULL")
		}
	case c.IsFloat():
		var v float64
		bits := 64
		if c.GoKind() == "float32" {
			bits = 32
		}
		if v, err = strconv.ParseFloat(raw, bits); err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
			err = errors.New("not a finite number")
		}
		c.Literal = strconv.FormatFloat(v, 'g', -1, bits)
	case strings.HasPrefix(c.GoKind(), "u"):
		var v uint64
		v, err = strconv.ParseUint(raw, 10, bitSize(c.GoKind()))
		c.Literal = strconv.FormatUint(v, 10)
	default:
		var v int64
		v, err = strconv.ParseInt(raw, 10, bitSize(c.GoKind()))
		c.Literal = strconv.FormatInt(v, 10)
	}
	if err != nil {
		p.failf(d, "default %q is not a valid %s", raw, c.GoKind())
	}
	c.DBLiteral = c.Literal
	if c.GoKind() == "uint64" {
		// It may not fit into an int, the type of an untyped constant.
		c.DBLiteral = "uint64(" + c.Literal + ")"
	}
}

// checkText rejects a database default that MySQL or MariaDB would store
// differently, or change again in every migration: ent does not escape it for
// them, and they do not report it as it was written.
func (p *parser) checkText(c *column, text string) {
	if !p.cfg.mysql() {
		return
	}
	quoted := len(text) > 1 && text[0] == text[len(text)-1] && (text[0] == '\'' || text[0] == '"')
	lost := func(r rune) bool {
		// The default of a text column is an expression, with fewer escapes.
		return r == '\\' || r == '\n' || r == '\r' || r > 0xFFFF || c.Opts.GetText() && (r == '\'' || unicode.IsControl(r))
	}
	if quoted || strings.ContainsFunc(text, lost) {
		p.failf(c.Field.Desc, "MySQL cannot keep the default %q: it has a backslash, a line break or an emoji, is in quotes, or has a single quote or a control character in a text column; use default_func%s", text, withoutMySQL)
	}
}

func bitSize(goKind string) int {
	n, _ := strconv.Atoi(goKind[len(goKind)-2:])
	return n
}

func (e *enumStrings) text(n protoreflect.EnumNumber) string {
	for _, v := range e.Values {
		if v.Value.Desc.Number() == n {
			return v.Text
		}
	}
	return ""
}

// sameType reports whether the values of two columns have the same Go type.
func sameType(a, b *column) bool {
	x, y := a.Field.Desc, b.Field.Desc
	if x.IsMap() || y.IsMap() {
		return x.IsMap() && y.IsMap() && x.MapKey().Kind() == y.MapKey().Kind() && sameValue(x.MapValue(), y.MapValue())
	}
	return x.IsList() == y.IsList() && sameValue(x, y)
}

func sameValue(x, y protoreflect.FieldDescriptor) bool {
	switch {
	case x.Message() != nil && y.Message() != nil:
		return x.Message().FullName() == y.Message().FullName()
	case x.Enum() != nil && y.Enum() != nil:
		return x.Enum().FullName() == y.Enum().FullName()
	case scalarType(x.Kind()) != "" && scalarType(y.Kind()) != "":
		return scalarType(x.Kind()) == scalarType(y.Kind())
	}
	return x.Kind() == y.Kind()
}

func (p *parser) parseIndex(t *table, opts *protentpb.Index) {
	d := t.Msg.Desc
	if len(opts.GetFields()) == 0 {
		p.failf(d, "an index needs at least one field")
		return
	}
	idx := index{Unique: opts.GetUnique(), Where: opts.GetWhere(), Prefix: make(map[*column]uint32)}
	parts := []string{strings.ToLower(t.GoName)}
	for _, name := range opts.GetFields() {
		i := slices.IndexFunc(t.Columns, func(c *column) bool { return string(c.Field.Desc.Name()) == name })
		if i < 0 {
			p.failf(d, "the index field %q does not exist or has no column: use the name of a proto field", name)
			return
		}
		c := t.Columns[i]
		if slices.Contains(idx.Columns, c) {
			p.failf(d, "the index names the field %s twice", name)
			return
		}
		if n, ok := opts.GetPrefix()[name]; ok {
			p.checkPrefix(c, d, n, idx.Unique)
			idx.Prefix[c] = n
		} else {
			p.checkIndexable(c, d, "the index")
		}
		if slices.Contains(opts.GetDesc(), name) {
			idx.Desc = append(idx.Desc, c)
		}
		idx.Columns = append(idx.Columns, c)
		parts = append(parts, c.Name)
	}
	for _, name := range slices.Concat(opts.GetDesc(), slices.Sorted(maps.Keys(opts.GetPrefix()))) {
		if !slices.Contains(opts.GetFields(), name) {
			p.failf(d, "desc or prefix has %q, which is not in the fields of the index", name)
		}
	}
	if n := len(idx.Columns); p.cfg.mysql() && n > maxKeyColumns {
		p.failf(d, "the index on %s has %d fields, and MySQL allows %d%s", strings.Join(parts, ", "), n, maxKeyColumns, withoutMySQL)
	}
	if n := keyBytes(idx); p.cfg.mysql() && n > maxKeyBytes {
		p.failf(d, "the index on %s has %d bytes, and MySQL allows %d: set a smaller size, or index fewer fields%s", strings.Join(parts, ", "), n, maxKeyBytes, withoutMySQL)
	}
	idx.Name = cmp.Or(opts.GetName(), strings.Join(parts, "_"))
	p.checkIdent(d, "index", idx.Name)
	if strings.EqualFold(idx.Name, "primary") {
		p.failf(d, "the index name %q is reserved by MySQL: set another name", idx.Name)
	}
	t.Indexes = append(t.Indexes, idx)
}

// checkPrefix rejects a prefix that MySQL does not accept, or that would make the
// databases disagree on what is unique.
func (p *parser) checkPrefix(c *column, d protoreflect.Descriptor, n uint32, unique bool) {
	switch size := c.Opts.GetSize(); {
	case !c.IsString() && c.Kind != kindBytes:
		p.failf(d, "prefix is only for string and bytes, and %s is neither", c.Name)
	case n == 0:
		p.failf(d, "the prefix of %s is 0", c.Name)
	case !c.Opts.GetText() && c.Opts.GetSqlType()["mysql"] == "" && c.IsString() && n >= cmp.Or(size, defaultSize), c.Kind == kindBytes && size != 0 && n >= size:
		p.failf(d, "the prefix of %s is not shorter than the column: remove it", c.Name)
	case unique:
		p.failf(d, "unique and prefix exclude each other: SQLite would compare all of %s, and MySQL only its start", c.Name)
	}
}

// parseChecks names a constraint after its condition as well: the migration
// compares constraints by name, and would not notice another condition.
func (p *parser) parseChecks(t *table, checks []*protentpb.Check) {
	d := t.Msg.Desc
	seen := make(map[string]bool)
	for _, c := range checks {
		name, expr := c.GetName(), strings.TrimSpace(c.GetExpr())
		switch {
		case name == "" || expr == "":
			p.failf(d, "a check needs a name and an expr")
			continue
		case seen[strings.ToLower(name)]:
			p.failf(d, "the check %q exists twice", name)
			continue
		}
		seen[strings.ToLower(name)] = true
		sum := sha256.Sum256([]byte(expr))
		full := fmt.Sprintf("%s_%s_%x", t.Name, name, sum[:4])
		p.checkIdent(d, "check", full)
		t.Checks = append(t.Checks, check{Name: full, Expr: expr})
	}
}

// keyBytes returns the size of an index in MySQL, or 0 if a column has a type of
// its own, which is trusted.
func keyBytes(idx index) int {
	n := 0
	for _, c := range idx.Columns {
		prefix, ok := idx.Prefix[c]
		switch {
		case ok && c.Kind == kindBytes:
			n += int(prefix)
		case ok:
			n += 4 * int(prefix)
		case c.Opts.GetSqlType()["mysql"] != "":
			return 0
		case c.IsString() || c.Kind == kindEnumString:
			n += 4 * cmp.Or(int(c.Opts.GetSize()), defaultSize)
		case c.Kind == kindTimestamp || c.IsFloat() || strings.HasSuffix(c.GoKind(), "64"):
			n += 8
		case c.GoKind() == "bool":
			n++
		default:
			n += 4
		}
	}
	return n
}

func (p *parser) checkIdent(d protoreflect.Descriptor, what, name string) {
	if !identifier.MatchString(name) {
		p.failf(d, "the %s name %q may only have letters, digits and underscores", what, name)
	}
	if strings.HasPrefix(strings.ToLower(name), "sqlite_") {
		p.failf(d, "the %s name %q is reserved by SQLite: set another name", what, name)
	}
	if len(name) > maxIdent {
		p.failf(d, "the %s name %q is longer than %d characters: set a shorter name", what, name, maxIdent)
	}
}

// reservedPackages are the names a subpackage cannot have: directories, files
// and a type of the generated package, and names Go treats specially.
var reservedPackages = []string{"client", "documentation", "enums", "migrate", "predicate", "init", "internal", "main", "testdata", "vendor"}

// reservedMessages are the methods of the client, which has a field per table.
var reservedMessages = []string{
	"BeginTx", "Close", "Commit", "Debug", "Driver", "ExecContext", "OnCommit", "OnRollback", "QueryContext",
	"Rollback", "WithTx", "WriteMigration",
}

// nameConflict reports a table whose message has a name the generated code needs.
func (p *parser) nameConflict(t *table) {
	p.failf(t.Msg.Desc, "the name %s conflicts with the generated code: rename the message, and set table.Name to keep the table", t.GoName)
}

func (p *parser) checkTableNames() {
	byPkg := make(map[string]*table)
	// SQLite has one namespace for tables and the indexes of all tables, and no
	// database is case-sensitive everywhere.
	byName := make(map[string]*table)
	take := func(t *table, d protoreflect.Descriptor, what, name string) {
		if other := byName[strings.ToLower(name)]; other != nil {
			p.failf(d, "the %s name %q is already used by %s: set another name", what, name, other.Msg.Desc.FullName())
			return
		}
		byName[strings.ToLower(name)] = t
	}
	for _, t := range p.tables {
		d := t.Msg.Desc
		if slices.Contains(reservedPackages, t.Pkg) || token.IsKeyword(t.Pkg) || types.Universe.Lookup(t.Pkg) != nil || slices.Contains(reservedMessages, t.GoName) {
			p.nameConflict(t)
		}
		if other := byPkg[t.Pkg]; other != nil {
			p.failf(d, "the generated package %s is already used by %s: rename one of the messages", t.Pkg, other.Msg.Desc.FullName())
		} else {
			byPkg[t.Pkg] = t
		}
		take(t, d, "table", t.Name)
	}
	for _, t := range p.tables {
		var unique []string
		for _, c := range t.Columns {
			if c.Opts.GetUnique() {
				unique = append(unique, strings.ToLower(c.Name))
				take(t, c.Field.Desc, "index", t.Name+"_"+c.Name+"_key")
			}
		}
		for _, idx := range t.Indexes {
			if c := implicitIndex(unique, idx); c != "" {
				p.failf(t.Msg.Desc, "the index name %q is one that MySQL gives the unique column %s: set another name", idx.Name, c)
				continue
			}
			take(t, t.Msg.Desc, "index", idx.Name)
		}
	}
}

// implicitIndex returns the unique column whose index in MySQL could have the name
// of idx, or "". It is the column name, or that and a number: tag, tag_2. The
// migration takes such an index for the one of the column, and leaves it out.
func implicitIndex(unique []string, idx index) string {
	name := strings.ToLower(idx.Name)
	for _, c := range unique {
		rest, ok := strings.CutPrefix(name, c+"_")
		// The migration cuts off all these characters, not only the prefix.
		_, err := strconv.Atoi(strings.TrimLeft(rest, c+"_"))
		if name == c || idx.Unique && ok && err == nil {
			return c
		}
	}
	return ""
}

// checkEnumNames reports enums that need the same variable in package enums.
func (p *parser) checkEnumNames() {
	byName := make(map[string]*enumStrings)
	for _, e := range p.usedEnums() {
		name := e.Enum.GoIdent.GoName
		if other := byName[name]; other != nil {
			p.failf(e.Enum.Desc, "the generated name enums.%s is already used by %s: rename one of the enums", name, other.Enum.Desc.FullName())
			continue
		}
		byName[name] = e
	}
}

// usedEnums returns the enums of the tables that are stored as strings.
func (p *parser) usedEnums() []*enumStrings {
	var out []*enumStrings
	for _, e := range p.enums {
		if e != nil {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b *enumStrings) int { return cmp.Compare(a.Enum.Desc.FullName(), b.Enum.Desc.FullName()) })
	return out
}

// parseForeignKey adds the foreign key of a column whose target is known.
func (p *parser) parseForeignKey(c *column) {
	d, key := c.Field.Desc, c.Target.Key()
	if c.IsString() && c.Opts.GetCollation() != key.Opts.GetCollation() || !maps.Equal(c.Opts.GetSqlType(), key.Opts.GetSqlType()) {
		p.failf(d, "a foreign key needs the sql_type and the collation of the primary key it points to")
	}
	if !c.IsKey() && !c.Opts.GetUnique() && !slices.ContainsFunc(c.Table.Indexes, func(idx index) bool {
		return idx.Columns[0] == c && idx.Where == "" && idx.Prefix[c] == 0
	}) {
		p.failf(d, "a foreign key needs an index that starts with %s: without one, every delete of a %s reads the whole table", c.Field.Desc.Name(), c.Target.GoName)
	}
	c.ForeignKey = c.Table.Name + "_" + c.Name + "_fkey"
	p.checkIdent(d, "foreign key", c.ForeignKey)
	c.Table.ForeignKeys = append(c.Table.ForeignKeys, c)
}

func (p *parser) resolveReferences(t *table) {
	for _, c := range t.Columns {
		name := c.Opts.GetReferences()
		if name == "" {
			continue
		}
		i := slices.IndexFunc(p.tables, func(t *table) bool { return string(t.Msg.Desc.FullName()) == name })
		if i < 0 {
			p.failf(c.Field.Desc, "references %q is not a table: use the full name of the message, and strategy: all in buf.gen.yaml", name)
			continue
		}
		target := p.tables[i]
		if len(target.Columns) == 0 || !target.Key().IsKey() {
			continue // already reported: the target has no usable primary key
		}
		if c.Kind != kindScalar || c.GoKind() != target.Key().GoKind() {
			p.failf(c.Field.Desc, "the type differs from the primary key of %s, which is %s", name, target.Key().GoKind())
			continue
		}
		c.Target = target
		target.ReferencedBy = append(target.ReferencedBy, c)
		if c.Opts.GetOnDelete() != 0 {
			p.parseForeignKey(c)
		}
	}
}
