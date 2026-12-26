package plugin

import (
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protoreflect"

	protentpb "github.com/go-sphere/protent/sphere/protent"
)

// kind is how a field is stored. It selects the codec, the predicates and the
// column type.
type kind int

const (
	kindScalar kind = iota
	kindBytes
	kindEnum       // number
	kindEnumString // string
	kindTimestamp
	kindMessage // JSON
	kindList    // JSON array
	kindMap     // JSON object
)

type table struct {
	Msg     *protogen.Message
	GoName  string    // Admin
	Pkg     string    // admin: the name of the subpackage
	Name    string    // admins
	Comment string    // of the database
	Columns []*column // the primary key first
	Indexes []index
	Checks  []check
	// ForeignKeys holds the columns that have one.
	ForeignKeys []*column
	// Sensitive holds every sensitive field, those without a column included.
	Sensitive []*protogen.Field
	// ReferencedBy holds the columns of any table that point to this one.
	ReferencedBy []*column
}

func (t *table) Key() *column { return t.Columns[0] }

type column struct {
	Table    *table
	Field    *protogen.Field
	Opts     *protentpb.Column
	Name     string
	Kind     kind
	Elem     kind         // of the values of a list or map
	Enum     *enumStrings // for a field, or its values, stored as enum strings
	Optional bool         // has a pointer, or nil for bytes
	Target   *table       // the table of references
	// ForeignKey is the name of the constraint, or empty.
	ForeignKey string
	Comment    string // of the database
	// Literal is the default of a scalar as a Go expression, and EnumDefault that
	// of an enum. DBLiteral is the one of the database schema.
	Literal, DBLiteral string
	EnumDefault        *protogen.EnumValue
}

// IsKey reports whether the column is the primary key.
func (c *column) IsKey() bool { return c.Field.Desc.Name() == "id" }

// CanBeUnset reports whether the message tells an unset field from a zero one.
func (c *column) CanBeUnset() bool {
	return c.Optional || c.Kind == kindTimestamp || c.Kind == kindMessage
}

// Nullable reports whether the column accepts NULL, which is an unset field.
func (c *column) Nullable() bool { return c.CanBeUnset() && !c.Opts.GetRequired() }

func (c *column) IsJSON() bool {
	return c.Kind == kindMessage || c.Kind == kindList || c.Kind == kindMap
}

func (c *column) IsString() bool { return c.Kind == kindScalar && c.GoKind() == "string" }

// MaxLength returns the length that is checked before a value is written, or 0.
// The limit of an own type of MySQL is not known.
func (c *column) MaxLength() int {
	if n := c.Opts.GetSize(); n != 0 {
		return int(n)
	}
	if c.IsString() && !c.Opts.GetText() && c.Opts.GetSqlType()["mysql"] == "" {
		return defaultSize
	}
	return 0
}

func (c *column) IsInteger() bool {
	switch c.GoKind() {
	case "int32", "int64", "uint32", "uint64":
		return c.Kind == kindScalar
	}
	return false
}

func (c *column) IsFloat() bool {
	return c.Kind == kindScalar && (c.GoKind() == "float32" || c.GoKind() == "float64")
}

// GoKind returns the Go type of a scalar field.
func (c *column) GoKind() string { return scalarType(c.Field.Desc.Kind()) }

type index struct {
	Name    string
	Unique  bool
	Columns []*column
	Desc    []*column
	Prefix  map[*column]uint32
	Where   string
}

// check is a CHECK constraint.
type check struct {
	Name string // of the constraint
	Expr string
}

// enumStrings is an enum that is stored as a string.
type enumStrings struct {
	Enum   *protogen.Enum
	Values []enumString // one per number
}

type enumString struct {
	Value *protogen.EnumValue
	Text  string
}

// scalarType returns the Go type of a scalar kind, or "" for another kind.
func scalarType(k protoreflect.Kind) string {
	switch k {
	case protoreflect.BoolKind:
		return "bool"
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return "int32"
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return "int64"
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return "uint32"
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return "uint64"
	case protoreflect.FloatKind:
		return "float32"
	case protoreflect.DoubleKind:
		return "float64"
	case protoreflect.StringKind:
		return "string"
	}
	return ""
}
