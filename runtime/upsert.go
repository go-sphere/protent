package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Upsert builds an INSERT of one or several rows that updates the existing row
// on a conflict. Generated code embeds it and adds the setters of the updated
// values.
//
// MySQL and MariaDB ignore the conflict columns: a conflict on any unique key,
// the primary key included, updates the row it hits.
type Upsert[M any, K Key] struct {
	bulk      *CreateBulk[M, K]
	mu        *Mutation[M]
	conflict  []string
	newValues bool
	ignore    bool
}

// NewUpsert turns an INSERT into an upsert on the given unique columns.
func NewUpsert[M any, K Key](create *Create[M, K], columns ...string) (*Upsert[M, K], *Mutation[M]) {
	return NewBulkUpsert(NewCreateBulk(create.drv, create.table, []*Create[M, K]{create}), columns...)
}

// NewBulkUpsert turns an INSERT of several rows into an upsert on the given
// unique columns.
func NewBulkUpsert[M any, K Key](bulk *CreateBulk[M, K], columns ...string) (*Upsert[M, K], *Mutation[M]) {
	mu := newMutation(&bulk.table.columns, false)
	return &Upsert[M, K]{bulk: bulk, mu: mu, conflict: columns}, mu
}

// UpdateNewValues makes an existing row take the values that were set on the
// create builder of the row, the current time in AUTO_TIME_UPDATE columns, and the
// result of update_func.
// Columns that were not set keep their value. So do the primary key, immutable
// columns and those with AUTO_TIME_CREATE, even if they were set.
func UpdateNewValues[M any, K Key](u *Upsert[M, K]) { u.newValues = true }

// Ignore leaves an existing row alone.
func Ignore[M any, K Key](u *Upsert[M, K]) { u.ignore = true }

// Exec inserts or updates the rows in the order of the builders, and changes
// nothing if one of them fails. Rows for which different columns were set need
// a statement of their own: the fewer such changes from one row to the next, the
// faster it is. The limit for the parameters of a statement is that of
// CreateBulk.Save. The setter that takes a whole message, such as SetAdmin, sets
// only the columns that are not zero.
//
// It does not return the rows, because the databases disagree on what they
// report for a row that already exists.
func (u *Upsert[M, K]) Exec(ctx context.Context) error {
	if u.bulk.err != nil {
		return u.bulk.err
	}
	table := u.bulk.table
	if err := table.known(u.conflict...); err != nil {
		return err
	}
	explicit := len(u.mu.set)+len(u.mu.adds) > 0
	switch {
	case len(u.conflict) == 0:
		return &protent.ValidationError{Table: table.table, Err: errors.New("an upsert needs the unique columns of the conflict")}
	case !u.ignore && !u.newValues && !explicit && u.mu.err == nil:
		return &protent.ValidationError{Table: table.table, Err: errors.New("choose what an upsert does with an existing row")}
	case u.ignore && (u.newValues || explicit):
		return &protent.ValidationError{Table: table.table, Err: errors.New("an upsert cannot both ignore and update an existing row")}
	}
	now := time.Now()
	rows, err := u.bulk.rows(now)
	if err != nil {
		return err
	}
	changes, err := u.mu.changes(now)
	if err != nil {
		return err
	}
	batches := u.batches(rows, changes)
	run := func(conn dialect.ExecQuerier) error {
		for _, b := range batches {
			if err := table.upsert(ctx, conn, u.bulk.drv.Dialect(), b.rows, u.resolve(b.excluded, changes)); err != nil {
				return err
			}
		}
		return nil
	}
	if len(batches) <= 1 {
		return run(u.bulk.drv)
	}
	return inTx(ctx, u.bulk.drv, run)
}

// batch holds consecutive rows that one statement can write.
type batch[M any] struct {
	rows      []row[M]
	generated bool     // the database generates the primary keys
	excluded  []string // the columns that take their value from the new row
}

func (u *Upsert[M, K]) batches(rows []row[M], changes []change) []batch[M] {
	var out []batch[M]
	seen := make(map[string]bool) // the rows of the last batch
	for i, r := range rows {
		b := batch[M]{rows: rows[i : i+1], generated: u.bulk.table.generated(r.msg), excluded: u.excluded(u.bulk.creates[i], changes)}
		repeated := false
		if u.bulk.drv.Dialect() == dialect.Postgres {
			// It refuses to update the same row twice in one statement.
			key := u.conflictOf(r)
			if repeated = seen[key]; repeated {
				clear(seen)
			}
			seen[key] = true
		}
		chunkLimit := u.bulk.chunkSize(b.generated, len(changes))
		if n := len(out) - 1; n >= 0 && !repeated && len(out[n].rows) < chunkLimit && out[n].generated == b.generated && slices.Equal(out[n].excluded, b.excluded) {
			out[n].rows = rows[i-len(out[n].rows) : i+1]
			continue
		}
		out = append(out, b)
	}
	return out
}

// conflictOf returns the same text for rows with the same values in the conflict columns.
func (u *Upsert[M, K]) conflictOf(r row[M]) string {
	var values []any
	for i, c := range u.bulk.table.list {
		if slices.Contains(u.conflict, c.Name) {
			values = append(values, r.values[i])
		}
	}
	return fmt.Sprintf("%#v", values)
}

// resolve returns the conflict options of a statement.
func (u *Upsert[M, K]) resolve(excluded []string, changes []change) []sql.ConflictOption {
	opts := []sql.ConflictOption{sql.ConflictColumns(u.conflict...)}
	if u.ignore {
		return append(opts, sql.DoNothing())
	}
	return append(opts, sql.ResolveWith(func(s *sql.UpdateSet) {
		for _, name := range excluded {
			s.SetExcluded(name)
		}
		for _, c := range changes {
			switch {
			case slices.Contains(excluded, c.column):
			case c.add:
				s.Add(c.column, c.value)
			default:
				s.Set(c.column, c.value)
			}
		}
	}))
}

// excluded returns the columns of an existing row that take their value from
// the new row.
func (u *Upsert[M, K]) excluded(create *Create[M, K], changes []change) []string {
	if !u.newValues {
		return nil
	}
	var names []string
	for _, c := range u.bulk.table.list[1:] {
		_, added := u.mu.adds[c.Name]
		if !create.mu.set[c.Name] || u.mu.set[c.Name] || added || c.Immutable || c.AutoTime && c.OnUpdate == nil {
			continue
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 && len(changes) == 0 {
		// Nothing may change, but the clause must not be empty.
		names = append(names, u.conflict...)
	}
	return names
}
