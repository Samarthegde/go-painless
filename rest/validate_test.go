package rest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
)

// decodeObject decodes a JSON object as readData does, numbers as
// json.Number.
func decodeObject(t *testing.T, s string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("test data %s: %v", s, err)
	}
	return m
}

// errorBody renders err as writeError would, for comparing with DRF's
// body.
func errorBody(t *testing.T, err error) (int, []byte) {
	t.Helper()
	log, _ := testLogger()
	rec := httptest.NewRecorder()
	writeError(rec, log, err)
	return rec.Code, rec.Body.Bytes()
}

func TestReadData(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		status      int    // of the error; 0 for data
		want        string // the error body, or the data as JSON
	}{
		{"empty body", "application/json", "", 400, `{"non_field_errors": ["No data provided"]}`},
		{"null", "application/json", "null", 400, `{"non_field_errors": ["No data provided"]}`},
		{"no content type", "", `{"title": "Lamp"}`, 400, `{"non_field_errors": ["No data provided"]}`},
		{"list", "application/json", "[]", 400, `{"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}`},
		{"string", "application/json", `"Lamp"`, 400, `{"non_field_errors": ["Invalid data. Expected a dictionary, but got str."]}`},
		{"integer", "application/json", "5", 400, `{"non_field_errors": ["Invalid data. Expected a dictionary, but got int."]}`},
		{"float", "application/json", "5.5", 400, `{"non_field_errors": ["Invalid data. Expected a dictionary, but got float."]}`},
		{"bool", "application/json", "true", 400, `{"non_field_errors": ["Invalid data. Expected a dictionary, but got bool."]}`},
		{"text/plain", "text/plain", "title=Lamp", 415, `{"detail": "Unsupported media type \"text/plain\" in request."}`},
		{"form", "application/x-www-form-urlencoded", "title=Lamp", 415,
			`{"detail": "Unsupported media type \"application/x-www-form-urlencoded\" in request."}`},
		{"empty body of another type", "text/plain", "", 400, `{"non_field_errors": ["No data provided"]}`},
		{"charset", "application/json; charset=utf-8", `{"title": "Lamp", "price": 12.50}`, 0, `{"title": "Lamp", "price": 12.50}`},
		{"upper case", "Application/JSON", `{"title": "Lamp"}`, 0, `{"title": "Lamp"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://example.com/api/products/", strings.NewReader(tt.body))
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			data, err := readData(req)
			var obj map[string]any
			if err == nil {
				obj, err = asObject(data)
			}
			if tt.status == 0 {
				if err != nil {
					t.Fatal(err)
				}
				got, _ := json.Marshal(obj)
				assertJSON(t, got, tt.want)
				if n, _ := obj["price"].(json.Number); n != "" && n != "12.50" {
					t.Errorf("price decoded as %q; want the number as written", n)
				}
				return
			}
			status, body := errorBody(t, err)
			if status != tt.status {
				t.Errorf("status %d; want %d", status, tt.status)
			}
			assertJSON(t, body, tt.want)
		})
	}
}

func TestReadDataParseErrors(t *testing.T) {
	for _, body := range []string{`{"title":`, `{"title": "Lamp"} {}`, `{'title': 'Lamp'}`, "{\"title\": \"\xff\"}"} {
		req := httptest.NewRequest("POST", "http://example.com/api/products/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		_, err := readData(req)
		var apiErr APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 400 || !strings.HasPrefix(apiErr.Detail, "JSON parse error - ") {
			t.Errorf("body %q: error %v; want 400 with a detail starting \"JSON parse error - \"", body, err)
		}
	}
}

func TestReadDataTooLarge(t *testing.T) {
	body := `{"title": "` + strings.Repeat("a", maxBodyBytes) + `"}`
	req := httptest.NewRequest("POST", "http://example.com/api/products/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	_, err := readData(req)
	status, got := errorBody(t, err)
	if status != 413 {
		t.Errorf("status %d; want 413", status)
	}
	assertJSON(t, got, `{"detail": "Request body exceeded 2621440 bytes."}`)
}

// validationFixture holds the rows input refers to.
type validationFixture struct {
	db       painless.DB
	category int64
	red      int64
	blue     int64
}

func newValidationFixture(t *testing.T) validationFixture {
	t.Helper()
	db := testDB(t)
	return validationFixture{
		db:       db,
		category: save(t, db, &Category{Name: "Lamps"}).ID,
		red:      save(t, db, &Tag{Name: "red"}).ID,
		blue:     save(t, db, &Tag{Name: "blue"}).ID,
	}
}

// fill replaces $cat, $red and $blue in s with the fixture's category, red
// and blue ids.
func (fx validationFixture) fill(s string) string {
	return strings.NewReplacer("$cat", fmt.Sprint(fx.category), "$red", fmt.Sprint(fx.red), "$blue", fmt.Sprint(fx.blue)).Replace(s)
}

// validate runs a serializer's toInternal on data, a JSON object with the
// placeholders fill replaces.
func (fx validationFixture) validate(t *testing.T, s modelSerializer, data string, partial bool) ([]fieldValue, error) {
	t.Helper()
	obj := decodeObject(t, fx.fill(data))
	return mustPlan(t, s).toInternal(testRequest(fx.db), obj, partial, 0)
}

// values maps each validated field's name to its value.
func values(vs []fieldValue) map[string]any {
	out := map[string]any{}
	for _, v := range vs {
		out[v.field.Name] = v.value
	}
	return out
}

func TestValidationMessages(t *testing.T) {
	fx := newValidationFixture(t)
	product := &ModelSerializer[Product]{}
	// base is a valid product; each case changes or removes keys.
	base := `{"title": "Lamp", "stock": 1, "in_stock": true, "category": $cat}`
	tests := []struct {
		name   string
		change string // JSON object merged into base; a null value removes the key when remove is set
		remove string
		errors string // the 400 body, or "" when valid
		field  string // when valid, the field whose value is checked
		value  any
	}{
		{name: "missing required", remove: "title", errors: `{"title": ["This field is required."]}`},
		{name: "null on a non-pointer", change: `{"title": null}`, errors: `{"title": ["This field may not be null."]}`},
		{name: "blank without blank", change: `{"title": ""}`, errors: `{"title": ["This field may not be blank."]}`},
		{name: "spaces without blank", change: `{"title": "   "}`, errors: `{"title": ["This field may not be blank."]}`},
		{name: "blank with blank", change: `{"body": ""}`, field: "body", value: ""},
		{name: "max_length", change: `{"title": "` + strings.Repeat("é", 201) + `"}`,
			errors: `{"title": ["Ensure this field has no more than 200 characters."]}`},
		{name: "max_length exactly", change: `{"title": "` + strings.Repeat("é", 200) + `"}`, field: "title", value: strings.Repeat("é", 200)},
		{name: "string trimmed", change: `{"title": "  Lamp  "}`, field: "title", value: "Lamp"},
		{name: "number as string", change: `{"title": 5}`, field: "title", value: "5"},
		{name: "float as string", change: `{"title": 5.0}`, field: "title", value: "5.0"},
		{name: "bool as string", change: `{"title": true}`, errors: `{"title": ["Not a valid string."]}`},
		{name: "list as string", change: `{"title": ["a"]}`, errors: `{"title": ["Not a valid string."]}`},
		{name: "null character", change: `{"title": "a\u0000b"}`, errors: `{"title": ["Null characters are not allowed."]}`},
		{name: "integer string", change: `{"stock": "5"}`, field: "stock", value: int64(5)},
		{name: "integer string with .0", change: `{"stock": "5.0"}`, field: "stock", value: int64(5)},
		{name: "integer as 5.0", change: `{"stock": 5.0}`, field: "stock", value: int64(5)},
		{name: "integer 0", change: `{"stock": 0}`, field: "stock", value: int64(0)},
		{name: "integer 5.5", change: `{"stock": 5.5}`, errors: `{"stock": ["A valid integer is required."]}`},
		{name: "integer abc", change: `{"stock": "abc"}`, errors: `{"stock": ["A valid integer is required."]}`},
		{name: "integer bool", change: `{"stock": true}`, errors: `{"stock": ["A valid integer is required."]}`},
		{name: "integer string too large", change: `{"stock": "` + strings.Repeat("1", 1001) + `"}`,
			errors: `{"stock": ["String value too large."]}`},
		{name: "integer beyond bigint", change: `{"stock": 9223372036854775808}`,
			errors: `{"stock": ["Ensure this value is less than or equal to 9223372036854775807."]}`},
		{name: "float string", change: `{"price": "12.5"}`, field: "price", value: 12.5},
		{name: "float abc", change: `{"price": "abc"}`, errors: `{"price": ["A valid number is required."]}`},
		{name: "float NaN", change: `{"price": "nan"}`, errors: `{"price": ["A valid number is required."]}`},
		{name: "float infinity", change: `{"price": "-Infinity"}`, errors: `{"price": ["A valid number is required."]}`},
		{name: "float 1e400", change: `{"price": 1e400}`, errors: `{"price": ["A valid number is required."]}`},
		{name: "bool yes", change: `{"in_stock": "yes"}`, field: "in_stock", value: true},
		{name: "bool off", change: `{"in_stock": "off"}`, field: "in_stock", value: false},
		{name: "bool 1", change: `{"in_stock": 1}`, field: "in_stock", value: true},
		{name: "required bool false", change: `{"in_stock": false}`, field: "in_stock", value: false},
		{name: "bool maybe", change: `{"in_stock": "maybe"}`, errors: `{"in_stock": ["Must be a valid boolean."]}`},
		{name: "bool 2", change: `{"in_stock": 2}`, errors: `{"in_stock": ["Must be a valid boolean."]}`},
		{name: "datetime soon", change: `{"published_at": "soon"}`, errors: `{"published_at": ["Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]."]}`},
		{name: "datetime number", change: `{"published_at": 5}`, errors: `{"published_at": ["Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]."]}`},
		{name: "datetime", change: `{"published_at": "2026-01-02T05:04:05.000123+02:00"}`, field: "published_at",
			value: time.Date(2026, 1, 2, 3, 4, 5, 123000, time.UTC)},
		{name: "datetime null", change: `{"published_at": null}`, field: "published_at", value: nil},
		{name: "missing category", change: `{"category": 99}`, errors: `{"category": ["Invalid pk \"99\" - object does not exist."]}`},
		{name: "category as string", change: `{"category": "$cat"}`, field: "category", value: fx.category},
		{name: "category x", change: `{"category": "x"}`, errors: `{"category": ["Incorrect type. Expected pk value, received str."]}`},
		{name: "category bool", change: `{"category": true}`, errors: `{"category": ["Incorrect type. Expected pk value, received bool."]}`},
		{name: "category list", change: `{"category": [1]}`, errors: `{"category": ["Incorrect type. Expected pk value, received list."]}`},
		{name: "category null", change: `{"category": null}`, errors: `{"category": ["This field may not be null."]}`},
		{name: "tags", change: `{"tags": [$blue, $red, $red]}`, field: "tags", value: []int64{fx.blue, fx.red, fx.red}},
		{name: "tags empty with blank", change: `{"tags": []}`, field: "tags", value: []int64{}},
		{name: "tags not a list", change: `{"tags": 5}`, errors: `{"tags": ["Expected a list of items but got type \"int\"."]}`},
		{name: "tags string", change: `{"tags": "1,2"}`, errors: `{"tags": ["Expected a list of items but got type \"str\"."]}`},
		{name: "tags missing id", change: `{"tags": [$red, 99, "x"]}`, errors: `{"tags": ["Invalid pk \"99\" - object does not exist."]}`},
		{name: "tags wrong type first", change: `{"tags": ["x", 99]}`, errors: `{"tags": ["Incorrect type. Expected pk value, received str."]}`},
		{name: "tags null item", change: `{"tags": [null]}`, errors: `{"tags": ["This field may not be null."]}`},
		{name: "tags null", change: `{"tags": null}`, errors: `{"tags": ["This field may not be null."]}`},
		{name: "unknown keys ignored", change: `{"colour": "red", "TITLE": 5}`, field: "title", value: "Lamp"},
		{name: "three invalid fields", change: `{"title": "", "stock": "abc", "category": 99}`, errors: `{
			"title": ["This field may not be blank."],
			"stock": ["A valid integer is required."],
			"category": ["Invalid pk \"99\" - object does not exist."]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := decodeObject(t, fx.fill(base))
			if tt.change != "" {
				maps.Copy(data, decodeObject(t, fx.fill(tt.change)))
			}
			delete(data, tt.remove)
			got, err := mustPlan(t, product).toInternal(testRequest(fx.db), data, false, 0)
			if tt.errors != "" {
				if err == nil {
					t.Fatalf("valid; want errors %s", tt.errors)
				}
				status, body := errorBody(t, err)
				if status != 400 {
					t.Errorf("status %d; want 400 (%v)", status, err)
				}
				assertJSON(t, body, tt.errors)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			v, ok := values(got)[tt.field]
			if !ok || fmt.Sprintf("%#v", v) != fmt.Sprintf("%#v", tt.value) {
				t.Errorf("%s = %#v; want %#v", tt.field, v, tt.value)
			}
		})
	}
}

func TestEmptyManyToManyWithoutBlank(t *testing.T) {
	fx := newValidationFixture(t)
	_, err := fx.validate(t, &ModelSerializer[Bundle]{}, `{"name": "Kit", "tags": []}`, false)
	_, body := errorBody(t, err)
	assertJSON(t, body, `{"tags": ["This list may not be empty."]}`)
	_, err = fx.validate(t, &ModelSerializer[Bundle]{}, `{"name": "Kit"}`, false)
	_, body = errorBody(t, err)
	assertJSON(t, body, `{"tags": ["This field is required."]}`)
}

func TestPartialSkipsMissingFields(t *testing.T) {
	fx := newValidationFixture(t)
	got, err := fx.validate(t, &ModelSerializer[Product]{}, `{"price": "9.5"}`, true)
	if err != nil {
		t.Fatal(err)
	}
	if v := values(got); len(v) != 1 || v["price"] != 9.5 {
		t.Errorf("values %v; want only price 9.5", v)
	}
	got, err = fx.validate(t, &ModelSerializer[Product]{}, `{}`, true)
	if err != nil || len(got) != 0 {
		t.Errorf("PATCH {}: values %v, error %v; want none", values(got), err)
	}
	_, err = fx.validate(t, &ModelSerializer[Product]{}, `{"title": ""}`, true)
	_, body := errorBody(t, err)
	assertJSON(t, body, `{"title": ["This field may not be blank."]}`)
}

func TestReadOnlyAndWriteOnlyInput(t *testing.T) {
	fx := newValidationFixture(t)
	got, err := fx.validate(t, &productOnlySerializer{}, `{"id": 7, "title": "Lamp", "stock": 3, "body": "hidden",
		"in_stock": false, "created_at": "2020-01-01T00:00:00Z", "updated_at": "2020-01-01T00:00:00Z", "category": $cat}`, false)
	if err != nil {
		t.Fatal(err)
	}
	v := values(got)
	for _, name := range []string{"id", "in_stock", "created_at", "updated_at"} {
		if _, ok := v[name]; ok {
			t.Errorf("read-only %s was taken from input", name)
		}
	}
	if v["stock"] != int64(3) || v["body"] != "hidden" {
		t.Errorf("write-only fields: stock %v, body %v; want 3 and hidden", v["stock"], v["body"])
	}
	// in_stock is read-only, so it isn't required either.
	if _, err := fx.validate(t, &productOnlySerializer{}, `{"title": "Lamp", "stock": 3, "category": $cat}`, false); err != nil {
		t.Errorf("without the read-only in_stock: %v; want valid", err)
	}
}

func TestEveryTypeInput(t *testing.T) {
	fx := newValidationFixture(t)
	got, err := fx.validate(t, &ModelSerializer[Sample]{}, `{
		"label": "Fish & <Chips>", "notes": "café", "big": "1099511627776", "int": -7, "medium": "2147483647",
		"small": -32768, "double": 12.5, "real": "0.1", "flag": "on", "at": "2026-01-02T03:04:05Z", "day": "2026-1-2",
		"label_ptr": null, "notes_ptr": "x", "big_ptr": null, "int_ptr": 0, "medium_ptr": null, "small_ptr": 3,
		"double_ptr": 10, "real_ptr": null, "flag_ptr": false, "at_ptr": "2026-01-02 03:04:05.000123",
		"day_ptr": "2026-03-04", "category": $cat, "parent": null, "tags": [$red]}`, false)
	if err != nil {
		t.Fatal(err)
	}
	var s Sample
	for _, v := range got {
		if v.field.Name == "tags" {
			continue
		}
		if err := setField(reflect.ValueOf(&s).Elem(), v); err != nil {
			t.Fatal(err)
		}
	}
	want := Sample{
		Label: "Fish & <Chips>", Notes: "café", Big: 1 << 40, Int: -7, Medium: 2147483647, Small: -32768,
		Double: 12.5, Real: 0.1, Flag: true, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		NotesPtr: ptr("x"), IntPtr: ptr(0), SmallPtr: ptr(int16(3)), DoublePtr: ptr(10.0), FlagPtr: ptr(false),
		AtPtr:    ptr(time.Date(2026, 1, 2, 3, 4, 5, 123000, time.UTC)),
		Day:      painless.Date{Year: 2026, Month: time.January, Day: 2},
		DayPtr:   ptr(painless.Date{Year: 2026, Month: time.March, Day: 4}),
		Category: painless.ForeignKey[Category]{ID: fx.category},
	}
	gotJSON, _ := json.Marshal(s)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("stored\n  %s\nwant\n  %s", gotJSON, wantJSON)
	}

	_, err = fx.validate(t, &ModelSerializer[Sample]{}, `{"label": "x", "notes": "x", "big": 1, "int": 1, "medium": 2147483648,
		"small": 32768, "double": 1, "real": 1e39, "flag": true, "at": "2026-02-30T00:00:00Z", "day": "02/01/2026",
		"category": $cat}`, false)
	_, body := errorBody(t, err)
	assertJSON(t, body, `{
		"medium": ["Ensure this value is less than or equal to 2147483647."],
		"small": ["Ensure this value is less than or equal to 32767."],
		"real": ["A valid number is required."],
		"at": ["Datetime has wrong format. Use one of these formats instead: YYYY-MM-DDThh:mm[:ss[.uuuuuu]][+HH:MM|-HH:MM|Z]."],
		"day": ["Date has wrong format. Use one of these formats instead: YYYY-MM-DD."]}`)

	_, err = fx.validate(t, &ModelSerializer[Sample]{}, `{"label": "x", "notes": "x", "big": 1, "int": 1, "medium": 1,
		"small": -32769, "double": 1, "real": 1, "flag": true, "at": "2026-01-01", "day": "2026-01-01", "category": $cat,
		"flag_ptr": ""}`, false)
	if err == nil {
		t.Fatal("small -32769 was accepted")
	}
	_, body = errorBody(t, err)
	assertJSON(t, body, `{"small": ["Ensure this value is greater than or equal to -32768."]}`)
}

