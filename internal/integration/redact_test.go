package integration_test

import (
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/internal/integration/db/smsoutbox"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/other"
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
	if got := protent.RedactDeep[proto.Message](nil); got != nil {
		t.Errorf("nil interface: %v", got)
	}
	if got := protent.RedactDeep((*dbpb.Admin)(nil)); got != nil {
		t.Errorf("nil message: %v", got)
	}
}

// Under the race detector this fails if a shared message is written to.
func TestRedactDeepSharedMessage(t *testing.T) {
	shared := &dbpb.AdminList{Admins: []*dbpb.Admin{{Password: "p"}}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if protent.RedactDeep(shared).Admins[0].Password != "" {
				t.Error("the password is still there")
			}
		})
	}
	wg.Wait()
}

func TestRedact(t *testing.T) {
	m := &other.SMSOutbox{Phone: "+1", Token: []byte{1}, Nick: new("n"), Body: &other.SMSOutbox_Text{Text: "code"}}
	if got := smsoutbox.Redact(m); got != m || !proto.Equal(got, &other.SMSOutbox{Phone: "+1"}) {
		t.Errorf("got %v", got)
	}
	m.Body = &other.SMSOutbox_Raw{Raw: []byte{2}}
	if smsoutbox.Redact(m).GetRaw() == nil {
		t.Error("Redact cleared a member of the oneof that is not sensitive")
	}
	if smsoutbox.Redact(nil) != nil {
		t.Error("Redact(nil) is not nil")
	}
}
