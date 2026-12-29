package protent_test

import (
	"context"
	stdsql "database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/opctx"
	"github.com/go-sphere/protent/internal/tablectx"
	protentpb "github.com/go-sphere/protent/sphere/protent"
)

type stubQueryDriver struct {
	dialectName string
	queryFn     func(ctx context.Context, query string, args, v any) error
}

func (d *stubQueryDriver) Exec(context.Context, string, any, any) error {
	return errors.New("unexpected Exec")
}

func (d *stubQueryDriver) Query(ctx context.Context, query string, args, v any) error {
	return d.queryFn(ctx, query, args, v)
}

func (d *stubQueryDriver) Tx(context.Context) (dialect.Tx, error) {
	return nil, errors.New("unexpected Tx")
}

func (d *stubQueryDriver) Close() error    { return nil }
func (d *stubQueryDriver) Dialect() string { return d.dialectName }

type stubClient struct {
	drv dialect.Driver
}

func (c stubClient) Driver() dialect.Driver { return c.drv }

type stubScanner struct {
	cols      []string
	rows      [][]any
	idx       int
	closed    bool
	errCalled bool
	colsErr   error
	scanErrAt int // 1-based row index, 0 = none
	rowsErr   error
}

func (s *stubScanner) Close() error {
	s.closed = true
	return nil
}

func (s *stubScanner) ColumnTypes() ([]*stdsql.ColumnType, error) { return nil, nil }

func (s *stubScanner) Columns() ([]string, error) {
	if s.colsErr != nil {
		return nil, s.colsErr
	}
	return s.cols, nil
}

func (s *stubScanner) Err() error {
	s.errCalled = true
	return s.rowsErr
}

func (s *stubScanner) Next() bool {
	if s.idx >= len(s.rows) {
		return false
	}
	s.idx++
	return true
}

func (s *stubScanner) NextResultSet() bool { return false }

func (s *stubScanner) Scan(dest ...any) error {
	if s.scanErrAt > 0 && s.idx == s.scanErrAt {
		return errors.New("scan boom")
	}
	row := s.rows[s.idx-1]
	for i, d := range dest {
		switch p := d.(type) {
		case stdsql.Scanner:
			if err := p.Scan(row[i]); err != nil {
				return err
			}
		default:
			return errors.New("unexpected scan target")
		}
	}
	return nil
}

