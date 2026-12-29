package atlas_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"ariga.io/atlas/sql/migrate"
	atlas "ariga.io/atlas/sql/schema"

	"github.com/go-sphere/protent"
	protentatlas "github.com/go-sphere/protent/atlas"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/entsql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
)

func sampleTables() []*schema.Table {
	usersID := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	usersEmail := &schema.Column{Name: "email", Type: field.TypeString, Unique: true}
	usersBio := &schema.Column{
		Name:       "bio",
		Type:       field.TypeString,
		SchemaType: map[string]string{dialect.MySQL: "text"},
		Default:    "empty",
		Collation:  "utf8mb4_bin",
	}
	users := &schema.Table{
		Name:       "users",
		Comment:    "user accounts",
		Columns:    []*schema.Column{usersID, usersEmail, usersBio},
		PrimaryKey: []*schema.Column{usersID},
		Indexes: []*schema.Index{
			{
				Name:    "users_active_email",
				Columns: []*schema.Column{usersEmail},
				Annotation: &entsql.IndexAnnotation{
					Where: "email <> ''",
				},
			},
		},
	}

	ordersID := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	ordersUserID := &schema.Column{Name: "user_id", Type: field.TypeInt64}
	orders := &schema.Table{
		Name:       "orders",
		Columns:    []*schema.Column{ordersID, ordersUserID},
		PrimaryKey: []*schema.Column{ordersID},
		ForeignKeys: []*schema.ForeignKey{
			{
				Symbol:     "orders_users_id",
				Columns:    []*schema.Column{ordersUserID},
				RefTable:   users,
				RefColumns: []*schema.Column{usersID},
				OnDelete:   schema.Cascade,
			},
		},
	}
	return []*schema.Table{users, orders}
}