func TestDateInput(t *testing.T) {
	info, err := painless.Info[Sample]()
	if err != nil {
		t.Fatal(err)
	}
	f := info.Field("day")
	for raw, want := range map[string]painless.Date{
		"2026-01-02": {Year: 2026, Month: time.January, Day: 2},
		"2026-1-2":   {Year: 2026, Month: time.January, Day: 2},
		"2028-02-29": {Year: 2028, Month: time.February, Day: 29},
		"0987-12-31": {Year: 987, Month: time.December, Day: 31},
	} {
		if got, msgs := toInternalValue(f, raw); got != want || msgs != nil {
			t.Errorf("%q = %v, %q; want %v", raw, got, msgs, want)
		}
	}
	for _, raw := range []any{"02/01/2026", "2026-01-02T03:04:05", "2026-02-30", "2026-13-01", "0000-01-01",
		"20260102", "", " 2026-01-02", json.Number("5"), true} {
		if got, msgs := toInternalValue(f, raw); got != nil || !slices.Equal(msgs, []string{msgInvalidDay}) {
			t.Errorf("%#v = %v, %q; want DRF's wrong format message", raw, got, msgs)
		}
	}
}

func TestParseDateTime(t *testing.T) {
	utc := func(h, m, s, us int) time.Time { return time.Date(2026, 1, 2, h, m, s, us*1000, time.UTC) }
	valid := map[string]time.Time{
		"2026-01-02T03:04:05Z":           utc(3, 4, 5, 0),
		"2026-01-02T03:04:05":            utc(3, 4, 5, 0),
		"2026-01-02 03:04":               utc(3, 4, 0, 0),
		"2026-1-2T3:4:5Z":                utc(3, 4, 5, 0),
		"2026-01-02T03:04:05.1Z":         utc(3, 4, 5, 100000),
		"2026-01-02T03:04:05,000123Z":    utc(3, 4, 5, 123),
		"2026-01-02T03:04:05.123456789Z": utc(3, 4, 5, 123456),
		"2026-01-02T05:34:05+02:30":      utc(3, 4, 5, 0),
		"2026-01-02T05:34:05+0230":       utc(3, 4, 5, 0),
		"2026-01-02T01:04:05-02":         utc(3, 4, 5, 0),
		"2026-01-02T03:04:05 Z":          utc(3, 4, 5, 0),
		"2026-01-02":                     utc(0, 0, 0, 0),
	}
	for s, want := range valid {
		if got, ok := parseDateTime(s); !ok || !got.Equal(want) {
			t.Errorf("parseDateTime(%q) = %v, %v; want %v", s, got, ok, want)
		}
	}
	for _, s := range []string{"soon", "", "2026-13-02T00:00Z", "2026-02-30T00:00Z", "2026-01-02T24:00Z",
		"2026-01-02T03:60Z", "2026-01-02T03:04:60Z", "2026-01-02T03:04:05+24:00", "x2026-01-02T03:04Z", "2026-1-2"} {
		if got, ok := parseDateTime(s); ok {
			t.Errorf("parseDateTime(%q) = %v; want it refused", s, got)
		}
	}
}

