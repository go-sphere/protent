package runtime

import (
	"context"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Update builds an UPDATE of every row that matches. Generated code embeds it
// and adds the setters. It is not safe for concurrent use.
type Update[M any, P ~func(*sql.Selector), K Key] struct {
	drv       dialect.Driver
	table     *Table[M, K]
	mu        *Mutation[M]
	preds     []P
	modifiers []func(*sql.UpdateBuilder)
}

// NewUpdate starts an UPDATE. The setters write to the mutation.
func NewUpdate[M any, P ~func(*sql.Selector), K Key](drv dialect.Driver, table *Table[M, K]) (*Update[M, P, K], *Mutation[M]) {
	mu := newMutation(&table.columns, false)
	return &Update[M, P, K]{drv: drv, table: table, mu: mu}, mu
}

func (u *Update[M, P, K]) filter(preds []P) { u.preds = append(u.preds, preds...) }

func (u *Update[M, P, K]) modify(modifiers []func(*sql.UpdateBuilder)) {
	u.modifiers = append(u.modifiers, modifiers...)
}

// Filter adds predicates to an Update or an UpdateOne.
func Filter[P ~func(*sql.Selector)](b interface{ filter(preds []P) }, preds ...P) { b.filter(preds) }

// Modify adds functions that change the statement of an Update or an UpdateOne.
// Conditions belong in Where: MySQL reports no rows both for a condition that did
// not hold and for values that were already there, and an UpdateOne tells the two
// apart with its predicates.
func Modify(b interface {
	modify(modifiers []func(*sql.UpdateBuilder))
}, modifiers ...func(*sql.UpdateBuilder)) {
	b.modify(modifiers)
}

// Save runs the statement and returns the number of affected rows. MySQL and
// MariaDB count only the rows whose values changed, unless the DSN has
// clientFoundRows=true. Without a predicate all rows are updated.
func (u *Update[M, P, K]) Save(ctx context.Context) (int, error) {
	changes, err := u.mu.changes(time.Now())
	if err != nil {
		return 0, err
	}
	n, _, err := u.run(ctx, u.drv, selector(ctx, u.drv, &u.table.columns, nil, u.preds), changes)
	return n, err
}

// Exec is Save without the count.
func (u *Update[M, P, K]) Exec(ctx context.Context) error {
	_, err := u.Save(ctx)
	return err
}

// run applies the changes to the rows that match selects. It reports whether
// there was anything to run.
func (u *Update[M, P, K]) run(ctx context.Context, conn dialect.ExecQuerier, match *sql.Selector, changes []change) (affected int, ran bool, err error) {
	table := u.table.table
	if err := u.table.checkMatch("update", match); err != nil {
		return 0, false, err
	}
	b := sql.Dialect(u.drv.Dialect()).Update(table).FromSelect(match)
	for _, c := range changes {
		if c.add {
			b.Add(c.column, c.value)
		} else {
			b.Set(c.column, c.value)
		}
	}
	for _, m := range u.modifiers {
		m(b)
	}
	if b.Empty() {
		return 0, false, wrapError("update", table, b.Err())
	}
	query, args := b.Query()
	if err := b.Err(); err != nil {
		return 0, false, wrapError("update", table, err)
	}
	affected, err = execAffected(ctx, conn, "update", table, query, args)
	return affected, true, err
}

// UpdateOne builds an UPDATE of the row with a given primary key. Generated
// code embeds it and adds the setters. It is not safe for concurrent use.
type UpdateOne[M any, P ~func(*sql.Selector), K Key] struct {
	update *Update[M, P, K]
	id     K
}

// NewUpdateOne starts an UPDATE of one row.
func NewUpdateOne[M any, P ~func(*sql.Selector), K Key](drv dialect.Driver, table *Table[M, K], id K) (*UpdateOne[M, P, K], *Mutation[M]) {
	u, mu := NewUpdate[M, P](drv, table)
	u.filter([]P{P(sql.FieldEQ(table.key().Name, id))})
	return &UpdateOne[M, P, K]{update: u, id: id}, mu
}

func (u *UpdateOne[M, P, K]) filter(preds []P) { u.update.filter(preds) }

func (u *UpdateOne[M, P, K]) modify(modifiers []func(*sql.UpdateBuilder)) {
	u.update.modify(modifiers)
}

// Save updates the row and returns it as it is afterwards. It fails with a
// *NotFoundError if the row does not exist or does not match the predicates.
func (u *UpdateOne[M, P, K]) Save(ctx context.Context) (m *M, err error) {
	changes, err := u.update.mu.changes(time.Now())
	if err != nil {
		return nil, err
	}
	table := u.update.table
	// The predicates are user code: run them before the transaction starts.
	match := selector(ctx, u.update.drv, &table.columns, table.quoted[:1], u.update.preds)
	if err := table.checkMatch("update", match); err != nil {
		return nil, err
	}
	err = inTx(ctx, u.update.drv, func(tx dialect.ExecQuerier) error {
		m, err = u.save(ctx, tx, match, changes)
		return err
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (u *UpdateOne[M, P, K]) save(ctx context.Context, tx dialect.ExecQuerier, match *sql.Selector, changes []change) (*M, error) {
	table := u.update.table
	affected, ran, err := u.update.run(ctx, tx, match, changes)
	if err != nil {
		return nil, err
	}
	name := u.update.drv.Dialect()
	if name != dialect.MySQL && ran && affected == 0 {
		return nil, &protent.NotFoundError{Table: table.table}
	}
	// After an update, by primary key only: it may have changed what the
	// predicates test. MySQL also reports 0 for a row that already had the
	// values, so without one the predicates tell whether the row is there.
	s := match
	if affected > 0 {
		s = selector(ctx, u.update.drv, &table.columns, nil, []P{P(sql.FieldEQ(table.key().Name, u.id))})
	}
	s.Select(table.quoted...)
	if name != dialect.SQLite {
		// The latest version of the row, which the UPDATE saw, and not the one in
		// the snapshot of the transaction.
		s.ForUpdate()
	}
	query, args, err := render("query", table.table, s)
	if err != nil {
		return nil, err
	}
	ms, err := table.read(ctx, tx, query, args)
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return nil, &protent.NotFoundError{Table: table.table}
	}
	return ms[0], nil
}

// Exec is Save without the message.
func (u *UpdateOne[M, P, K]) Exec(ctx context.Context) error {
	n, err := u.update.Save(ctx)
	if err != nil || n > 0 {
		return err
	}
	// Either there is no such row, or MySQL found the values unchanged. The check
	// needs the transaction of Save, and nothing was changed so far.
	_, err = u.Save(ctx)
	return err
}
