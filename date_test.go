package painless

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseDateAndString(t *testing.T) {
	for _, s := range []string{"2026-01-02", "0987-03-04", "2028-02-29", "9999-12-31"} {
		d, err := ParseDate(s)
		if err != nil || d.String() != s || !d.IsValid() {
			t.Errorf("ParseDate(%q) = %v, %v; want it back, valid", s, d, err)
		}
	}
	if d, _ := ParseDate("2026-01-02"); d != (Date{Year: 2026, Month: time.January, Day: 2}) {
		t.Errorf("ParseDate(2026-01-02) = %#v", d)
	}
	for _, s := range []string{"2026-02-30", "2026-1-2", "02/01/2026", "2026-01-02T00:00:00Z", "", "soon"} {
		want := `painless: "` + s + `" is not a valid date in the form YYYY-MM-DD`
		if _, err := ParseDate(s); err == nil || err.Error() != want {
			t.Errorf("ParseDate(%q): error %v; want %s", s, err, want)
		}
	}
	for _, d := range []Date{{}, {Year: 2026, Month: time.February, Day: 29}, {Year: 10000, Month: time.January, Day: 1}, {Year: 2026, Month: 13, Day: 1}} {
		if d.IsValid() {
			t.Errorf("%#v is valid; want not", d)
		}
	}
	tonga := time.FixedZone("UTC+14", 14*60*60)
	if got := DateOf(time.Date(2026, time.January, 1, 23, 0, 0, 0, time.UTC).In(tonga)); got.String() != "2026-01-02" {
		t.Errorf("DateOf in UTC+14 = %s; want the date there, 2026-01-02", got)
	}
}

func TestDateScanAndValue(t *testing.T) {
	d := Date{Year: 2026, Month: time.March, Day: 4}
	v, err := d.Value()
	if err != nil || v != time.Date(2026, time.March, 4, 0, 0, 0, 0, time.UTC) {
		t.Errorf("Value() = %v, %v", v, err)
	}
	if _, err := (Date{}).Value(); err == nil || err.Error() != "painless: 0000-00-00 is not a valid date" {
		t.Errorf("zero Date Value(): error %v", err)
	}
	var got Date
	if err := got.Scan(time.Date(2026, time.March, 4, 0, 0, 0, 0, time.UTC)); err != nil || got != d {
		t.Errorf("Scan = %v, %v", got, err)
	}
	if err := got.Scan(nil); err == nil || !strings.Contains(err.Error(), "use *Date") {
		t.Errorf("Scan(nil): error %v", err)
	}
	if err := got.Scan("infinity"); err == nil || !strings.Contains(err.Error(), `"infinity" (string) can't be read as a Date`) {
		t.Errorf("Scan(infinity): error %v", err)
	}
}

