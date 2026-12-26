package example_test

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/example/db/admin"
	"github.com/go-sphere/protent/internal/example/db/booking"
	"github.com/go-sphere/protent/internal/example/db/smsoutbox"
	"github.com/go-sphere/protent/internal/example/dbpb"
	"github.com/go-sphere/protent/internal/example/other"
)

func TestDefaults(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	got := must[*other.SMSOutbox](t)(client.SMSOutbox.Create().SetPhone("+1").Save(ctx))
	want := &other.SMSOutbox{
		Id: 1, Phone: "+1", Channel: other.SMSOutbox_CHANNEL_SMS, Status: dbpb.Status_STATUS_PAID, Price: 1.5,
		Retries: new(int64(3)), Quota: 9000000000000000000, Enabled: true, Quote: `it's "x"`, Ratio: 0.1,
		SentAt: got.SentAt, SeenAt: got.SeenAt, Trace: "trace",
	}
	if got.SentAt == nil || got.GetSeenAt() < time.Now().Add(-time.Minute).UnixMilli() {
		t.Errorf("sent_at %v, seen_at %d", got.SentAt, got.GetSeenAt())
	}
	equal(t, "Save", got, want)
	equal(t, "Get", must[*other.SMSOutbox](t)(client.SMSOutbox.Get(ctx, got.Id)), want)

	// The database has the same defaults, for rows written by hand.
	if _, err := client.ExecContext(ctx, "INSERT INTO sms_outboxes (phone_number, attempts, parts, channels, weights, marks, blobs, token) VALUES ('+2', '[]', '[]', '[]', '{}', '{}', '{}', '')"); err != nil {
		t.Fatal(err)
	}
	row := must[*other.SMSOutbox](t)(client.SMSOutbox.Query().Where(smsoutbox.PhoneEQ("+2")).Only(ctx))
	want = proto.CloneOf(want)
	want.Id, want.Phone, want.Trace, want.SentAt, want.SeenAt = row.Id, "+2", "", nil, nil
	equal(t, "Only", row, want)
}

// TestOwnTypes: TestMigrateTwice covers the tables of columns with an own type.
func TestOwnTypes(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	want := must[*other.Booking](t)(client.Booking.Create().SetAmount("1.50").SetStatus(dbpb.Status_STATUS_PAID).
		SetPaid(true).SetHash([]byte("hash")).Save(ctx))
	if want.Note != "none" || want.Size != "s" || !want.Open {
		t.Errorf("defaults: %v", want)
	}
	equal(t, "Get", must[*other.Booking](t)(client.Booking.Get(ctx, want.Id)), want)
	if _, err := client.ExecContext(ctx, "INSERT INTO bookings (amount, note, status, paid, hash, open, terms) VALUES ('1.50', 'none', 'paid', '1', 'hash', '1', 'standard')"); err != nil {
		t.Fatal(err)
	}
	row := must[*other.Booking](t)(client.Booking.Query().Where(booking.IdNEQ(want.Id)).Only(ctx))
	row.Id = want.Id
	equal(t, "Only", row, want)
}

func TestLessCommonColumns(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	root := must[*dbpb.Admin](t)(client.Admin.Create().SetUsername("root").SetPassword("p").Save(ctx))
	in := &other.SMSOutbox{
		Phone: "+1", Channel: other.SMSOutbox_CHANNEL_VOICE, Status: dbpb.Status_STATUS_CLOSED, Price: 12.25,
		Retries: new(int64(0)), Quota: 1, Enabled: true, Quote: "q", Ratio: 0.7, AdminId: root.Id,
		Attempts: []*timestamppb.Timestamp{timestamppb.New(time.Unix(1, 5)), {}},
		Parts:    [][]byte{{0, 1}, {}},
		Channels: []other.SMSOutbox_Channel{other.SMSOutbox_CHANNEL_SMS, 9},
		Weights:  map[int32]float64{-1: 0.5},
		Marks:    map[string]*timestamppb.Timestamp{"a": timestamppb.New(time.Unix(2, 0))},
		Blobs:    map[string][]byte{"b": {0xff}},
		Token:    []byte{1}, Nick: new("n"),
	}
	created := must[*other.SMSOutbox](t)(client.SMSOutbox.Create().SetSMSOutbox(in).Save(ctx))
	want := proto.CloneOf(in)
	want.Id, want.SentAt, want.SeenAt, want.Trace = created.Id, created.SentAt, created.SeenAt, "trace"
	equal(t, "Save", created, want)
	equal(t, "Get", must[*other.SMSOutbox](t)(client.SMSOutbox.Get(ctx, created.Id)), want)
	rows := must[[]*other.SMSOutbox](t)(protent.QueryAs[other.SMSOutbox](ctx, client, sql.Expr("SELECT * FROM sms_outboxes")))
	equal(t, "QueryAs", rows[0], want)

	// Predicates between tables of two proto packages, and a custom column
	// name of the primary key.
	if id := must[uint32](t)(client.SMSOutbox.Query().Where(smsoutbox.HasAdminIdWith(admin.UsernameEQ("root"))).OnlyID(ctx)); id != created.Id {
		t.Errorf("id = %d, want %d", id, created.Id)
	}
	if id := must[int64](t)(client.Admin.Query().Where(admin.HasSMSOutboxByAdminIdWith(smsoutbox.IdEQ(created.Id))).OnlyID(ctx)); id != root.Id {
		t.Errorf("id = %d, want %d", id, root.Id)
	}
	updated := must[*other.SMSOutbox](t)(client.SMSOutbox.UpdateOneID(created.Id).AddPrice(-0.25).AddRatio(0.5).ClearNick().Save(ctx))
	if updated.Price != 12 || updated.Ratio < 1.19 || updated.Ratio > 1.21 || updated.Nick != nil {
		t.Errorf("price %v, ratio %v, nick %v", updated.Price, updated.Ratio, updated.Nick)
	}
	if err := client.SMSOutbox.Create().SetSMSOutbox(in).Exec(ctx); !protent.IsConstraintError(err) {
		t.Errorf("duplicate phone and channel: %v", err)
	}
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
