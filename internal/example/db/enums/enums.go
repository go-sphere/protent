// Hand-written model of the code protoc-gen-sphere-orm will generate.

// Package enums maps the enums stored as strings.
package enums

import (
	"github.com/go-sphere/orm"
	"github.com/go-sphere/orm/internal/example/dbpb"
)

// Status maps dbpb.Status.
var Status = orm.NewEnum("dbpb.Status", map[dbpb.Status]string{
	dbpb.Status_STATUS_PAID:   "paid",
	dbpb.Status_STATUS_CLOSED: "closed",
})
