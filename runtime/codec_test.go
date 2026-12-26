package runtime

import (
	"reflect"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type color int32

var colors = NewEnum("test.Color", map[color]string{1: "red", 2: "blue"})

// record has a field for each kind of column.
type record struct {
	num     int64
	small   int32
	text    string
	flag    bool
	optNum  *int64
	optText *string
	blob    []byte
	optBlob []byte
	color   color
	optHue  *color
	at      *timestamppb.Timestamp
	wait    *durationpb.Duration
	nums    []int64
	byName  map[string]int64
	hues    []color
	hueOf   map[int32]color
	waits   []*durationpb.Duration
	waitOf  map[string]*durationpb.Duration
}

var recordCodecs = map[string]Codec[record]{
	"num":     Scalar(func(r *record) *int64 { return &r.num }),
	"small":   Scalar(func(r *record) *int32 { return &r.small }),
	"text":    Scalar(func(r *record) *string { return &r.text }),
	"flag":    Scalar(func(r *record) *bool { return &r.flag }),
	"optNum":  Optional(func(r *record) **int64 { return &r.optNum }),
	"optText": Optional(func(r *record) **string { return &r.optText }),
	"blob":    Bytes(func(r *record) *[]byte { return &r.blob }),
	"optBlob": OptionalBytes(func(r *record) *[]byte { return &r.optBlob }),
	"color":   EnumString(colors, func(r *record) *color { return &r.color }),
	"optHue":  OptionalEnumString(colors, func(r *record) **color { return &r.optHue }),
	"at":      Timestamp(func(r *record) **timestamppb.Timestamp { return &r.at }),
	"wait":    Message(func(r *record) **durationpb.Duration { return &r.wait }),
	"nums":    List(func(r *record) *[]int64 { return &r.nums }),
	"byName":  Map(func(r *record) *map[string]int64 { return &r.byName }),
	"hues":    EnumStringList(colors, func(r *record) *[]color { return &r.hues }),
	"hueOf":   EnumStringMap(colors, func(r *record) *map[int32]color { return &r.hueOf }),
	"waits":   MessageList(func(r *record) *[]*durationpb.Duration { return &r.waits }),
	"waitOf":  MessageMap(func(r *record) *map[string]*durationpb.Duration { return &r.waitOf }),
}

func sameRecord(a, b record) bool {
	return proto.Equal(a.at, b.at) && proto.Equal(a.wait, b.wait) &&
		reflect.DeepEqual(stripped(a), stripped(b)) &&
		slicesEqual(a.waits, b.waits) && len(a.waitOf) == len(b.waitOf) && proto.Equal(a.waitOf["a"], b.waitOf["a"])
}

func stripped(r record) record {
	r.at, r.wait, r.waits, r.waitOf = nil, nil, nil, nil
	return r
}

func slicesEqual(a, b []*durationpb.Duration) bool {
	if len(a) != len(b) || (a == nil) != (b == nil) {
		return false
	}
	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func TestCodecs(t *testing.T) {
	second := durationpb.New(time.Second)
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	for _, tt := range []struct {
		column string
		in     record
		zero   bool
		value  any
	}{
		{"num", record{}, true, int64(0)},
		{"num", record{num: -1}, false, int64(-1)},
		{"small", record{small: 7}, false, int32(7)},
		{"text", record{}, true, ""},
		{"text", record{text: "é"}, false, "é"},
		{"flag", record{flag: true}, false, true},
		{"optNum", record{}, true, nil},
		{"optNum", record{optNum: new(int64(0))}, false, int64(0)},
		{"optText", record{optText: new("")}, false, ""},
		{"blob", record{blob: []byte{}}, true, []byte{}},
		{"blob", record{blob: []byte{0, 1}}, false, []byte{0, 1}},
		{"optBlob", record{}, true, nil},
		{"optBlob", record{optBlob: []byte{}}, false, []byte{}},
		{"color", record{}, true, ""},
		{"color", record{color: 2}, false, "blue"},
		{"optHue", record{}, true, nil},
		{"optHue", record{optHue: new(color(0))}, false, ""},
		{"optHue", record{optHue: new(color(1))}, false, "red"},
		{"at", record{}, true, nil},
		{"at", record{at: timestamppb.New(at)}, false, at},
		{"wait", record{}, true, nil},
		{"wait", record{wait: second}, false, `"1s"`},
		{"nums", record{}, true, "[]"},
		{"nums", record{nums: []int64{1, -2}}, false, "[1,-2]"},
		{"byName", record{}, true, "{}"},
		{"byName", record{byName: map[string]int64{"b": 2, "a": 1}}, false, `{"a":1,"b":2}`},
		{"hues", record{}, true, "[]"},
		{"hues", record{hues: []color{2, 0}}, false, `["blue",""]`},
		{"hueOf", record{}, true, "{}"},
		{"hueOf", record{hueOf: map[int32]color{-1: 1}}, false, `{"-1":"red"}`},
		{"waits", record{}, true, "[]"},
		{"waits", record{waits: []*durationpb.Duration{second, {}}}, false, `["1s","0s"]`},
		{"waitOf", record{}, true, "{}"},
		{"waitOf", record{waitOf: map[string]*durationpb.Duration{"a": second}}, false, `{"a":"1s"}`},
	} {
		c := recordCodecs[tt.column]
		if got := c.zero(&tt.in); got != tt.zero {
			t.Errorf("%s of %+v: zero = %t", tt.column, tt.in, got)
		}
		in := tt.in
		got, err := c.value(&in)
		if err != nil || !reflect.DeepEqual(got, tt.value) {
			t.Errorf("%s of %+v: value = %#v, %v, want %#v", tt.column, tt.in, got, err, tt.value)
			continue
		}
		var out record
		if err := c.scan(&out, got); err != nil || !sameRecord(out, tt.in) {
			t.Errorf("%s: scan(%#v) = %+v, %v, want %+v", tt.column, got, out, err, tt.in)
		}
		if text, ok := got.(string); ok {
			out = record{}
			if err := c.scan(&out, []byte(text)); err != nil || !sameRecord(out, tt.in) {
				t.Errorf("%s: scan of the bytes %q = %+v, %v", tt.column, text, out, err)
			}
		}
		var dst record
		if c.assign(&dst, &tt.in); !sameRecord(dst, tt.in) {
			t.Errorf("%s: assign = %+v", tt.column, dst)
		}
	}
}

// TestScanNull: NULL clears the field, also one that cannot be unset.
func TestScanNull(t *testing.T) {
	hue := color(1)
	full := record{
		num: 1, small: 1, text: "a", flag: true, optNum: new(int64(1)), optText: new("a"), blob: []byte{1}, optBlob: []byte{1},
		color: 1, optHue: &hue, at: timestamppb.Now(), wait: durationpb.New(1), nums: []int64{1}, byName: map[string]int64{"a": 1},
		hues: []color{1}, hueOf: map[int32]color{1: 1},
		waits: []*durationpb.Duration{{}}, waitOf: map[string]*durationpb.Duration{"a": {}},
	}
	for name, c := range recordCodecs {
		if err := c.scan(&full, nil); err != nil || !c.zero(&full) {
			t.Errorf("%s: %+v, %v", name, full, err)
		}
	}
	if !sameRecord(full, record{}) {
		t.Errorf("left: %+v", full)
	}
}

func TestScanErrors(t *testing.T) {
	for name, src := range map[string]any{
		"num": "x", "small": int64(1 << 40), "flag": "x", "optNum": "x", "blob": 1.5, "optBlob": true, "color": "green", "optHue": "green",
		"at": "x", "wait": `"x"`, "nums": "{}", "byName": "[]", "hues": `["green"]`, "hueOf": `{"1":"green"}`, "waits": `["x"]`, "waitOf": `{"a":"x"}`,
	} {
		if err := recordCodecs[name].scan(&record{}, src); err == nil {
			t.Errorf("%s reads %#v", name, src)
		}
	}
}

func TestValueErrors(t *testing.T) {
	bad := &timestamppb.Timestamp{Nanos: -1}
	for name, in := range map[string]record{
		"color": {color: 9}, "optHue": {optHue: new(color(9))}, "hues": {hues: []color{9}}, "hueOf": {hueOf: map[int32]color{1: 9}},
		"at": {at: bad}, "wait": {wait: &durationpb.Duration{Seconds: 1, Nanos: -1}},
		"waits":  {waits: []*durationpb.Duration{{Seconds: 1, Nanos: -1}}},
		"waitOf": {waitOf: map[string]*durationpb.Duration{"a": {Seconds: 1, Nanos: -1}}},
	} {
		if v, err := recordCodecs[name].value(&in); err == nil {
			t.Errorf("%s stores %#v", name, v)
		}
	}
}

// TestScanKeepsNoBuffer: the driver uses its buffer again for the next row.
func TestScanKeepsNoBuffer(t *testing.T) {
	for _, name := range []string{"blob", "optBlob", "text", "optText"} {
		buf := []byte("abc")
		var r record
		if err := recordCodecs[name].scan(&r, buf); err != nil {
			t.Fatal(err)
		}
		copy(buf, "xyz")
		got := string(r.blob) + string(r.optBlob) + r.text
		if r.optText != nil {
			got = *r.optText
		}
		if got != "abc" {
			t.Errorf("%s = %q", name, got)
		}
	}
}

// TestTimestampValue: the field gets what a later read returns, and the message of the
// caller stays as it was.
func TestTimestampValue(t *testing.T) {
	given := &timestamppb.Timestamp{Seconds: 1, Nanos: 1999}
	r := record{at: given}
	if v, err := recordCodecs["at"].value(&r); err != nil || v != time.Unix(1, 1000).UTC() {
		t.Errorf("value = %v, %v", v, err)
	}
	if r.at.GetNanos() != 1000 || given.GetNanos() != 1999 {
		t.Errorf("the field has %v, and the caller %v", r.at, given)
	}
}

func TestLength(t *testing.T) {
	r := record{text: "aé長", optText: new("é"), blob: []byte("é"), optBlob: []byte("abc")}
	for name, want := range map[string]int{"text": 3, "optText": 1, "blob": 2, "optBlob": 3} {
		if got := recordCodecs[name].length(&r); got != want {
			t.Errorf("%s has the length %d, want %d", name, got, want)
		}
	}
	if got := recordCodecs["optText"].length(&record{}); got != 0 {
		t.Errorf("an unset string has the length %d", got)
	}
	if recordCodecs["num"].length != nil {
		t.Error("a number has a length")
	}
}

// TestScanOldJSON: a row can be older than the JSON column, or than a field in it.
func TestScanOldJSON(t *testing.T) {
	for _, name := range []string{"wait", "nums", "byName", "hues", "hueOf", "waits", "waitOf"} {
		for _, src := range []any{"", " ", "null", []byte("null")} {
			var r record
			if err := recordCodecs[name].scan(&r, src); err != nil || !recordCodecs[name].zero(&r) {
				t.Errorf("%s reads %q as %+v, %v", name, src, r, err)
			}
		}
	}
	at := Message(func(r *record) **timestamppb.Timestamp { return &r.at })
	if err := at.scan(&record{}, int64(3)); err == nil {
		t.Error("a number is a time")
	}
}

func TestEnum(t *testing.T) {
	if got := colors.Strings(2, 0, 9); !reflect.DeepEqual(got, []string{"blue", "", "9"}) {
		t.Errorf("Strings = %q", got)
	}
	for s, want := range map[string]color{"red": 1, "": 0} {
		if got, err := colors.Parse(s); err != nil || got != want {
			t.Errorf("Parse(%q) = %d, %v", s, got, err)
		}
	}
	named := NewEnum("test.Color", map[color]string{0: "none"})
	if got, err := named.Parse(""); err == nil {
		t.Errorf("zero has a string, but the empty one is %d", got)
	}
	if got := named.String(0); got != "none" {
		t.Errorf("String(0) = %q", got)
	}
}
