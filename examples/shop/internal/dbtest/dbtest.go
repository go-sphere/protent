// Package dbtest gives each test a database of its own.
package dbtest

import (
	stdsql "database/sql"
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/service"
)

var databases atomic.Int64

// Open returns a client on an empty database: SQLite, or the server in
// PROTENT_TEST_MYSQL, such as "root:protent@tcp(127.0.0.1:3306)/", or in
// PROTENT_TEST_POSTGRES, such as "postgres://postgres:protent@127.0.0.1:5432/".
func Open(t testing.TB, interceptors ...protent.Interceptor) *db.Client {
	t.Helper()
	driver, dsn := "sqlite", "file:"+t.TempDir()+"/shop.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
	server, serverDriver, options := os.Getenv("PROTENT_TEST_MYSQL"), "mysql", "?parseTime=true"
	if server == "" {
		server, serverDriver, options = os.Getenv("PROTENT_TEST_POSTGRES"), "pgx", ""
	}
	if server != "" {
		pool, err := stdsql.Open(serverDriver, server)
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("protent_shop_%d_%d", os.Getpid(), databases.Add(1))
		if _, err := pool.Exec("CREATE DATABASE " + name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := pool.Exec("DROP DATABASE " + name); err != nil {
				t.Error(err)
			}
			_ = pool.Close()
		})
		driver, dsn = serverDriver, server+name+options
	}
	client, err := service.Open(t.Context(), driver, dsn, interceptors...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}