func date(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestDateFieldsSaveAndReadBack(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	before := DateOf(time.Now().UTC())

	e := New[Event]()
	if e.Opens != date("2026-01-01") {
		t.Errorf("New: opens %v; want the default 2026-01-01", e.Opens)
	}
	e.Name, e.ListedOn = "launch", date("2026-03-04")
	if err := Save(ctx, db, &e); err != nil {
		t.Fatal(err)
	}
	after := DateOf(time.Now().UTC())
	today := func(d Date) bool { return d == before || d == after }
	if !today(e.AddedOn) || !today(e.SeenOn) {
		t.Errorf("after insert: added_on %v, seen_on %v; want today in UTC (%v)", e.AddedOn, e.SeenOn, before)
	}
	got, err := Objects[Event](db).Get(ctx, "id", e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ListedOn != date("2026-03-04") || got.Ends != nil || got.Opens != date("2026-01-01") || got.AddedOn != e.AddedOn || got.SeenOn != e.SeenOn {
		t.Errorf("read back %+v; want %+v", got, e)
	}
	var null bool
	if err := db.QueryRow(ctx, `SELECT "ends" IS NULL FROM "catalog_event" WHERE "id" = $1`, e.ID).Scan(&null); err != nil || !null {
		t.Errorf("ends IS NULL = %v, %v; want a nil *Date stored as NULL", null, err)
	}

	// auto_now changes on every save; auto_now_add only on insert.
	ends := date("2026-12-31")
	got.Ends, got.AddedOn, got.SeenOn = &ends, date("2000-01-01"), date("2000-01-01")
	if err := Save(ctx, db, &got); err != nil {
		t.Fatal(err)
	}
	again, err := Objects[Event](db).Get(ctx, "id", e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Ends == nil || *again.Ends != ends || again.AddedOn != date("2000-01-01") || !today(again.SeenOn) {
		t.Errorf("after update: ends %v, added_on %v, seen_on %v; want 2026-12-31, 2000-01-01 and today", again.Ends, again.AddedOn, again.SeenOn)
	}

	// A Date works as a parameter of Raw.
	rows, err := Raw[Event](ctx, db, `SELECT * FROM "catalog_event" WHERE "listed_on" = $1`, date("2026-03-04"))
	if err != nil || len(rows) != 1 || rows[0].ID != e.ID {
		t.Errorf("Raw with a Date parameter: %v, %v", rows, err)
	}

	zero := Event{Name: "no date"}
	err = Save(ctx, db, &zero)
	want := "painless: catalog.Event.listed_on is 0000-00-00, which is not a valid date; set it, or make the field a *painless.Date to store NULL"
	if err == nil || err.Error() != want || zero.ID != 0 {
		t.Errorf("saving a zero Date: error %v, id %d; want %s", err, zero.ID, want)
	}
}

func TestDateLookups(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for _, ev := range []struct{ name, on string }{
		{"new year", "2026-01-01"}, {"mid", "2026-01-15"}, {"feb", "2026-02-01"}, {"march", "2026-03-01"},
	} {
		e := New[Event]()
		e.Name, e.ListedOn = ev.name, date(ev.on)
		if err := Save(ctx, db, &e); err != nil {
			t.Fatal(err)
		}
	}
	names := func(lookup string, value any) []string {
		t.Helper()
		events, err := Objects[Event](db).Filter(lookup, value).OrderBy("listed_on").All(ctx)
		if err != nil {
			t.Fatalf("%s: %v", lookup, err)
		}
		var out []string
		for _, e := range events {
			out = append(out, e.Name)
		}
		return out
	}
	for _, tc := range []struct {
		lookup string
		value  any
		want   []string
	}{
		{"listed_on", date("2026-01-15"), []string{"mid"}},
		{"listed_on__gte", date("2026-01-15"), []string{"mid", "feb", "march"}},
		{"listed_on__gt", date("2026-01-15"), []string{"feb", "march"}},
		{"listed_on__lt", date("2026-02-01"), []string{"new year", "mid"}},
		{"listed_on__lte", date("2026-02-01"), []string{"new year", "mid", "feb"}},
		{"listed_on__range", []Date{date("2026-01-15"), date("2026-02-01")}, []string{"mid", "feb"}},
		{"listed_on__in", []Date{date("2026-01-01"), date("2026-03-01"), date("2027-01-01")}, []string{"new year", "march"}},
		{"ends__isnull", true, []string{"new year", "mid", "feb", "march"}},
	} {
		if got := names(tc.lookup, tc.value); !slices.Equal(got, tc.want) {
			t.Errorf("%s %v = %q; want %q", tc.lookup, tc.value, got, tc.want)
		}
	}

	for _, tc := range []struct {
		value any
		want  string
	}{
		{time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), "painless: Field 'listed_on' expected a valid painless.Date but got time.Date("},
		{"2026-01-01", `painless: Field 'listed_on' expected a valid painless.Date but got "2026-01-01" (string)`},
		{Date{}, "painless: Field 'listed_on' expected a valid painless.Date but got 0000-00-00 (painless.Date)"},
	} {
		_, err := Objects[Event](db).Filter("listed_on__gte", tc.value).All(ctx)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("filter with %#v: error %v; want %s", tc.value, err, tc.want)
		}
	}
}

func TestDateDefaultIsCheckedAtStartup(t *testing.T) {
	type Launch struct {
		Model
		On Date `painless:"default=soon"`
	}
	t.Cleanup(func() { registry.Store(nil) })
	err := Setup(App("catalog", Launch{}))
	if err == nil || !strings.Contains(err.Error(), "catalog.Launch.on: default=soon is not a valid date such as 2026-01-02") {
		t.Errorf("Setup: error %v; want the default=soon problem", err)
	}
}
