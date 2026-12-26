package example_test

import (
	"testing"

	"github.com/go-sphere/protent/internal/example/names"
)

// TestZeroEnumString: the database has the string of the zero value as its
// default, for rows written by hand.
func TestZeroEnumString(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	if _, err := client.ExecContext(ctx, "INSERT INTO alerts (title) VALUES ('by hand')"); err != nil {
		t.Fatal(err)
	}
	byHand := must[*names.Alert](t)(client.Alert.Query().Only(ctx))
	created := must[*names.Alert](t)(client.Alert.Create().SetTitle("by hand").Save(ctx))
	created.Id = byHand.Id
	equal(t, "Only", byHand, created)
}