func TestQueryAsAndRawAsSymmetry(t *testing.T) {
	var seenQueries []string
	var seenArgs [][]any
	var seenInfos []protent.OpInfo

	makeRows := func() *stubScanner {
		return &stubScanner{
			cols: []string{"name", "size", "required"},
			rows: [][]any{
				{"email", int64(255), false},
				{"bio", int64(1000), true},
			},
		}
	}

	var activeScanner *stubScanner
	drv := &stubQueryDriver{
		dialectName: dialect.Postgres,
		queryFn: func(ctx context.Context, query string, args, v any) error {
			seenQueries = append(seenQueries, query)
			if a, ok := args.([]any); ok {
				seenArgs = append(seenArgs, a)
			} else {
				seenArgs = append(seenArgs, nil)
			}
			if info, ok := protent.OpInfoFromContext(ctx); ok {
				seenInfos = append(seenInfos, info)
			}
			activeScanner = makeRows()
			*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: activeScanner}
			return nil
		},
	}
	client := stubClient{drv: drv}

	// Selector without dialect gets driver's dialect and resets total to 0 on reuse.
	sel := sql.Select("name", "size", "required").From(sql.Table("cols")).Where(sql.EQ("name", "email"))
	rows1, err := protent.QueryAs[protentpb.Column](opctx.WithTx(t.Context(), 7, 2), client, sel)
	if err != nil {
		t.Fatal(err)
	}
	if !activeScanner.closed {
		t.Fatal("QueryAs did not close rows")
	}
	if len(rows1) != 2 || rows1[0].GetName() != "email" || rows1[0].GetSize() != 255 || rows1[0].GetRequired() || rows1[1].GetName() != "bio" || !rows1[1].GetRequired() {
		t.Fatalf("unexpected QueryAs rows: %+v", rows1)
	}

	// Reuse the same selector in QueryAsSeq to verify SetTotal(0) resets $1 numbering.
	var seqRows []*protentpb.Column
	for row, err := range protent.QueryAsSeq[protentpb.Column](opctx.WithTx(t.Context(), 7, 2), client, sel) {
		if err != nil {
			t.Fatal(err)
		}
		seqRows = append(seqRows, row)
	}
	if !activeScanner.closed {
		t.Fatal("QueryAsSeq did not close rows")
	}
	if len(seqRows) != 2 || seqRows[0].GetName() != "email" || seqRows[1].GetName() != "bio" {
		t.Fatalf("unexpected QueryAsSeq rows: %+v", seqRows)
	}

	rawRows, err := protent.RawAs[protentpb.Column](t.Context(), client, "SELECT name, size, required FROM cols WHERE name = $1", "email")
	if err != nil {
		t.Fatal(err)
	}
	if len(rawRows) != 2 || rawRows[0].GetName() != "email" {
		t.Fatalf("unexpected RawAs rows: %+v", rawRows)
	}

	var rawSeqRows []*protentpb.Column
	for row, err := range protent.RawAsSeq[protentpb.Column](t.Context(), client, "SELECT name, size, required FROM cols WHERE name = $1", "email") {
		if err != nil {
			t.Fatal(err)
		}
		rawSeqRows = append(rawSeqRows, row)
	}
	if len(rawSeqRows) != 2 || rawSeqRows[1].GetSize() != 1000 {
		t.Fatalf("unexpected RawAsSeq rows: %+v", rawSeqRows)
	}

	if seenQueries[0] != seenQueries[1] || !strings.Contains(seenQueries[1], "$1") {
		t.Fatalf("selector queries = %v, want identical $1 placeholders", seenQueries[:2])
	}
	for i := range 4 {
		if !reflect.DeepEqual(seenArgs[i], []any{"email"}) {
			t.Fatalf("call %d args = %v", i, seenArgs[i])
		}
	}
	wantOps := []protent.OpInfo{
		{Dialect: dialect.Postgres, Op: "query", TxID: 7, Attempt: 2},
		{Dialect: dialect.Postgres, Op: "query", TxID: 7, Attempt: 2},
		{Dialect: dialect.Postgres, Op: "raw"},
		{Dialect: dialect.Postgres, Op: "raw"},
	}
	if !slices.Equal(seenInfos, wantOps) {
		t.Fatalf("OpInfos = %+v, want %+v", seenInfos, wantOps)
	}
}

