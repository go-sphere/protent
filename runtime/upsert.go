package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
)

// Upsert builds an INSERT that updates the existing row on a conflict.
// Generated code embeds it and adds the setters of the updated values.
//
// MySQL and MariaDB ignore the conflict columns: a conflict on any unique key,
// the primary key included, updates the row it hits.
type Upsert[M any, K Key] struct {
	create    *Create[M, K]
	mu        *Mutation[M]
	conflict  []string
	newValues bool
	ignore    bool
}

// NewUpsert turns an INSERT into an upsert on the given unique columns.
func NewUpsert[M any, K Key](create *Create[M, K], columns ...string) *Upsert[M, K] {
	return &Upsert[M, K]{create: create, mu: newMutation(&create.table.columns, false), conflict: columns}
}

// Mutation returns the changes applied to an existing row.
func (u *Upsert[M, K]) Mutation() *Mutation[M] { return u.mu }

// UseNewValues makes an existing row take the values that were set on the
// create builder. Columns that were not set, the primary key and immutable
// columns keep their value. Generated code calls it for UpdateNewValues.
func (u *Upsert[M, K]) UseNewValues() { u.newValues = true }

// KeepExisting leaves an existing row alone. Generated code calls it for Ignore.
func (u *Upsert[M, K]) KeepExisting() { u.ignore = true }

// Exec runs the statement. It does not return the row, because the databases
// disagree on what they report for a row that already exists.
func (u *Upsert[M, K]) Exec(ctx context.Context) error {
	table := u.create.table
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
	r, err := u.create.row(now)
	if err != nil {
		return err
	}
	opts := []sql.ConflictOption{sql.ConflictColumns(u.conflict...)}
	if u.ignore {
		return table.upsert(ctx, u.create.drv, r, append(opts, sql.DoNothing()))
	}
	changes, err := u.mu.changes(now)
	if err != nil {
		return err
	}
	excluded := u.excluded(changes)
	opts = append(opts, sql.ResolveWith(func(s *sql.UpdateSet) {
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
	return table.upsert(ctx, u.create.drv, r, opts)
}

// excluded returns the columns that take their value from the new row.
func (u *Upsert[M, K]) excluded(changes []change) []string {
	if !u.newValues {
		return nil
	}
	var names []string
	for _, c := range u.create.table.list[1:] {
		_, added := u.mu.adds[c.Name]
		if !u.create.mu.set[c.Name] || u.mu.set[c.Name] || added || c.Immutable || c.AutoTime && c.OnUpdate == nil {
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
