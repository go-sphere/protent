package integration_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ariga.io/atlas/sql/migrate"

	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/schema/field"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/other"
	"github.com/go-sphere/protent/runtime"
)

// TestConcurrentMigrate: several instances of a service start at the same time.
func TestConcurrentMigrate(t *testing.T) {
	id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
	old := &schema.Table{Name: "samples", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{
		id, {Name: "code", Type: field.TypeString, Unique: true, Size: 32},
	}}
	for name, tables := range map[string][]*schema.Table{"new database": nil, "new columns": {old}} {
		for _, conns := range []int{0, 1} { // of the pool; 0 is no limit
			t.Run(fmt.Sprintf("%s, pool of %d", name, conns), func(t *testing.T) {
				drv := openEmpty(t)
				drv.DB().SetMaxOpenConns(conns)
				if err := runtime.Migrate(t.Context(), drv, tables); err != nil {
					t.Fatal(err)
				}
				client := db.NewClient(drv)
				var wg sync.WaitGroup
				for range 6 {
					wg.Go(func() {
						if err := client.Migrate(t.Context()); err != nil {
							t.Error(err)
						}
					})
				}
				wg.Wait()
				mustNotMigrate(t, client)
			})
		}
	}
}

// TestMigrateWaits: a migration waits for the one that runs, until its context ends, and
// neither leaves a lock behind.
func TestMigrateWaits(t *testing.T) {
	if onSQLite {
		t.Skip("SQLite has no lock to wait for: the migration starts again")
	}
	ctx := t.Context()
	client := db.NewClient(openEmpty(t))
	started, finish := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		var once sync.Once
		first <- client.Migrate(ctx, runtime.WithSchemaOptions(schema.WithApplyHook(func(next schema.Applier) schema.Applier {
			return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
				once.Do(func() {
					close(started)
					<-finish
				})
				return next.Apply(ctx, conn, plan)
			})
		})))
	}()
	<-started
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := client.Migrate(short); err == nil {
		t.Error("the second migration did not wait")
	}
	close(finish)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	mustNotMigrate(t, client)
}

// TestInsertOfAnotherVersion inserts rows without the columns that only another version
// of the service knows: a new column before all instances have the new version, and a
// removed one, which Migrate keeps.
func TestInsertOfAnotherVersion(t *testing.T) {
	ctx := t.Context()
	insert := func(t *testing.T, client *db.Client) {
		t.Helper()
		if _, err := client.ExecContext(ctx, "INSERT INTO samples (code) VALUES ('other')"); err != nil {
			t.Fatal(err)
		}
		m := must[*dbpb.Sample](t)(client.Sample.Query().Only(ctx))
		equal(t, "Only", m, &dbpb.Sample{Id: m.Id, Code: "other", Lang: "en"})
	}
	t.Run("new database", func(t *testing.T) {
		client := open(t)
		insert(t, client)
		// The other columns have a type of their own that does not accept the default.
		if _, err := client.ExecContext(ctx, "INSERT INTO bookings (amount, hash, paid, open) VALUES ('1.00', 'abcd', '1', '1')"); err != nil {
			t.Fatal(err)
		}
		if m := must[*other.Booking](t)(client.Booking.Query().Only(ctx)); m.Note != "none" || m.Terms != "standard" {
			t.Errorf("got %v", m)
		}
	})
	t.Run("upgraded database", func(t *testing.T) {
		if onPostgres {
			t.Skip("v0.1.0-rc.1, whose columns had no such default on MySQL, did not support PostgreSQL")
		}
		client := db.NewClient(openEmpty(t))
		script := must[[]byte](t)(os.ReadFile(filepath.Join("testdata", "schema", "v0.1.0-rc.1", databaseName(t, openEmpty(t))+".sql")))
		if err := runScript(ctx, client, string(script)); err != nil {
			t.Fatal(err)
		}
		if err := client.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		mustNotMigrate(t, client)
		insert(t, client)
	})
}

// TestTextDefaults: MySQL has the default of a long column as an expression, which it
// reports in a form of its own. A repeated migration must not find a change.
func TestTextDefaults(t *testing.T) {
	ctx := t.Context()
	for i, value := range []string{"", "plain", "a (b)?", "长 é"} {
		t.Run(fmt.Sprint("value ", i), func(t *testing.T) {
			drv := openEmpty(t)
			id := &schema.Column{Name: "id", Type: field.TypeInt64, Increment: true}
			table := &schema.Table{Name: "texts", PrimaryKey: []*schema.Column{id}, Columns: []*schema.Column{
				id, {Name: "body", Type: field.TypeString, Size: 1 << 20, Default: value},
			}}
			if err := runtime.Migrate(ctx, drv, []*schema.Table{table}); err != nil {
				t.Fatal(err)
			}
			var stmts []string
			if err := runtime.Migrate(ctx, drv, []*schema.Table{table}, recordStatements(&stmts)); err != nil || len(stmts) > 0 {
				t.Errorf("a repeated migration: %v, %v", stmts, err)
			}
			var got string
			if _, err := drv.DB().ExecContext(ctx, "INSERT INTO texts (id) VALUES (1)"); err != nil {
				t.Fatal(err)
			}
			if err := drv.DB().QueryRowContext(ctx, "SELECT body FROM texts").Scan(&got); err != nil || got != value {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}
