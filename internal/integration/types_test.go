package integration_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/go-sphere/protent"
	"github.com/go-sphere/protent/ent/dialect/sql"
	"github.com/go-sphere/protent/internal/integration/db/admin"
	"github.com/go-sphere/protent/internal/integration/db/booking"
	"github.com/go-sphere/protent/internal/integration/db/sample"
	"github.com/go-sphere/protent/internal/integration/db/shift"
	"github.com/go-sphere/protent/internal/integration/db/smsoutbox"
	"github.com/go-sphere/protent/internal/integration/dbpb"
	"github.com/go-sphere/protent/internal/integration/names"
	"github.com/go-sphere/protent/internal/integration/other"
)

func fullSample(t testing.TB) *dbpb.Sample {
	extra, err := structpb.NewStruct(map[string]any{"a": 1.5, "b": []any{"x", nil}, "<c>": map[string]any{"d": true}})
	if err != nil {
		t.Fatal(err)
	}
	return &dbpb.Sample{
		Code: "full", Note: strings.Repeat("长", 70000), Lang: "zh",
		I32: math.MinInt32, I64: math.MaxInt64, U32: math.MaxUint32, U64: math.MaxInt64,
		F32: 3.1415927, F64: math.Pi, Flag: true, Blob: []byte{0, 0xff, '\'', 'x'},
		Kind: dbpb.Kind_KIND_EXTRA, Status: dbpb.Status_STATUS_PAID,
		OptStr: new("o"), OptI64: new(int64(-1)), OptFlag: new(true), OptBlob: []byte{1},
		OptKind: dbpb.Kind_KIND_BASIC.Enum(), OptStatus: dbpb.Status_STATUS_CLOSED.Enum(),
		At:       timestamppb.New(time.Date(2039, 5, 6, 7, 8, 9, 123456000, time.UTC)),
		Profile:  &dbpb.Profile{Bio: "<b> & 😀", Score: math.MaxInt64, Friend: &dbpb.Profile{Bio: "f"}},
		Extra:    extra,
		Tags:     []string{"a", "", "\"<&"},
		Nums:     []int64{math.MinInt64, 0, math.MaxInt64},
		Statuses: []dbpb.Status{dbpb.Status_STATUS_CLOSED, dbpb.Status_STATUS_UNSPECIFIED},
		Profiles: []*dbpb.Profile{{Bio: "1"}, {}},
		Counts:   map[string]int64{"x": math.MaxInt64, "": 0},
		StatusById: map[int64]dbpb.Status{
			-1: dbpb.Status_STATUS_PAID,
		},
		ProfileByName: map[string]*dbpb.Profile{"p": {Score: -1}},
		ParentId:      7,
	}
}

// TestRoundTrip writes messages and expects Save, UpdateOneID and Get to
// return equal ones.
func TestRoundTrip(t *testing.T) {
	tests := map[string]*dbpb.Sample{
		"zero": {Code: "zero"},
		"full": fullSample(t),
		"set but empty": {
			Code: "empty", Blob: []byte{}, OptStr: new(""), OptI64: new(int64(0)), OptFlag: new(false), OptBlob: []byte{},
			OptKind: dbpb.Kind_KIND_UNSPECIFIED.Enum(), OptStatus: dbpb.Status_STATUS_UNSPECIFIED.Enum(),
			At: &timestamppb.Timestamp{}, Profile: &dbpb.Profile{}, Extra: &structpb.Struct{},
			Tags: []string{}, Counts: map[string]int64{}, Profiles: []*dbpb.Profile{},
		},
		"JSON number":                      {Code: "number", AnyJson: structpb.NewNumberValue(-1.5)},
		"JSON integer":                     {Code: "integer", AnyJson: structpb.NewNumberValue(5)},
		"JSON string":                      {Code: "string", AnyJson: structpb.NewStringValue("5")},
		"JSON bool":                        {Code: "bool", AnyJson: structpb.NewBoolValue(true)},
		"before 1970":                      {Code: "old", At: timestamppb.New(time.Date(1901, 2, 3, 4, 5, 6, 999999000, time.UTC))},
		"unknown number of a numeric enum": {Code: "kind", Kind: 99},
	}
	client := open(t)
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			before := proto.CloneOf(in)
			created := must[*dbpb.Sample](t)(client.Sample.Create().SetSample(in).Save(t.Context()))
			if !proto.Equal(in, before) {
				t.Errorf("SetSample changed its argument")
			}
			if created.Id == 0 || created.CreatedAt == nil || created.UpdatedAt == 0 {
				t.Errorf("generated fields are not filled in: id %d, created_at %v, updated_at %d", created.Id, created.CreatedAt, created.UpdatedAt)
			}
			want := proto.CloneOf(in)
			want.Id, want.CreatedAt, want.UpdatedAt = created.Id, created.CreatedAt, created.UpdatedAt
			if want.Lang == "" {
				want.Lang = "en"
			}
			equal(t, "Save", created, want)
			equal(t, "Get", must[*dbpb.Sample](t)(client.Sample.Get(t.Context(), created.Id)), want)

			// A statement without arguments uses the text protocol of MySQL.
			all := must[[]*dbpb.Sample](t)(client.Sample.Query().Order(sample.ById()).All(t.Context()))
			equal(t, "All", all[len(all)-1], want)

			// Both protocols again, for messages that are not known to be tables.
			for op, query := range map[string]sql.Querier{
				"QueryAs":                sql.Select("*").From(sql.Table(sample.Table)).Where(sql.EQ(sample.FieldId, want.Id)),
				"QueryAs, text protocol": sql.Expr(fmt.Sprintf("SELECT * FROM samples WHERE id = %d", want.Id)),
			} {
				rows := must[[]*dbpb.Sample](t)(protent.QueryAs[dbpb.Sample](t.Context(), client, query))
				equal(t, op, rows[0], want)
			}

			updated := must[*dbpb.Sample](t)(client.Sample.UpdateOneID(created.Id).SetSample(want).SetUpdatedAt(want.UpdatedAt).Save(t.Context()))
			equal(t, "UpdateOneID", updated, want)
		})
	}
}

