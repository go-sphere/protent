// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package migrate holds the database schema.
package migrate

import (
	"entgo.io/ent/dialect/sql/schema"
	"entgo.io/ent/schema/field"
)

var adminColumns = []*schema.Column{
	{Name: "id", Type: field.TypeInt64, Increment: true},
	{Name: "username", Type: field.TypeString, Unique: true, Default: ""},
	{Name: "nickname", Type: field.TypeString, Default: ""},
	{Name: "avatar", Type: field.TypeString, Default: ""},
	{Name: "password", Type: field.TypeString, Default: ""},
	{Name: "roles", Type: field.TypeJSON, Default: "[]"},
	{Name: "created_at", Type: field.TypeInt64, Default: 0},
	{Name: "updated_at", Type: field.TypeInt64, Default: 0},
}

var adminSessionColumns = []*schema.Column{
	{Name: "id", Type: field.TypeInt64, Increment: true},
	{Name: "uid", Type: field.TypeInt64, Default: 0},
	{Name: "session_key", Type: field.TypeString, Size: 36, Default: ""},
	{Name: "expires", Type: field.TypeInt64, Default: 0},
	{Name: "is_revoked", Type: field.TypeBool, Default: false},
	{Name: "created_at", Type: field.TypeInt64, Default: 0},
	{Name: "updated_at", Type: field.TypeInt64, Default: 0},
}

var settingColumns = []*schema.Column{
	{Name: "id", Type: field.TypeString},
	{Name: "value", Type: field.TypeBytes, Default: ""},
}

var sampleColumns = []*schema.Column{
	{Name: "id", Type: field.TypeInt64, Increment: true},
	{Name: "code", Type: field.TypeString, Unique: true, Size: 32, Default: ""},
	{Name: "note", Type: field.TypeString, Size: 2147483647, Default: ""},
	{Name: "lang", Type: field.TypeString, Default: "en"},
	{Name: "i32", Type: field.TypeInt32, Default: 0},
	{Name: "i64", Type: field.TypeInt64, Default: 0},
	{Name: "u32", Type: field.TypeUint32, Default: 0},
	{Name: "u64", Type: field.TypeUint64, Default: 0},
	{Name: "f32", Type: field.TypeFloat32, Default: 0},
	{Name: "f64", Type: field.TypeFloat64, Default: 0},
	{Name: "flag", Type: field.TypeBool, Default: false},
	{Name: "blob", Type: field.TypeBytes, Size: 100000, Default: ""},
	{Name: "kind", Type: field.TypeInt32, Default: 0},
	{Name: "status", Type: field.TypeString, Default: ""},
	{Name: "opt_str", Type: field.TypeString, Nullable: true},
	{Name: "opt_i64", Type: field.TypeInt64, Nullable: true},
	{Name: "opt_flag", Type: field.TypeBool, Nullable: true},
	{Name: "opt_blob", Type: field.TypeBytes, Nullable: true},
	{Name: "opt_kind", Type: field.TypeInt32, Nullable: true},
	{Name: "opt_status", Type: field.TypeString, Nullable: true},
	{Name: "at", Type: field.TypeTime, SchemaType: map[string]string{"mysql": "datetime(6)"}, Nullable: true},
	{Name: "profile", Type: field.TypeJSON, Nullable: true},
	{Name: "extra", Type: field.TypeJSON, Nullable: true},
	{Name: "tags", Type: field.TypeJSON, Default: "[]"},
	{Name: "nums", Type: field.TypeJSON, Default: "[]"},
	{Name: "statuses", Type: field.TypeJSON, Default: "[]"},
	{Name: "profiles", Type: field.TypeJSON, Default: "[]"},
	{Name: "counts", Type: field.TypeJSON, Default: "{}"},
	{Name: "status_by_id", Type: field.TypeJSON, Default: "{}"},
	{Name: "profile_by_name", Type: field.TypeJSON, Default: "{}"},
	{Name: "parent_id", Type: field.TypeInt64, Default: 0},
	{Name: "created_at", Type: field.TypeTime, SchemaType: map[string]string{"mysql": "datetime(6)"}, Nullable: true},
	{Name: "updated_at", Type: field.TypeInt64, Default: 0},
}

// Tables is the schema of the database.
var Tables = []*schema.Table{
	{
		Name:       "admins",
		Columns:    adminColumns,
		PrimaryKey: adminColumns[:1],
	},
	{
		Name:       "admin_sessions",
		Columns:    adminSessionColumns,
		PrimaryKey: adminSessionColumns[:1],
		Indexes: []*schema.Index{
			{Name: "adminsession_uid", Columns: []*schema.Column{adminSessionColumns[1]}},
		},
	},
	{
		Name:       "settings",
		Columns:    settingColumns,
		PrimaryKey: settingColumns[:1],
	},
	{
		Name:       "samples",
		Columns:    sampleColumns,
		PrimaryKey: sampleColumns[:1],
		Indexes: []*schema.Index{
			{Name: "sample_kind_i64", Columns: []*schema.Column{sampleColumns[12], sampleColumns[5]}},
		},
	},
}
