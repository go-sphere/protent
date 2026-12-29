package integration_test

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"ariga.io/atlas/sql/migrate"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/internal/integration/db"
	"github.com/go-sphere/protent/runtime"
)

// The variables select the database of the suite: a MySQL or MariaDB server, such as
// "root:protent@tcp(127.0.0.1:3306)/", a PostgreSQL server, such as
// "postgres://postgres:protent@127.0.0.1:5432/", or SQLite when both are empty.
var (
	mysqlServer    = os.Getenv("PROTENT_TEST_MYSQL")
	postgresServer = os.Getenv("PROTENT_TEST_POSTGRES")
)

// database is the dialect that the variables select.
var database = func() string {
	switch {
	case mysqlServer != "":
		return dialect.MySQL
	case postgresServer != "":
		return dialect.Postgres
	}
	return dialect.SQLite
}()

var onSQLite, onMySQL, onPostgres = database == dialect.SQLite, database == dialect.MySQL, database == dialect.Postgres

var databases atomic.Int64

// openEmpty returns a driver on a new, empty database.
func openEmpty(t testing.TB) *sql.Driver {
	t.Helper()
	if onSQLite {
		pool, err := stdsql.Open("sqlite", "file:"+t.TempDir()+"/protent.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		return sql.OpenDB(dialect.SQLite, pool)
	}
	driver, address, options := "mysql", mysqlServer, "?parseTime=true"
	if onPostgres {
		driver, address, options = "pgx", postgresServer, ""
	}
	server, err := stdsql.Open(driver, address)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("protent_test_%d_%d", os.Getpid(), databases.Add(1))
	if _, err := server.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	pool, err := stdsql.Open(driver, address+name+options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pool.Close()
		if _, err := server.Exec("DROP DATABASE " + name); err != nil {
			t.Error(err)
		}
		_ = server.Close()
	})
	return sql.OpenDB(database, pool)
}

// rebind writes a statement of MySQL as PostgreSQL has it: with numbered placeholders,
// and other quotes around names.
func rebind(query string) string {
	if !onPostgres {
		return query
	}
	parts := strings.Split(strings.ReplaceAll(query, "`", `"`), "?")
	for i := range parts[:len(parts)-1] {
		parts[i] += fmt.Sprintf("$%d", i+1)
	}
	return strings.Join(parts, "")
}

// open returns a client on a new database with all tables.
func open(t testing.TB) *db.Client {
	t.Helper()
	client := db.NewClient(openEmpty(t))
	if err := client.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return client
}

// recordStatements collects the statements a migration runs.
func recordStatements(stmts *[]string) protent.MigrateOption {
	return runtime.WithSchemaOptions(schema.WithApplyHook(func(next schema.Applier) schema.Applier {
		return schema.ApplyFunc(func(ctx context.Context, conn dialect.ExecQuerier, plan *migrate.Plan) error {
			for _, c := range plan.Changes {
				*stmts = append(*stmts, c.Cmd)
			}
			return next.Apply(ctx, conn, plan)
		})
	}))
}

// mustNotMigrate fails if migrating again changes anything.
func mustNotMigrate(t testing.TB, client *db.Client) {
	t.Helper()
	var stmts []string
	if err := client.Migrate(t.Context(), recordStatements(&stmts)); err != nil {
		t.Fatal(err)
	}
	if len(stmts) != 0 {
		t.Errorf("a repeated migration is not empty:\n%s", strings.Join(stmts, "\n"))
	}
}

func must[T any](t testing.TB) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}