func equal(t *testing.T, op string, got, want proto.Message) {
	t.Helper()
	if !proto.Equal(got, want) {
		t.Errorf("%s returned\n%.2000v\nwant\n%.2000v", op, got, want)
	}
}

func TestLargeUint64(t *testing.T) {
	client := open(t)
	_, err := client.Sample.Create().SetCode("a").SetU64(math.MaxUint64).Save(t.Context())
	if !onMySQL {
		if err == nil {
			t.Errorf("%s has no such integer, but the write succeeded", database)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := must[*dbpb.Sample](t)(client.Sample.Query().Where(sample.U64EQ(math.MaxUint64)).Only(t.Context())); got.U64 != math.MaxUint64 {
		t.Errorf("u64 = %d", got.U64)
	}
}

func TestTimestampIsCutToMicroseconds(t *testing.T) {
	client := open(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.FixedZone("", 8*3600))
	in := timestamppb.New(at)
	created := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("a").SetAt(in).Save(t.Context()))
	if in.Nanos != 123456789 {
		t.Error("Save changed the timestamp of the caller")
	}
	if created.At.Nanos != 123456000 {
		t.Errorf("Save returned %d ns", created.At.Nanos)
	}
	for name, p := range map[string]int{
		"EQ": must[int](t)(client.Sample.Query().Where(sample.AtEQ(at)).Count(t.Context())),
		"In": must[int](t)(client.Sample.Query().Where(sample.AtIn(at)).Count(t.Context())),
		"GT": must[int](t)(client.Sample.Query().Where(sample.AtGT(at.Add(-time.Microsecond))).Count(t.Context())),
		"LT": must[int](t)(client.Sample.Query().Where(sample.AtLT(at.Add(time.Microsecond))).Count(t.Context())),
	} {
		if p != 1 {
			t.Errorf("%s matches %d rows, want 1", name, p)
		}
	}
	_, err := client.Sample.Create().SetCode("b").SetAt(&timestamppb.Timestamp{Nanos: -1}).Save(t.Context())
	if !protent.IsValidationError(err) {
		t.Errorf("invalid timestamp: %v", err)
	}
}

// TestTolerantRead covers rows the ORM did not write: NULL and JSON null in
// columns that are not nullable, and fields a message no longer has.
func TestTolerantRead(t *testing.T) {
	client := open(t)
	id := must[*dbpb.Sample](t)(client.Sample.Create().SetSample(fullSample(t)).Save(t.Context())).Id
	exec := func(query string) {
		t.Helper()
		if _, err := client.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE samples SET tags = 'null', counts = 'null', profiles = 'null', profile = '{"bio": "b", "gone": 1}'`)
	got := must[*dbpb.Sample](t)(client.Sample.Get(t.Context(), id))
	if got.Tags != nil || got.Counts != nil || got.Profiles != nil || got.Profile.GetBio() != "b" {
		t.Errorf("got tags %v, counts %v, profiles %v, profile %v", got.Tags, got.Counts, got.Profiles, got.Profile)
	}
	ms := must[[]*dbpb.Sample](t)(client.Sample.Raw(t.Context(),
		rebind("SELECT id, NULL AS code, NULL AS i64, NULL AS flag, NULL AS tags, NULL AS `blob`, NULL AS status, NULL AS kind, NULL AS f32, 1 AS other FROM samples")))
	equal(t, "Raw", ms[0], &dbpb.Sample{Id: id})
}

func TestEnumString(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	paid := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("a").SetStatus(dbpb.Status_STATUS_PAID).SetOptStatus(dbpb.Status_STATUS_CLOSED).Save(ctx))
	none := must[*dbpb.Sample](t)(client.Sample.Create().SetCode("b").Save(ctx))

	rows := must[[]struct {
		Status string
		Count  int
	}](t)
	var groups []struct {
		Status string
		Count  int
	}
	err := client.Sample.Query().Order(sample.ByStatus()).GroupBy(sample.FieldStatus).Aggregate(protent.Count()).Scan(ctx, &groups)
	if groups = rows(groups, err); len(groups) != 2 || groups[0].Status != "" || groups[1].Status != "paid" {
		t.Errorf("stored strings: %+v", groups)
	}
	var enums []struct {
		Status    dbpb.Status
		OptStatus *dbpb.Status `json:"opt_status"`
		Count     int
	}
	err = client.Sample.Query().Order(sample.ByStatus()).GroupBy(sample.FieldStatus, sample.FieldOptStatus).Aggregate(protent.Count()).Scan(ctx, &enums)
	if err != nil || len(enums) != 2 || enums[0].Status != 0 || enums[0].OptStatus != nil ||
		enums[1].Status != dbpb.Status_STATUS_PAID || enums[1].OptStatus == nil || *enums[1].OptStatus != dbpb.Status_STATUS_CLOSED || enums[1].Count != 1 {
		t.Errorf("enums: %+v, %v", enums, err)
	}
	var values []dbpb.Status
	if err := client.Sample.Query().Order(sample.ByStatus()).GroupBy(sample.FieldStatus).Scan(ctx, &values); err != nil || !slices.Equal(values, []dbpb.Status{0, dbpb.Status_STATUS_PAID}) {
		t.Errorf("one column of enums: %v, %v", values, err)
	}
	for name, tt := range map[string]struct {
		got  []int64
		want int64
	}{
		"EQ":        {must[[]int64](t)(client.Sample.Query().Where(sample.StatusEQ(dbpb.Status_STATUS_PAID)).IDs(ctx)), paid.Id},
		"EQ zero":   {must[[]int64](t)(client.Sample.Query().Where(sample.StatusEQ(0)).IDs(ctx)), none.Id},
		"NEQ":       {must[[]int64](t)(client.Sample.Query().Where(sample.StatusNEQ(0)).IDs(ctx)), paid.Id},
		"In":        {must[[]int64](t)(client.Sample.Query().Where(sample.StatusIn(dbpb.Status_STATUS_PAID, 77)).IDs(ctx)), paid.Id},
		"NotIn all": {must[[]int64](t)(client.Sample.Query().Where(sample.StatusNotIn(dbpb.Status_STATUS_PAID, dbpb.Status_STATUS_CLOSED)).IDs(ctx)), none.Id},
	} {
		if len(tt.got) != 1 || tt.got[0] != tt.want {
			t.Errorf("%s: ids %v, want [%d]", name, tt.got, tt.want)
		}
	}
	if err := client.Sample.UpdateOneID(paid.Id).SetStatus(77).Exec(ctx); !protent.IsValidationError(err) {
		t.Errorf("writing an unknown number: %v", err)
	}
	if _, err := client.ExecContext(ctx, "UPDATE samples SET status = 'refunded' WHERE code = 'a'"); err != nil {
		t.Fatal(err)
	}
	_, err = client.Sample.Get(ctx, paid.Id)
	for _, part := range []string{"samples", "status", "refunded"} {
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("reading an unknown string: %v, want an error with %q", err, part)
		}
	}
	values = nil
	if err := client.Sample.Query().GroupBy(sample.FieldStatus).Scan(ctx, &values); err == nil || !strings.Contains(err.Error(), "refunded") {
		t.Errorf("scanning an unknown string: %v, %v", values, err)
	}
}

func TestRequiredWithDefault(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	left := must[*other.SMSOutbox](t)(client.SMSOutbox.Create().SetPhone("+1").Save(ctx))
	zero := must[*other.SMSOutbox](t)(client.SMSOutbox.Create().SetSMSOutbox(&other.SMSOutbox{Phone: "+2"}).Save(ctx))
	if left.Status != dbpb.Status_STATUS_PAID || zero.Status != dbpb.Status_STATUS_PAID {
		t.Errorf("left out: %v, zero in the message: %v, want the default", left.Status, zero.Status)
	}
	for name, err := range map[string]error{
		"create":         client.SMSOutbox.Create().SetPhone("+3").SetStatus(0).Exec(ctx),
		"update":         client.SMSOutbox.UpdateOneID(left.Id).SetStatus(0).Exec(ctx),
		"update message": client.SMSOutbox.UpdateOneID(left.Id).SetSMSOutbox(&other.SMSOutbox{Phone: "+1"}).Exec(ctx),
	} {
		if ve, ok := errors.AsType[*protent.ValidationError](err); !ok || ve.Column != smsoutbox.FieldStatus {
			t.Errorf("%s with the zero value: %v, want a ValidationError on status", name, err)
		}
	}
	if got := must[*other.SMSOutbox](t)(client.SMSOutbox.Get(ctx, left.Id)); got.Status != dbpb.Status_STATUS_PAID {
		t.Errorf("status = %v after rejected updates", got.Status)
	}
}

func TestDefaults(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	got := must[*other.SMSOutbox](t)(client.SMSOutbox.Create().SetPhone("+1").Save(ctx))
	want := &other.SMSOutbox{
		Id: 1, Phone: "+1", Channel: other.SMSOutbox_CHANNEL_SMS, Status: dbpb.Status_STATUS_PAID, Price: 1.5,
		Retries: new(int64(3)), Quota: 9000000000000000000, Enabled: new(true), Quote: `it's "x"`, Ratio: 0.1,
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

// TestRequiredUnset: a required field that can be unset takes every value, also zero, and
// its column takes no NULL.
func TestRequiredUnset(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	in := &other.Shift{
		StartsAt: timestamppb.New(time.Unix(0, 0)), Minutes: new(int64(0)), Note: new(""), Status: new(dbpb.Status_STATUS_UNSPECIFIED),
		Token: []byte{}, Owner: &dbpb.Profile{}, Paid: new(false),
	}
	saved := must[*other.Shift](t)(client.Shift.Create().SetShift(in).Save(ctx))
	want := proto.CloneOf(in)
	want.Id = saved.Id
	equal(t, "Get", must[*other.Shift](t)(client.Shift.Get(ctx, saved.Id)), want)

	for column, unset := range map[string]func(*other.Shift){
		shift.FieldStartsAt: func(m *other.Shift) { m.StartsAt = nil },
		shift.FieldMinutes:  func(m *other.Shift) { m.Minutes = nil },
		shift.FieldNote:     func(m *other.Shift) { m.Note = nil },
		shift.FieldStatus:   func(m *other.Shift) { m.Status = nil },
		shift.FieldToken:    func(m *other.Shift) { m.Token = nil },
		shift.FieldOwner:    func(m *other.Shift) { m.Owner = nil },
		shift.FieldPaid:     func(m *other.Shift) { m.Paid = nil },
	} {
		m := proto.CloneOf(in)
		unset(m)
		created, err := client.Shift.Create().SetShift(m).Save(ctx)
		if column == shift.FieldPaid {
			if err != nil || !created.GetPaid() {
				t.Errorf("create without paid: %v, %v, want the default", created, err)
			}
		} else if ve, ok := errors.AsType[*protent.ValidationError](err); !ok || ve.Column != column {
			t.Errorf("create without %s: %v", column, err)
		}
		err = client.Shift.UpdateOneID(saved.Id).SetShift(m).Exec(ctx)
		if ve, ok := errors.AsType[*protent.ValidationError](err); !ok || ve.Column != column {
			t.Errorf("update without %s: %v", column, err)
		}
		if _, err := client.ExecContext(ctx, "UPDATE shifts SET "+column+" = NULL"); err == nil {
			t.Errorf("%s accepts NULL", column)
		}
	}
	equal(t, "Get", must[*other.Shift](t)(client.Shift.Get(ctx, saved.Id)), want)
}

// TestOwnTypes: TestMigrateTwice covers the tables of columns with an own type.
func TestOwnTypes(t *testing.T) {
	client := open(t)
	ctx := t.Context()
	want := must[*other.Booking](t)(client.Booking.Create().SetAmount("1.50").SetStatus(dbpb.Status_STATUS_PAID).
		SetPaid(true).SetHash([]byte("hash")).Save(ctx))
	if want.Note != "none" || want.Size != "s" || !want.GetOpen() {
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
		Retries: new(int64(0)), Quota: 1, Enabled: new(false), Quote: "q", Ratio: 0.7, AdminId: root.Id,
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