func TestStateReaderOffline(t *testing.T) {
	tables := sampleTables()

	for _, d := range []string{dialect.MySQL, dialect.Postgres, dialect.SQLite} {
		t.Run(d, func(t *testing.T) {
			sr, err := protentatlas.StateReader(d, tables)
			if err != nil {
				t.Fatal(err)
			}
			// Repeated ReadState calls must succeed and never mutate caller's tables.
			for range 2 {
				realm, err := sr.ReadState(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if realm == nil || len(realm.Schemas) != 1 {
					t.Fatalf("unexpected realm: %+v", realm)
				}
				s := realm.Schemas[0]
				u, ok := s.Table("users")
				if !ok {
					t.Fatal("missing users table")
				}
				o, ok := s.Table("orders")
				if !ok || len(o.ForeignKeys) != 1 {
					t.Fatalf("orders = %+v", o)
				}
				bio, ok := u.Column("bio")
				if !ok {
					t.Fatal("missing bio column")
				}
				if d == dialect.MySQL {
					rx, ok := bio.Default.(*atlas.RawExpr)
					if !ok || rx.X != "(_utf8mb4'empty')" {
						t.Fatalf("mysql bio default = %#v", bio.Default)
					}
				}
				if d == dialect.Postgres {
					idx, ok := u.Index("users_active_email")
					if !ok {
						t.Fatal("missing users_active_email index")
					}
					var comment *atlas.Comment
					for _, a := range idx.Attrs {
						if c, ok := a.(*atlas.Comment); ok {
							comment = c
						}
					}
					if comment == nil || comment.Text != "WHERE email <> ''" {
						t.Fatalf("postgres partial index comment = %#v", comment)
					}
				}
			}
			if tables[0].Columns[2].Default != "empty" || tables[0].Columns[2].Collation != "utf8mb4_bin" {
				t.Fatalf("StateReader mutated caller tables: %+v", tables[0].Columns[2])
			}
		})
	}

	t.Run("WithoutForeignKeys", func(t *testing.T) {
		sr, err := protentatlas.StateReader(dialect.SQLite, tables, protent.WithoutForeignKeys())
		if err != nil {
			t.Fatal(err)
		}
		realm, err := sr.ReadState(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		o, _ := realm.Schemas[0].Table("orders")
		if len(o.ForeignKeys) != 0 {
			t.Fatalf("expected 0 FKs, got %d", len(o.ForeignKeys))
		}
	})

	t.Run("Errors", func(t *testing.T) {
		if _, err := protentatlas.StateReader("oracle", tables); err == nil {
			t.Fatal("expected unsupported dialect error")
		}
		bad := sampleTables()
		bad[0].Indexes[0].Unique = true
		if _, err := protentatlas.StateReader(dialect.MySQL, bad); err == nil {
			t.Fatal("expected MySQL unique partial index error")
		}
	})
}

func TestWriteSQLOffline(t *testing.T) {
	tables := sampleTables()

	for _, d := range []string{dialect.MySQL, dialect.Postgres, dialect.SQLite} {
		t.Run(d, func(t *testing.T) {
			var buf bytes.Buffer
			if err := protentatlas.WriteSQL(t.Context(), d, &buf, tables); err != nil {
				t.Fatal(err)
			}
			sqlText := buf.String()
			if !strings.Contains(sqlText, "CREATE TABLE") || !strings.Contains(sqlText, "users") || !strings.Contains(sqlText, "orders") {
				t.Fatalf("unexpected DDL for %s:\n%s", d, sqlText)
			}
			if !strings.Contains(sqlText, "FOREIGN KEY") {
				t.Fatalf("expected FOREIGN KEY in %s DDL:\n%s", d, sqlText)
			}
			if !strings.Contains(sqlText, ";\n") {
				t.Fatalf("expected semicolon-terminated statements in %s DDL:\n%s", d, sqlText)
			}
		})
	}

	t.Run("WithoutForeignKeys and Empty", func(t *testing.T) {
		var buf bytes.Buffer
		if err := protentatlas.WriteSQL(t.Context(), dialect.Postgres, &buf, tables, protent.WithoutForeignKeys()); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "FOREIGN KEY") {
			t.Fatalf("expected no FOREIGN KEY:\n%s", buf.String())
		}

		buf.Reset()
		if err := protentatlas.WriteSQL(t.Context(), dialect.SQLite, &buf, nil); err != nil {
			t.Fatal(err)
		}
		if buf.Len() != 0 {
			t.Fatalf("expected empty output for no tables, got %q", buf.String())
		}
	})

	t.Run("NilWriter", func(t *testing.T) {
		if err := protentatlas.WriteSQL(t.Context(), dialect.SQLite, nil, tables); err == nil {
			t.Fatal("expected error for nil writer")
		}
	})

	t.Run("SchemaName", func(t *testing.T) {
		for _, tc := range []struct {
			dialect string
			want    string
		}{
			{dialect.Postgres, `"app"."users"`},
			{dialect.MySQL, "`app`.`users`"},
			{dialect.SQLite, "`app`.`users`"},
		} {
			t.Run(tc.dialect, func(t *testing.T) {
				var buf bytes.Buffer
				if err := protentatlas.WriteSQL(t.Context(), tc.dialect, &buf, tables, protent.SchemaName("app")); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(buf.String(), tc.want) {
					t.Fatalf("expected %s qualifier %q in DDL:\n%s", tc.dialect, tc.want, buf.String())
				}

				buf.Reset()
				if err := protentatlas.WriteSQL(t.Context(), tc.dialect, &buf, tables); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(buf.String(), tc.want) {
					t.Fatalf("expected unqualified DDL without SchemaName:\n%s", buf.String())
				}
			})
		}
	})
}

type stubAtlasDriver struct {
	dialectName string
}

func (d *stubAtlasDriver) Dialect() string                              { return d.dialectName }
func (d *stubAtlasDriver) Close() error                                 { return nil }
func (d *stubAtlasDriver) Exec(context.Context, string, any, any) error { return errors.New("unused") }
func (d *stubAtlasDriver) Query(context.Context, string, any, any) error {
	return errors.New("unused")
}
func (d *stubAtlasDriver) Tx(context.Context) (dialect.Tx, error) { return nil, errors.New("unused") }

func TestWriteVersionedDiffValidation(t *testing.T) {
	tables := sampleTables()
	dir, err := migrate.NewLocalDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := protentatlas.WriteVersionedDiff(t.Context(), nil, dir, "init", tables); err == nil {
		t.Fatal("expected error for nil driver")
	}
	if err := protentatlas.WriteVersionedDiff(t.Context(), &stubAtlasDriver{dialectName: dialect.SQLite}, nil, "init", tables); err == nil {
		t.Fatal("expected error for nil dir")
	}
	if err := protentatlas.WriteVersionedDiff(t.Context(), &stubAtlasDriver{dialectName: "oracle"}, dir, "init", tables); err == nil {
		t.Fatal("expected error for unsupported dialect")
	}
	bad := sampleTables()
	bad[0].Indexes[0].Unique = true
	if err := protentatlas.WriteVersionedDiff(t.Context(), &stubAtlasDriver{dialectName: dialect.MySQL}, dir, "init", bad); err == nil {
		t.Fatal("expected error for MySQL unique partial index")
	}
}
