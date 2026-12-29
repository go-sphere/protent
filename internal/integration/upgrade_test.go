package integration_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	atlas "ariga.io/atlas/sql/schema"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/runtime"
)

// TestUpgrade migrates databases of earlier releases, whose statements are in
// testdata/schema/<version>/<database>.sql. A new version of protent, of ent/ or
// of atlas must not change a table whose message is the same.
//
// The files are history: never edit or regenerate them. PROTENT_SAVE_SCHEMA=v1.2.3
// writes those of a release that has none yet.
func TestUpgrade(t *testing.T) {
	database := databaseName(t, openEmpty(t))
	if version := os.Getenv("PROTENT_SAVE_SCHEMA"); version != "" {
		saveSchema(t, filepath.Join("testdata", "schema", version, database+".sql"))
	}
	files, err := filepath.Glob(filepath.Join("testdata", "schema", "*", database+".sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no schemas of %s: %v", database, err)
	}
	for _, file := range files {
		t.Run(filepath.Base(filepath.Dir(file)), func(t *testing.T) {
			ctx := t.Context()
			client := db.NewClient(openEmpty(t))
			script := must[[]byte](t)(os.ReadFile(file))
			if err := runScript(ctx, client, string(script)); err != nil {
				t.Fatal(err)
			}
			if _, err := client.ExecContext(ctx, rebind("INSERT INTO samples (id, code, note, i64, flag, `blob`, status, opt_i64, at, tags, nums, statuses, profiles, counts, status_by_id, profile_by_name) "+
				"VALUES (7, 'old', '长', -5, '1', 'b', 'paid', 0, '2026-03-04 05:06:07.5', '[\"x\"]', '[]', '[]', '[]', '{\"n\":1}', '{}', '{}')")); err != nil {
				t.Fatal(err)
			}
			if err := client.Migrate(ctx, onlyAdditions(t)); err != nil {
				t.Fatal(err)
			}
			mustNotMigrate(t, client)
			equal(t, "Get", must[*dbpb.Sample](t)(client.Sample.Get(ctx, 7)), &dbpb.Sample{
				Id: 7, Code: "old", Note: "长", Lang: "en", I64: -5, Flag: true, Blob: []byte("b"), Status: dbpb.Status_STATUS_PAID, OptI64: new(int64(0)),
				At: timestamppb.New(time.Date(2026, 3, 4, 5, 6, 7, 5e8, time.UTC)), Tags: []string{"x"}, Counts: map[string]int64{"n": 1},
			})
		})
	}
}

// onlyAdditions reports every change but new tables, new columns, indexes with a new
// column, and new defaults of MySQL: the messages of this module may get more of them.
func onlyAdditions(t *testing.T) protent.MigrateOption {
	return runtime.WithSchemaOptions(schema.WithDiffHook(func(next schema.Differ) schema.Differ {
		return schema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
			changes, err := next.Diff(current, desired)
			for _, c := range changes {
				switch c := c.(type) {
				case *atlas.AddTable:
				case *atlas.ModifyTable:
					var added []*atlas.Column
					for _, c := range c.Changes {
						if c, ok := c.(*atlas.AddColumn); ok {
							added = append(added, c.C)
						}
					}
					for _, change := range c.Changes {
						switch change := change.(type) {
						case *atlas.AddColumn:
							continue
						case *atlas.ModifyColumn:
							// Before v0.1.0-rc.2, a long column of MySQL had no default.
							if onMySQL && change.Change == atlas.ChangeDefault && change.From.Default == nil {
								continue
							}
						case *atlas.AddIndex:
							if slices.ContainsFunc(change.I.Parts, func(p *atlas.IndexPart) bool { return slices.Contains(added, p.C) }) {
								continue
							}
						}
						t.Errorf("table %s: %T: %+v", c.T.Name, change, change)
					}
				default:
					t.Errorf("%T: %+v", c, c)
				}
			}
			return changes, err
		})
	}))
}

// databaseName returns the name of the files in testdata/schema.
func databaseName(t *testing.T, drv *sql.Driver) string {
	t.Helper()
	if !onMySQL {
		return map[string]string{dialect.SQLite: "sqlite", dialect.Postgres: "postgres"}[database]
	}
	var version string
	if err := drv.DB().QueryRowContext(t.Context(), "SELECT VERSION()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(version, "MariaDB") {
		return "mariadb"
	}
	return "mysql"
}

// saveSchema writes the statements that create all tables, unless file exists.
func saveSchema(t *testing.T, file string) {
	t.Helper()
	if _, err := os.Stat(file); err == nil {
		return
	}
	var script bytes.Buffer
	if err := db.NewClient(openEmpty(t)).WriteMigration(t.Context(), &script); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, script.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
