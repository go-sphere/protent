package runtime

import (
	"context"
	"errors"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Delete builds a DELETE of every row that matches. It is not safe for
// concurrent use.
type Delete[M any, P ~func(*sql.Selector), K Key] struct {
	drv       dialect.Driver
	table     *Table[M, K]
	preds     []P
	limit     *int
	batchSize *int
}

// Where adds predicates. All of them must match.
func (d *Delete[M, P, K]) Where(preds ...P) *Delete[M, P, K] {
	d.preds = append(d.preds, preds...)
	return d
}

// Limit caps the maximum number of rows deleted by Exec.
// A negative limit fails with a *protent.ValidationError; 0 deletes nothing.
func (d *Delete[M, P, K]) Limit(n int) *Delete[M, P, K] {
	d.limit = &n
	return d
}

// BatchSize deletes matching rows in chunks of at most n primary keys per
// DELETE statement, releasing row locks between batches when outside a transaction.
// Values <= 0 fail with a *protent.ValidationError.
func (d *Delete[M, P, K]) BatchSize(n int) *Delete[M, P, K] {
	d.batchSize = &n
	return d
}

// Exec runs the statement and returns the number of deleted rows. Without a
// predicate all rows are deleted.
func (d *Delete[M, P, K]) Exec(ctx context.Context) (int, error) {
	if d.limit != nil && *d.limit < 0 {
		return 0, &protent.ValidationError{Table: d.table.table, Err: errors.New("delete limit cannot be negative")}
	}
	if d.batchSize != nil && *d.batchSize <= 0 {
		return 0, &protent.ValidationError{Table: d.table.table, Err: errors.New("delete batch size must be positive")}
	}
	s := selector(ctx, d.drv, &d.table.columns, nil, d.preds)
	if err := d.table.checkMatch("delete from", s); err != nil {
		return 0, err
	}
	if d.limit == nil && d.batchSize == nil {
		query, args := sql.Dialect(d.drv.Dialect()).Delete(d.table.table).FromSelect(s).Query()
		return execAffected(ctx, d.drv, "delete from", d.table.table, query, args)
	}
	if d.limit != nil && *d.limit == 0 {
		return 0, nil
	}
	if d.batchSize != nil {
		batchSize := min(*d.batchSize, maxKeys)
		return d.deleteInBatches(ctx, d.drv, s, batchSize, d.limit)
	}
	if *d.limit <= maxKeys {
		return d.deleteInBatches(ctx, d.drv, s, *d.limit, d.limit)
	}
	var total int
	err := inTx(ctx, d.drv, func(conn dialect.ExecQuerier) error {
		var err error
		total, err = d.deleteInBatches(ctx, conn, s, maxKeys, d.limit)
		return err
	})
	return total, err
}

func (d *Delete[M, P, K]) deleteInBatches(ctx context.Context, conn dialect.ExecQuerier, base *sql.Selector, batchSize int, limit *int) (int, error) {
	pk := d.table.key().Name
	pkQuoted := d.table.quote(pk)
	var (
		total     int
		lastID    K
		hasLast   bool
		remaining int
		hasLimit  bool
	)
	if limit != nil {
		remaining = *limit
		hasLimit = true
	}
	for {
		n := batchSize
		if hasLimit {
			if remaining <= 0 {
				break
			}
			n = min(n, remaining)
		}
		sel := base.Clone().Select(pkQuoted...)
		if hasLast {
			sel.Where(sql.GT(sel.C(pk), lastID))
		}
		sel.OrderBy(sql.Asc(sel.C(pk))).Limit(n)
		query, args, err := render("query", d.table.table, sel)
		if err != nil {
			return total, err
		}
		ms, err := d.table.read(ctx, conn, query, args)
		if err != nil {
			return total, err
		}
		if len(ms) == 0 {
			break
		}
		ids := make([]K, len(ms))
		idArgs := make([]any, len(ms))
		for i, m := range ms {
			id := *d.table.id(m)
			ids[i] = id
			idArgs[i] = id
		}
		delSel := base.Clone()
		delSel.Where(sql.In(delSel.C(pk), idArgs...))
		delQuery, delArgs := sql.Dialect(d.drv.Dialect()).Delete(d.table.table).FromSelect(delSel).Query()
		affected, err := execAffected(ctx, conn, "delete from", d.table.table, delQuery, delArgs)
		if err != nil {
			return total, err
		}
		total += affected
		lastID = ids[len(ids)-1]
		hasLast = true
		if hasLimit {
			remaining -= affected
		}
		if len(ms) < n {
			break
		}
	}
	return total, nil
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
