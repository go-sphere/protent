package sqltrace_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/examples/shop/api/shopdb"
	"github.com/go-sphere/protent/examples/shop/internal/db"
	"github.com/go-sphere/protent/examples/shop/internal/dbtest"
	"github.com/go-sphere/protent/examples/shop/internal/sqltrace"
)

func TestObserveTxAndOpInfoInShop(t *testing.T) {
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, nil))

	var (
		mu     sync.Mutex
		ops    []protent.OpInfo
		events []protent.TxEvent
	)
	captureOp := func(ctx context.Context, _ string, _ []any, next func(context.Context) error) error {
		if info, ok := protent.OpInfoFromContext(ctx); ok {
			mu.Lock()
			ops = append(ops, info)
			mu.Unlock()
		}
		return next(ctx)
	}

	// Open a shop DB with sqltrace.Interceptor (0 threshold to trigger slow-statement logging with OpInfo)
	// and wrap its driver with ObserveTx.
	base := dbtest.Open(t, sqltrace.Interceptor(log, -1), captureOp)
	client := db.NewClient(protent.ObserveTx(base.Driver(), func(_ context.Context, ev protent.TxEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	}))
	ctx := t.Context()

	// Commit path.
	reqCtx, stats := sqltrace.WithStats(ctx)
	err := client.WithTx(reqCtx, func(ctx context.Context, tx *db.Client) error {
		if err := tx.Category.Create().SetName("Books").SetSlug("books").Exec(ctx); err != nil {
			return err
		}
		_, err := tx.Category.Query().All(ctx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Statements() != 2 {
		t.Errorf("statements = %d, want 2", stats.Statements())
	}

	// Rollback + retry path.
	runs := 0
	boom := errors.New("Error 1213 (40001): Deadlock found")
	err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		runs++
		if err := tx.Tag.Create().SetName("fiction").Exec(ctx); err != nil {
			return err
		}
		if runs == 1 {
			return boom
		}
		return nil
	}, protent.Retry(1))
	if err != nil {
		t.Fatal(err)
	}

	// Explicit rollback path.
	rollbackErr := errors.New("abort")
	err = client.WithTx(ctx, func(ctx context.Context, tx *db.Client) error {
		_ = tx.Tag.Create().SetName("never").Exec(ctx)
		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("err = %v, want abort", err)
	}

	if n := func() int {
		tags, err := client.Tag.Query().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(tags)
	}(); n != 1 {
		t.Errorf("tags count = %d, want 1", n)
	}
	var cats []*shopdb.Category
	cats, err = client.Category.Query().All(ctx)
	if err != nil || len(cats) != 1 {
		t.Fatalf("categories = %v, %v", cats, err)
	}

	mu.Lock()
	gotEvents := slices.Clone(events)
	gotOps := slices.Clone(ops)
	mu.Unlock()

	// 1 commit tx (2 events) + 1 retried tx (4 events) + 1 rolled-back tx (2 events) = 8 events.
	if len(gotEvents) != 8 {
		t.Fatalf("got %d tx events: %+v", len(gotEvents), gotEvents)
	}
	if gotEvents[0].Phase != protent.TxBegin || gotEvents[1].Phase != protent.TxCommit {
		t.Errorf("commit events = %+v", gotEvents[:2])
	}
	if gotEvents[2].Attempt != 1 || gotEvents[3].Phase != protent.TxRollback || gotEvents[4].Attempt != 2 || gotEvents[5].Phase != protent.TxCommit {
		t.Errorf("retry events = %+v", gotEvents[2:6])
	}
	if gotEvents[6].Phase != protent.TxBegin || gotEvents[7].Phase != protent.TxRollback {
		t.Errorf("rollback events = %+v", gotEvents[6:8])
	}
	if !slices.ContainsFunc(gotOps, func(info protent.OpInfo) bool {
		return info.Table == "categories" && info.Op == "insert into" && info.TxID > 0 && info.Attempt == 1
	}) {
		t.Errorf("missing category insert OpInfo in %+v", gotOps)
	}
	if !strings.Contains(logBuf.String(), `"op":"insert into"`) || !strings.Contains(logBuf.String(), `"table":"categories"`) {
		t.Errorf("sqltrace log missing op/table metadata: %s", logBuf.String())
	}
}