func TestPythonNumbers(t *testing.T) {
	floats := map[float64]string{5: "5.0", 12.5: "12.5", 0.1: "0.1", 1e16: "1e+16", 1234567890123456: "1234567890123456.0",
		0.0001: "0.0001", 0.00001: "1e-05", -2.5e-7: "-2.5e-07", 1e22: "1e+22"}
	for x, want := range floats {
		if got := pythonFloat(x); got != want {
			t.Errorf("pythonFloat(%v) = %s; want %s", x, got, want)
		}
	}
	numbers := map[json.Number]string{"5": "5", "-0": "0", "5.0": "5.0", "1e3": "1000.0", "1E-5": "1e-05",
		"123456789012345678901234567890": "123456789012345678901234567890", "1e400": "inf"}
	for n, want := range numbers {
		if got := pythonNumber(n); got != want {
			t.Errorf("pythonNumber(%s) = %s; want %s", n, got, want)
		}
	}
	ints := map[string]bool{"5": true, " 5 ": true, "+5": true, "-5": true, "1_000": true, "1__0": false, "_1": false,
		"5.5": false, "0x10": false, "": false, "٥": false}
	for s, want := range ints {
		if _, ok := pythonInt(s); ok != want {
			t.Errorf("pythonInt(%q) ok = %v; want %v", s, ok, want)
		}
	}
}
