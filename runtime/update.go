package runtime

import (
	"context"
	stdsql "database/sql"
	"errors"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Update builds an UPDATE of every row that matches. Generated code embeds it
// and adds the setters. It is not safe for concurrent use.
type Update[M any, P ~func(*sql.Selector), K Key] struct {
	drv   dialect.Driver
	table *Table[M, K]
	mu    *Mutation[M]
	preds []P
}

// NewUpdate starts an UPDATE.
func NewUpdate[M any, P ~func(*sql.Selector), K Key](drv dialect.Driver, table *Table[M, K]) *Update[M, P, K] {
	return &Update[M, P, K]{drv: drv, table: table, mu: newMutation(&table.columns, false)}
}

// Mutation returns the changes collected so far.
func (u *Update[M, P, K]) Mutation() *Mutation[M] { return u.mu }

// Filter limits the rows. Generated code calls it for Where.
func (u *Update[M, P, K]) Filter(preds ...P) { u.preds = append(u.preds, preds...) }

// Save runs the statement and returns the number of affected rows. MySQL and
// MariaDB count only the rows whose values changed, unless the DSN has
// clientFoundRows=true. Without a predicate all rows are updated.
func (u *Update[M, P, K]) Save(ctx context.Context) (int, error) {
	changes, err := u.mu.changes(time.Now())
	if err != nil || len(changes) == 0 {
		return 0, err
	}
	s := selector(ctx, u.drv, u.table.table, nil, u.preds)
	return u.table.update(ctx, u.drv, u.drv.Dialect(), s, changes)
}

// Exec is Save without the count.
func (u *Update[M, P, K]) Exec(ctx context.Context) error {
	_, err := u.Save(ctx)
	return err
}

// UpdateOne builds an UPDATE of the row with a given primary key. Generated
// code embeds it and adds the setters. It is not safe for concurrent use.
type UpdateOne[M any, P ~func(*sql.Selector), K Key] struct {
	*Update[M, P, K]
	id K
}

// NewUpdateOne starts an UPDATE of one row.
func NewUpdateOne[M any, P ~func(*sql.Selector), K Key](drv dialect.Driver, table *Table[M, K], id K) *UpdateOne[M, P, K] {
	u := NewUpdate[M, P](drv, table)
	u.Filter(P(sql.FieldEQ(table.key().Name, id)))
	return &UpdateOne[M, P, K]{Update: u, id: id}
}

// Save updates the row and returns it as it is afterwards. It fails with a
// *NotFoundError if the row does not exist or does not match the predicates.
func (u *UpdateOne[M, P, K]) Save(ctx context.Context) (*M, error) {
	changes, err := u.mu.changes(time.Now())
	if err != nil {
		return nil, err
	}
	table := u.table.table
	// The predicates are user code: run them before the transaction starts.
	match := selector(ctx, u.drv, table, []string{u.table.key().Name}, u.preds)
	if err := match.Err(); err != nil {
		return nil, wrapError("update", table, err)
	}
	tx, err := u.drv.Tx(ctx)
	if err != nil {
		return nil, wrapError("update", table, err)
	}
	m, err := u.save(ctx, tx, match, changes)
	if err != nil {
		// A transaction that ended by itself, with its context, is not another
		// error.
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, stdsql.ErrTxDone) {
			err = errors.Join(err, wrapError("roll back", table, rerr))
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, wrapError("update", table, err)
	}
	return m, nil
}

func (u *UpdateOne[M, P, K]) save(ctx context.Context, tx dialect.Tx, match *sql.Selector, changes []change) (*M, error) {
	affected := 0
	if len(changes) > 0 {
		var err error
		if affected, err = u.table.update(ctx, tx, u.drv.Dialect(), match, changes); err != nil {
			return nil, err
		}
	}
	if affected == 0 {
		// MySQL also reports 0 for a row that already had the values. Its check
		// must see the latest version of the row, as the UPDATE did, and not the
		// snapshot of the transaction: hence the locking read.
		if u.drv.Dialect() != dialect.SQLite {
			match.ForUpdate()
		}
		query, args := match.Query()
		found, err := u.table.read(ctx, tx, query, args)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, &protent.NotFoundError{Table: u.table.table}
		}
	}
	// By primary key only: the update may have changed what the predicates test.
	s := selector(ctx, u.drv, u.table.table, u.table.names(), []P{P(sql.FieldEQ(u.table.key().Name, u.id))})
	query, args := s.Query()
	ms, err := u.table.read(ctx, tx, query, args)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return nil, &protent.NotFoundError{Table: u.table.table}
	}
	return ms[0], nil
}

// Exec is Save without the message.
func (u *UpdateOne[M, P, K]) Exec(ctx context.Context) error {
	_, err := u.Save(ctx)
	return err
}

// update applies the changes to the rows the selector matches.
func (t *Table[M, K]) update(ctx context.Context, conn dialect.ExecQuerier, name string, match *sql.Selector, changes []change) (int, error) {
	if err := match.Err(); err != nil {
		return 0, wrapError("update", t.table, err)
	}
	b := sql.Dialect(name).Update(t.table).FromSelect(match)
	for _, c := range changes {
		if c.add {
			b.Add(c.column, c.value)
		} else {
			b.Set(c.column, c.value)
		}
	}
	query, args := b.Query()
	if err := b.Err(); err != nil {
		return 0, wrapError("update", t.table, err)
	}
	return execAffected(ctx, conn, "update", t.table, query, args)
}
