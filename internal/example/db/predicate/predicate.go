// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package predicate holds one predicate type per table.
package predicate

import "entgo.io/ent/dialect/sql"

// Admin is a condition on admins.
type Admin func(*sql.Selector)

// AdminSession is a condition on admin_sessions.
type AdminSession func(*sql.Selector)

// Setting is a condition on settings.
type Setting func(*sql.Selector)

// Sample is a condition on samples.
type Sample func(*sql.Selector)
