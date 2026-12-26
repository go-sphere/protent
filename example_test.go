package protent_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// A request names the column to sort by. In a query of the generated client, a name
// that the table does not have is an error too.
func ExampleDesc() {
	for _, column := range []string{"created_at", "id; DROP TABLE users"} {
		s := sql.Dialect(dialect.MySQL).Select("id").From(sql.Table("users"))
		protent.Desc(column)(s)
		query, _ := s.Query()
		if err := s.Err(); err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println(query)
	}
	// Output:
	// SELECT `id` FROM `users` ORDER BY `users`.`created_at` DESC
	// protent: "id; DROP TABLE users" is not a column name
}

// The result of an aggregate needs a name when a query sorts by it or QueryAs reads
// it. The functions also fit into Aggregate of the generated client.
func ExampleAs() {
	s := sql.Dialect(dialect.MySQL).Select().From(sql.Table("orders"))
	total := protent.As(protent.Sum("amount"), "total")
	s.Select("user_id", total(s)).GroupBy("user_id").OrderBy(sql.Desc("total"))
	query, _ := s.Query()
	fmt.Println(query)
	// Output:
	// SELECT `user_id`, SUM(`orders`.`amount`) AS `total` FROM `orders` GROUP BY `user_id` ORDER BY `total` DESC
}

// ExampleTime shows why a hand-written condition on a Timestamp column needs Time:
// the database has microseconds, in UTC.
func ExampleTime() {
	t := time.Date(2026, 1, 2, 9, 0, 0, 123456789, time.FixedZone("", 8*60*60))
	fmt.Println(protent.Time(t).Format(time.RFC3339Nano))
	// Output:
	// 2026-01-02T01:00:00.123456Z
}

// ExampleWrapDriver logs slow statements. It leaves out the arguments, which can hold
// secrets.
func ExampleWrapDriver() {
	pool, err := stdsql.Open("mysql", "user:password@tcp(127.0.0.1:3306)/app?parseTime=true")
	if err != nil {
		slog.Error("open the database", "error", err)
		return
	}
	drv := protent.WrapDriver(sql.OpenDB(dialect.MySQL, pool), func(ctx context.Context, query string, _ []any, next func(context.Context) error) error {
		start := time.Now()
		err := next(ctx)
		if d := time.Since(start); d > 200*time.Millisecond {
			slog.WarnContext(ctx, "slow statement", "query", query, "duration", d)
		}
		return err
	})
	_ = drv // client := db.NewClient(drv)
}

// ExampleQueryAs reads a statement written by hand into messages that are not a table.
// The names of the columns are those of the fields.
func ExampleQueryAs() {
	ctx := context.Background()
	var client interface{ Driver() dialect.Driver } // the generated client

	days, err := protent.QueryAs[durationpb.Duration](ctx, client, sql.Expr(
		"SELECT SUM(duration) AS seconds FROM calls WHERE user_id = ? GROUP BY day", 7))
	if err != nil {
		slog.Error("read the report", "error", err)
		return
	}
	for _, day := range days {
		fmt.Println(day.Seconds)
	}
}

// Errors of the generated client are translated where the service ends.
func ExampleIsNotFound() {
	status := func(err error) int {
		switch {
		case err == nil:
			return 200
		case protent.IsNotFound(err):
			return 404
		case protent.IsConstraintError(err):
			return 409
		}
		return 500
	}
	err := fmt.Errorf("load the profile: %w", &protent.NotFoundError{Table: "profiles"})
	fmt.Println(status(err), err)
	fmt.Println(status(errors.New("connection refused")))
	// Output:
	// 404 load the profile: protent: profiles: row not found
	// 500
}
