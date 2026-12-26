package protent_test

import (
	"context"
	"errors"
	"testing"

	"github.com/go-sphere/protent"
)

// txClient is a client whose commit returns an error.
type txClient struct {
	commit error
	opts   int
}

func (c *txClient) WithTx(ctx context.Context, fn func(ctx context.Context, tx *txClient) error, opts ...protent.TxOption) error {
	c.opts = len(opts)
	if err := fn(ctx, c); err != nil {
		return err
	}
	return c.commit
}

func TestInTxResult(t *testing.T) {
	failed := errors.New("failed")
	for name, tt := range map[string]struct {
		fn, commit error
		want       int
	}{
		"committed":       {nil, nil, 7},
		"function failed": {failed, nil, 0},
		"commit failed":   {nil, failed, 0},
	} {
		client := &txClient{commit: tt.commit}
		got, err := protent.InTx(t.Context(), client, func(context.Context, *txClient) (int, error) { return 7, tt.fn }, protent.ReadOnly(), protent.Retry(1))
		if got != tt.want || (err != nil) != (tt.want == 0) || err != nil && !errors.Is(err, failed) {
			t.Errorf("%s: %d, %v", name, got, err)
		}
		if client.opts != 2 {
			t.Errorf("%s: %d options arrived", name, client.opts)
		}
	}
}
