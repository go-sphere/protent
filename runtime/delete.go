package runtime

import (
	"context"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Delete builds a DELETE of every row that matches. It is not safe for
// concurrent use.
type Delete[M any, P ~func(*sql.Selector), K Key] struct {
	drv   dialect.Driver
	table *Table[M, K]
	preds []P
}

// Where adds predicates. All of them must match.
func (d *Delete[M, P, K]) Where(preds ...P) *Delete[M, P, K] {
	d.preds = append(d.preds, preds...)
	return d
}

// Exec runs the statement and returns the number of deleted rows. Without a
// predicate all rows are deleted.
func (d *Delete[M, P, K]) Exec(ctx context.Context) (int, error) {
	s := selector(ctx, d.drv, d.table.table, nil, d.preds)
	if err := s.Err(); err != nil {
		return 0, wrapError("delete from", d.table.table, err)
	}
	query, args := sql.Dialect(d.drv.Dialect()).Delete(d.table.table).FromSelect(s).Query()
	return execAffected(ctx, d.drv, "delete from", d.table.table, query, args)
}

// DeleteOne builds a DELETE of the row with a given primary key.
type DeleteOne[M any, P ~func(*sql.Selector), K Key] struct {
	del *Delete[M, P, K]
}

// Where adds predicates the row must also match.
func (d *DeleteOne[M, P, K]) Where(preds ...P) *DeleteOne[M, P, K] {
	d.del.Where(preds...)
	return d
}

// Exec deletes the row. It fails with a *NotFoundError if no row matches.
func (d *DeleteOne[M, P, K]) Exec(ctx context.Context) error {
	n, err := d.del.Exec(ctx)
	if err == nil && n == 0 {
		return &protent.NotFoundError{Table: d.del.table.table}
	}
	return err
}