func TestQueryAsSeqEarlyBreakAndErrors(t *testing.T) {
	t.Run("early break closes rows without calling Err", func(t *testing.T) {
		scanner := &stubScanner{
			cols:    []string{"name"},
			rows:    [][]any{{"a"}, {"b"}, {"c"}},
			rowsErr: errors.New("should not be read after break"),
		}
		client := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn: func(_ context.Context, _ string, _, v any) error {
				*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: scanner}
				return nil
			},
		}}
		var got []string
		for row, err := range protent.RawAsSeq[protentpb.Column](t.Context(), client, "SELECT name FROM t") {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, row.GetName())
			break
		}
		if !slices.Equal(got, []string{"a"}) {
			t.Fatalf("got = %v, want [a]", got)
		}
		if !scanner.closed {
			t.Fatal("rows were not closed on early break")
		}
		if scanner.errCalled {
			t.Fatal("rows.Err() was called after caller early break")
		}
	})

	t.Run("all error paths wrap with descriptor full name", func(t *testing.T) {
		wantPrefix := "protent: query sphere.protent.Column: "

		// 1. nil query
		client := stubClient{drv: &stubQueryDriver{dialectName: dialect.SQLite}}
		for _, err := range protent.QueryAsSeq[protentpb.Column](t.Context(), client, nil) {
			if err == nil || !strings.HasPrefix(err.Error(), wantPrefix) {
				t.Fatalf("nil query err = %v", err)
			}
		}

		// 2. tablectx ValidationError preserved
		valErr := &protent.ValidationError{Table: "cols", Column: "bad", Err: errors.New("no such column")}
		sel := sql.Dialect(dialect.SQLite).Select("name").From(sql.Table("cols"))
		sel.WithContext(tablectx.With(t.Context(), "cols", func(...string) error { return valErr }))
		tablectx.Check(sel, "bad")
		for _, err := range protent.QueryAsSeq[protentpb.Column](t.Context(), client, sel) {
			if !protent.IsValidationError(err) || !strings.HasPrefix(err.Error(), wantPrefix) {
				t.Fatalf("validation err = %v", err)
			}
		}

		// 3. driver Query error
		qErr := errors.New("db down")
		errClient := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn:     func(context.Context, string, any, any) error { return qErr },
		}}
		for _, err := range protent.RawAsSeq[protentpb.Column](t.Context(), errClient, "SELECT 1") {
			if !errors.Is(err, qErr) || !strings.HasPrefix(err.Error(), wantPrefix) {
				t.Fatalf("query err = %v", err)
			}
		}

		// 4. Columns() error
		colsScanner := &stubScanner{colsErr: errors.New("cols err")}
		colsClient := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn: func(_ context.Context, _ string, _, v any) error {
				*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: colsScanner}
				return nil
			},
		}}
		var gotColsErr error
		for _, err := range protent.RawAsSeq[protentpb.Column](t.Context(), colsClient, "SELECT 1") {
			gotColsErr = err
		}
		if gotColsErr == nil || !strings.HasPrefix(gotColsErr.Error(), wantPrefix) || !colsScanner.closed {
			t.Fatalf("cols err = %v, closed=%v", gotColsErr, colsScanner.closed)
		}

		// 5. Unknown column error
		unkScanner := &stubScanner{cols: []string{"nonexistent"}}
		unkClient := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn: func(_ context.Context, _ string, _, v any) error {
				*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: unkScanner}
				return nil
			},
		}}
		var gotUnkErr error
		for _, err := range protent.RawAsSeq[protentpb.Column](t.Context(), unkClient, "SELECT 1") {
			gotUnkErr = err
		}
		if gotUnkErr == nil || !strings.HasPrefix(gotUnkErr.Error(), wantPrefix) || !unkScanner.closed {
			t.Fatalf("unknown col err = %v, closed=%v", gotUnkErr, unkScanner.closed)
		}

		// 6. Scan error mid-stream
		scanScanner := &stubScanner{
			cols:      []string{"name"},
			rows:      [][]any{{"ok"}, {"fail"}},
			scanErrAt: 2,
		}
		scanClient := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn: func(_ context.Context, _ string, _, v any) error {
				*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: scanScanner}
				return nil
			},
		}}
		var seenNames []string
		var gotScanErr error
		for row, err := range protent.RawAsSeq[protentpb.Column](t.Context(), scanClient, "SELECT name FROM t") {
			if err != nil {
				gotScanErr = err
				break
			}
			seenNames = append(seenNames, row.GetName())
		}
		if !slices.Equal(seenNames, []string{"ok"}) || gotScanErr == nil || !strings.HasPrefix(gotScanErr.Error(), wantPrefix) || !scanScanner.closed {
			t.Fatalf("mid-stream scan: names=%v err=%v closed=%v", seenNames, gotScanErr, scanScanner.closed)
		}

		// 7. rows.Err() error after rows
		tailErr := errors.New("stream truncated")
		tailScanner := &stubScanner{
			cols:    []string{"name"},
			rows:    [][]any{{"ok"}},
			rowsErr: tailErr,
		}
		tailClient := stubClient{drv: &stubQueryDriver{
			dialectName: dialect.SQLite,
			queryFn: func(_ context.Context, _ string, _, v any) error {
				*(v.(*sql.Rows)) = sql.Rows{ColumnScanner: tailScanner}
				return nil
			},
		}}
		seenNames = nil
		var gotTailErr error
		for row, err := range protent.RawAsSeq[protentpb.Column](t.Context(), tailClient, "SELECT name FROM t") {
			if err != nil {
				gotTailErr = err
				break
			}
			seenNames = append(seenNames, row.GetName())
		}
		if !slices.Equal(seenNames, []string{"ok"}) || !errors.Is(gotTailErr, tailErr) || !strings.HasPrefix(gotTailErr.Error(), wantPrefix) || !tailScanner.closed {
			t.Fatalf("rows.Err: names=%v err=%v closed=%v", seenNames, gotTailErr, tailScanner.closed)
		}
	})
}
