package protent_test

import (
	stdsql "database/sql"
	"reflect"
	"testing"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/internal/option"
)

func TestSetOptions(t *testing.T) {
	for name, tt := range map[string]struct {
		opts []protent.SetOption
		want option.Set
	}{
		"none":            {nil, option.Set{}},
		"only":            {[]protent.SetOption{protent.Only("a"), protent.Only("b", "c")}, option.Set{Limited: true, Only: []string{"a", "b", "c"}}},
		"only of nothing": {[]protent.SetOption{protent.Only()}, option.Set{Limited: true}},
		"except":          {[]protent.SetOption{protent.Except("a"), protent.Except("b")}, option.Set{Except: []string{"a", "b"}}},
		"skip zero":       {[]protent.SetOption{protent.SkipZero("a")}, option.Set{SkipZero: []string{"a"}}},
		"skip every zero": {[]protent.SetOption{protent.SkipZero(), protent.SkipZero("a")}, option.Set{SkipAllZero: true, SkipZero: []string{"a"}}},
	} {
		var got option.Set
		for _, opt := range tt.opts {
			opt(&got)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tt.want)
		}
	}
}

func TestTxOptions(t *testing.T) {
	var got option.Tx
	for _, opt := range []protent.TxOption{protent.Isolation(stdsql.LevelSerializable), protent.ReadOnly(), protent.Retry(3)} {
		opt(&got)
	}
	want := option.Tx{SQL: stdsql.TxOptions{Isolation: stdsql.LevelSerializable, ReadOnly: true}, Retries: 3}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
