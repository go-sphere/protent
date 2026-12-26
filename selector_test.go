package protent_test

import (
	"testing"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

func TestSortByName(t *testing.T) {
	for name, tt := range map[string]struct {
		dialect string
		order   func(*sql.Selector)
		want    string // empty for an error
	}{
		"asc":             {dialect.MySQL, protent.Asc("name", "id"), "SELECT * FROM `users` ORDER BY `users`.`name` ASC, `users`.`id` ASC"},
		"desc":            {dialect.MySQL, protent.Desc("name", "id"), "SELECT * FROM `users` ORDER BY `users`.`name` DESC, `users`.`id` DESC"},
		"PostgreSQL":      {dialect.Postgres, protent.Desc("name"), `SELECT * FROM "users" ORDER BY "users"."name" DESC`},
		"nothing":         {dialect.MySQL, protent.Asc(), "SELECT * FROM `users`"},
		"an expression":   {dialect.MySQL, protent.Asc("name", "SLEEP(1)"), ""},
		"an empty name":   {dialect.MySQL, protent.Desc(""), ""},
		"a quoted column": {dialect.MySQL, protent.Desc("`name`"), ""},
	} {
		s := sql.Dialect(tt.dialect).Select().From(sql.Dialect(tt.dialect).Table("users"))
		tt.order(s)
		query, _ := s.Query()
		if err := s.Err(); (err != nil) != (tt.want == "") || err == nil && query != tt.want {
			t.Errorf("%s: %s, %v", name, query, err)
		}
	}
}

func TestAggregateFuncs(t *testing.T) {
	for want, fn := range map[string]protent.AggregateFunc{
		"COUNT(*)":                         protent.Count(),
		"SUM(`orders`.`total`)":            protent.Sum("total"),
		"MAX(`orders`.`total`)":            protent.Max("total"),
		"MIN(`orders`.`total`)":            protent.Min("total"),
		"AVG(`orders`.`total`)":            protent.Mean("total"),
		"SUM(`orders`.`total`) AS `spent`": protent.As(protent.Sum("total"), "spent"),
	} {
		s := sql.Dialect(dialect.MySQL).Select().From(sql.Table("orders"))
		if got := fn(s); got != want || s.Err() != nil {
			t.Errorf("got %s, want %s: %v", got, want, s.Err())
		}
	}
	s := sql.Dialect(dialect.MySQL).Select().From(sql.Table("orders"))
	if protent.Sum("total) FROM users --")(s); s.Err() == nil {
		t.Error("Sum accepts text that is not a name")
	}
}

func TestTime(t *testing.T) {
	in := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("", 3600))
	want := time.Date(2026, 1, 2, 2, 4, 5, 123456000, time.UTC)
	if got := protent.Time(in); got != want {
		t.Errorf("Time = %v, want %v", got, want)
	}
	if got := protent.Times(in, want); len(got) != 2 || got[0] != want || got[1] != want {
		t.Errorf("Times = %v", got)
	}
	if got := protent.Times(); got == nil || len(got) != 0 {
		t.Errorf("Times() = %#v", got)
	}
}
