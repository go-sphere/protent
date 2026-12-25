package example_test

import (
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/internal/example/dbpb"
)

func TestRedactDeep(t *testing.T) {
	tests := []struct {
		name     string
		in, want proto.Message
	}{
		{"direct", &dbpb.Admin{Username: "u", Password: "p"}, &dbpb.Admin{Username: "u"}},
		{
			"list, map and field",
			&dbpb.AdminList{
				Admins:  []*dbpb.Admin{{Id: 1}, {Id: 2, Password: "p"}},
				ByName:  map[string]*dbpb.Admin{"a": {Password: "p"}, "b": {Id: 3}},
				Session: &dbpb.AdminSession{Id: 4, SessionKey: "k"},
				Title:   "t",
			},
			&dbpb.AdminList{
				Admins:  []*dbpb.Admin{{Id: 1}, {Id: 2}},
				ByName:  map[string]*dbpb.Admin{"a": {}, "b": {Id: 3}},
				Session: &dbpb.AdminSession{Id: 4},
				Title:   "t",
			},
		},
		{
			"nested in a column",
			&dbpb.Sample{Profile: &dbpb.Profile{Bio: "b", Friend: &dbpb.Profile{Secret: "s", Bio: "f"}}},
			&dbpb.Sample{Profile: &dbpb.Profile{Bio: "b", Friend: &dbpb.Profile{Bio: "f"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := proto.Clone(tt.in)
			got := protent.RedactDeep(tt.in)
			if !proto.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if !proto.Equal(tt.in, before) {
				t.Error("the argument was changed")
			}
			if again := protent.RedactDeep(got); again != got {
				t.Error("a message without sensitive values was copied")
			}
		})
	}
	if got := protent.RedactDeep(nil); got != nil {
		t.Errorf("nil interface: %v", got)
	}
	if got := protent.RedactDeep((*dbpb.Admin)(nil)); got.(*dbpb.Admin) != nil {
		t.Errorf("nil message: %v", got)
	}
}

// Under the race detector this fails if a shared message is written to.
func TestRedactDeepSharedMessage(t *testing.T) {
	shared := &dbpb.AdminList{Admins: []*dbpb.Admin{{Password: "p"}}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if protent.RedactDeep(shared).(*dbpb.AdminList).Admins[0].Password != "" {
				t.Error("the password is still there")
			}
		})
	}
	wg.Wait()
}
