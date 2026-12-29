// Package compatconsumer is a compile-time check that primary public contracts
// across protent, protent/atlas, and public ent/dialect packages continue to
// type-check. It imports no database drivers or entgo.io/ent.
package compatconsumer

import (
	"context"
	stdsql "database/sql"
	"io"
	"iter"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/atlas"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/ent/dialect/sql/schema"
	"github.com/go-sphere/protent/ent/dialect/sql/sqljson"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

type driverClient interface {
	Driver() dialect.Driver
}

type txClient interface {
	WithTx(ctx context.Context, fn func(ctx context.Context, tx txClient) error, opts ...protent.TxOption) error
}

// Compile-time checks for exported signatures, constants, and error helpers.
var (
	_ error = protent.ErrTxStarted
	_ error = (*protent.NotFoundError)(nil)
	_ error = (*protent.NotSingularError)(nil)
	_ error = (*protent.ConstraintError)(nil)
	_ error = (*protent.ValidationError)(nil)

	_ protent.ConstraintKind = protent.ConstraintUnknown
	_ protent.ConstraintKind = protent.ConstraintUnique
	_ protent.ConstraintKind = protent.ConstraintForeignKey
	_ protent.ConstraintKind = protent.ConstraintCheck

	_ protent.ChangeRisk = protent.RiskSafe
	_ protent.ChangeRisk = protent.RiskDataCheck
	_ protent.ChangeRisk = protent.RiskTableRebuild
	_ protent.ChangeRisk = protent.RiskDestructive

	_ protent.TxPhase = protent.TxBegin
	_ protent.TxPhase = protent.TxCommit
	_ protent.TxPhase = protent.TxRollback

	_ = protent.IsNotFound
	_ = protent.IsNotSingular
	_ = protent.IsConstraintError
	_ = protent.IsUniqueError
	_ = protent.IsForeignKeyError
	_ = protent.IsCheckError
	_ = protent.IsValidationError

	_ = protent.Only
	_ = protent.Except
	_ = protent.SkipZero

	_ = protent.Isolation
	_ = protent.ReadOnly
	_ = protent.Retry

	_ = protent.DropColumns
	_ = protent.DropIndexes
	_ = protent.WithoutForeignKeys
	_ = protent.SchemaName

	_ = protent.WrapDriver
	_ = protent.ObserveTx
	_ = protent.OpInfoFromContext

	_ = protent.Asc
	_ = protent.Desc
	_ = protent.Count
	_ = protent.Sum
	_ = protent.Max
	_ = protent.Min
	_ = protent.Mean
	_ = protent.As
	_ = protent.Time
	_ = protent.Times
	_ = protent.RedactDeep[*protentpb.Column]

	_ = protent.QueryAs[protentpb.Column, *protentpb.Column]
	_ = protent.QueryAsSeq[protentpb.Column, *protentpb.Column]
	_ = protent.RawAs[protentpb.Column, *protentpb.Column]
	_ = protent.RawAsSeq[protentpb.Column, *protentpb.Column]

	_ = protent.ProtoEnum
	_ = protent.JSONHasKey
	_ = protent.JSONIsNull
	_ = protent.JSONIsNotNull
	_ = protent.JSONEQ
	_ = protent.JSONNEQ
	_ = protent.JSONGT
	_ = protent.JSONGTE
	_ = protent.JSONLT
	_ = protent.JSONLTE
	_ = protent.JSONIn[string]
	_ = protent.JSONNotIn[int64]
	_ = protent.JSONContains
	_ = protent.JSONStringContains
	_ = protent.JSONStringHasPrefix
	_ = protent.JSONStringHasSuffix
	_ = protent.JSONLenEQ
	_ = protent.JSONLenNEQ
	_ = protent.JSONLenGT
	_ = protent.JSONLenGTE
	_ = protent.JSONLenLT
	_ = protent.JSONLenLTE

	_ = atlas.StateReader
	_ = atlas.WriteSQL
	_ = atlas.WriteVersionedDiff

	_ = sqljson.ValueEQ
)

// Exercise keeps primary fluent options and generic calls instantiated.
func Exercise(ctx context.Context, drv dialect.Driver, dc driverClient, tc txClient, m *protentpb.Column, tables []*schema.Table) {
	_ = proto.Message(m)
	_ = protent.RedactDeep(m)
	_ = protent.Time(time.Now())
	_ = protent.Times(time.Now())

	wrapped := protent.ObserveTx(protent.WrapDriver(drv, func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		_, _ = protent.OpInfoFromContext(ctx)
		return next(ctx)
	}), func(_ context.Context, ev protent.TxEvent) {
		_ = ev.Phase.String()
	})
	_ = wrapped

	_, _ = protent.InTx(ctx, tc, func(_ context.Context, _ txClient) (int, error) {
		return 0, nil
	}, protent.Isolation(stdsql.LevelReadCommitted), protent.ReadOnly(), protent.Retry(1))

	_ = []protent.SetOption{
		protent.Only("name"),
		protent.Except("size"),
		protent.SkipZero("name"),
	}
	_ = []protent.MigrateOption{
		protent.DropColumns(),
		protent.DropIndexes(),
		protent.WithoutForeignKeys(),
		protent.SchemaName("public"),
	}

	var plan protent.MigrationPlan
	var change protent.MigrationChange
	_ = plan.MaxRisk.String()
	_ = change.Kind

	sel := sql.Dialect(dialect.Postgres).Select("*").From(sql.Table("items"))
	protent.Asc("name")(sel)
	protent.Desc("name")(sel)
	_ = protent.As(protent.Count(), "cnt")(sel)
	_ = protent.Sum("size")(sel)
	_ = protent.Max("size")(sel)
	_ = protent.Min("size")(sel)
	_ = protent.Mean("size")(sel)

	protent.JSONHasKey("meta", "k", 0)(sel)
	protent.JSONIsNull("meta", "k")(sel)
	protent.JSONIsNotNull("meta", "k")(sel)
	protent.JSONEQ("meta", "v", "k")(sel)
	protent.JSONNEQ("meta", "v", "k")(sel)
	protent.JSONGT("meta", int64(1), "k")(sel)
	protent.JSONGTE("meta", int64(1), "k")(sel)
	protent.JSONLT("meta", int64(1), "k")(sel)
	protent.JSONLTE("meta", int64(1), "k")(sel)
	protent.JSONIn("meta", []string{"a", "b"}, "k")(sel)
	protent.JSONNotIn("meta", []string{"a", "b"}, "k")(sel)
	protent.JSONContains("meta", "go", "tags")(sel)
	protent.JSONStringContains("meta", "go", "bio")(sel)
	protent.JSONStringHasPrefix("meta", "go", "bio")(sel)
	protent.JSONStringHasSuffix("meta", "go", "bio")(sel)
	protent.JSONLenEQ("meta", 1, "tags")(sel)
	protent.JSONLenNEQ("meta", 1, "tags")(sel)
	protent.JSONLenGT("meta", 1, "tags")(sel)
	protent.JSONLenGTE("meta", 1, "tags")(sel)
	protent.JSONLenLT("meta", 1, "tags")(sel)
	protent.JSONLenLTE("meta", 1, "tags")(sel)

	_, _ = protent.QueryAs[protentpb.Column](ctx, dc, sel)
	var seq1, seq2 iter.Seq2[*protentpb.Column, error]
	seq1 = protent.QueryAsSeq[protentpb.Column](ctx, dc, sel)
	_, _ = protent.RawAs[protentpb.Column](ctx, dc, "SELECT 1")
	seq2 = protent.RawAsSeq[protentpb.Column](ctx, dc, "SELECT 1")
	_, _ = seq1, seq2

	_, _ = atlas.StateReader(dialect.MySQL, tables, protent.WithoutForeignKeys())
	_ = atlas.WriteSQL(ctx, dialect.SQLite, io.Discard, tables, protent.SchemaName("main"))
	_ = atlas.WriteVersionedDiff(ctx, drv, nil, "init", tables, protent.DropColumns())
}
