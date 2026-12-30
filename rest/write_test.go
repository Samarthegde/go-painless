package rest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	painless "github.com/Samarthegde/go-painless"
)

type categoryViewSet struct{ ModelViewSet[Category] }

type sampleViewSet struct{ ModelViewSet[Sample] }

type orderItemViewSet struct{ ModelViewSet[OrderItem] }

type listingViewSet struct{ ModelViewSet[Listing] }

type writeOnlyViewSet struct {
	ModelViewSet[Product]
	SerializerClass productOnlySerializer
}

// failingCreate fails after its default PerformCreate saved the product and
// linked its tags, so the transaction must undo both.
type failingCreate struct{ ModelViewSet[Product] }

func (v *failingCreate) PerformCreate(r *Request, p *Product) {
	v.ModelViewSet.PerformCreate(r, p)
	Check(errors.New("pq: connection reset by peer"))
}

// panickingCreate panics after saving.
type panickingCreate struct{ ModelViewSet[Product] }

func (v *panickingCreate) PerformCreate(r *Request, p *Product) {
	v.ModelViewSet.PerformCreate(r, p)
	panic("boom: SELECT * FROM shop_secret")
}

// writeHandler returns a router on db with a viewset of each test model.
func writeHandler(t *testing.T, db painless.DB, change func(*Settings)) http.Handler {
	t.Helper()
	s := Settings{}
	if change != nil {
		change(&s)
	}
	log, _ := testLogger()
	s.Logger = log
	r := NewRouter(db, "/api", s)
	r.Register("products", &productViewSet{})
	r.Register("categories", &categoryViewSet{})
	r.Register("samples", &sampleViewSet{})
	r.Register("order-items", &orderItemViewSet{})
	r.Register("listings", &listingViewSet{})
	r.Register("write-only", &writeOnlyViewSet{})
	r.Register("failing", &failingCreate{})
	r.Register("panicking", &panickingCreate{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// fixture saves a category and two tags, and fills their ids into JSON.
type fixture struct {
	db            painless.DB
	h             http.Handler
	lamps, chairs int64
	red, blue     int64
	replacer      *strings.Replacer
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := testDB(t)
	fx := &fixture{db: db, h: writeHandler(t, db, nil)}
	fx.lamps = save(t, db, &Category{Name: "Lamps"}).ID
	fx.chairs = save(t, db, &Category{Name: "Chairs"}).ID
	fx.red = save(t, db, &Tag{Name: "red"}).ID
	fx.blue = save(t, db, &Tag{Name: "blue"}).ID
	fx.replacer = strings.NewReplacer("$lamps", fmt.Sprint(fx.lamps), "$chairs", fmt.Sprint(fx.chairs),
		"$red", fmt.Sprint(fx.red), "$blue", fmt.Sprint(fx.blue))
	return fx
}

func (fx *fixture) do(method, path, body string) *httptest.ResponseRecorder {
	return do(fx.h, method, fx.replacer.Replace(path), fx.replacer.Replace(body))
}

func (fx *fixture) fill(s string) string { return fx.replacer.Replace(s) }

// count returns the rows of a table.
func count(t *testing.T, db painless.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// createProduct posts a product and returns its id.
func (fx *fixture) createProduct(t *testing.T, body string) int64 {
	t.Helper()
	rec := fx.do("POST", "/api/products/", body)
	if rec.Code != 201 {
		t.Fatalf("POST %s: %d %s", body, rec.Code, rec.Body)
	}
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT max(id) FROM shop_product").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// productJSON is the representation of a product the tests create, with
// created_at and updated_at left out: they are the time of the request.
func productJSON(id int64, title, body string, price float64, stock int, inStock bool, category int64, tags string) string {
	return fmt.Sprintf(`{"id":%d,"title":%q,"slug":"","body":%q,"price":%v,"stock":%d,"in_stock":%v,`+
		`"published_at":null,"display_title":null,"category":%d,"tags":%s}`,
		id, title, body, price, stock, inStock, category, tags)
}

// withoutTimes removes created_at and updated_at from a product's JSON, and
// checks that they are datetimes as DRF prints them.
func withoutTimes(t *testing.T, body []byte) []byte {
	t.Helper()
	s := string(body)
	for _, key := range []string{"created_at", "updated_at"} {
		start := strings.Index(s, `,"`+key+`":"`)
		if start < 0 {
			t.Fatalf("no %s in %s", key, s)
		}
		end := start + len(`,"`+key+`":"`)
		stop := strings.IndexByte(s[end:], '"')
		value := s[end : end+stop]
		if !strings.HasSuffix(value, "Z") || len(value) < 20 {
			t.Errorf("%s %q; want an ISO 8601 UTC datetime", key, value)
		}
		s = s[:start] + s[end+stop+1:]
	}
	return []byte(s)
}

func TestCreateRetrieveUpdateDestroy(t *testing.T) {
	fx := newFixture(t)
	rec := fx.do("POST", "/api/products/", `{"title": "Desk Lamp", "stock": 5, "in_stock": true, "category": $lamps,
		"tags": [$blue, $red, $red], "id": 99, "created_at": "2001-01-01T00:00:00Z"}`)
	if rec.Code != 201 {
		t.Fatalf("POST: %d %s; want 201", rec.Code, rec.Body)
	}
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_product WHERE title = 'Desk Lamp'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == 99 {
		t.Error("the id sent was used; want it ignored, as id is read-only")
	}
	tags := fmt.Sprintf("[%d,%d]", fx.red, fx.blue)
	assertJSON(t, withoutTimes(t, rec.Body.Bytes()), productJSON(id, "Desk Lamp", "", 0, 5, true, fx.lamps, tags))
	if strings.Contains(rec.Body.String(), "2001-01-01") {
		t.Errorf("created_at sent was stored: %s", rec.Body)
	}
	if n := count(t, fx.db, "shop_product_tags"); n != 2 {
		t.Errorf("%d tag links; want 2, the duplicate stored once", n)
	}
	path := fmt.Sprintf("/api/products/%d/", id)
	assertJSON(t, withoutTimes(t, fx.do("GET", path, "").Body.Bytes()), productJSON(id, "Desk Lamp", "", 0, 5, true, fx.lamps, tags))

	// PUT replaces every field; required ones must be sent.
	rec = fx.do("PUT", path, `{"title": "Desk Lamp", "stock": 2, "in_stock": false, "category": $chairs, "body": "new", "tags": [$blue]}`)
	if rec.Code != 200 {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	assertJSON(t, withoutTimes(t, rec.Body.Bytes()), productJSON(id, "Desk Lamp", "new", 0, 2, false, fx.chairs, fmt.Sprintf("[%d]", fx.blue)))
	expect(t, fx.do("PUT", path, `{"stock": 2, "in_stock": false, "category": $chairs}`), 400,
		`{"title": ["This field is required."]}`)

	// PATCH changes only what is sent.
	rec = fx.do("PATCH", path, `{"price": "12.5"}`)
	if rec.Code != 200 {
		t.Fatalf("PATCH: %d %s", rec.Code, rec.Body)
	}
	assertJSON(t, withoutTimes(t, rec.Body.Bytes()), productJSON(id, "Desk Lamp", "new", 12.5, 2, false, fx.chairs, fmt.Sprintf("[%d]", fx.blue)))
	before := fx.do("GET", path, "").Body.String()
	rec = fx.do("PATCH", path, `{}`)
	if rec.Code != 200 {
		t.Fatalf("PATCH {}: %d %s", rec.Code, rec.Body)
	}
	assertJSON(t, withoutTimes(t, rec.Body.Bytes()), string(withoutTimes(t, []byte(before))))
	rec = fx.do("PATCH", path, `{"tags": []}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"tags":[]`) || count(t, fx.db, "shop_product_tags") != 0 {
		t.Errorf("PATCH tags []: %d %s; want 200 and the links cleared", rec.Code, rec.Body)
	}

	rec = fx.do("DELETE", path, "")
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Errorf("DELETE: %d with body %q; want 204 and no body", rec.Code, rec.Body)
	}
	expect(t, fx.do("GET", path, ""), 404, `{"detail": "No Product matches the given query."}`)
	expect(t, fx.do("DELETE", path, ""), 404, `{"detail": "No Product matches the given query."}`)
}

func TestPutToMissingObject(t *testing.T) {
	fx := newFixture(t)
	expect(t, fx.do("PUT", "/api/products/12345/", `{"title": "Ghost", "stock": 1, "in_stock": true, "category": $lamps}`),
		404, `{"detail": "No Product matches the given query."}`)
	expect(t, fx.do("PATCH", "/api/products/12345/", `{"title": "Ghost"}`), 404, `{"detail": "No Product matches the given query."}`)
	if n := count(t, fx.db, "shop_product"); n != 0 {
		t.Errorf("%d products; want none created", n)
	}
}

func TestWritesWithoutTrailingSlashAndWithLookupField(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	flat := writeHandler(t, db, func(s *Settings) { s.NoTrailingSlash = true })
	body := fmt.Sprintf(`{"title": "Desk Lamp", "slug": "desk-lamp", "stock": 1, "in_stock": true, "category": %d}`, lamps.ID)
	if rec := do(flat, "POST", "/api/products", body); rec.Code != 201 {
		t.Fatalf("POST /api/products: %d %s", rec.Code, rec.Body)
	}
	r := NewRouter(db, "/api", Settings{})
	r.Register("products", &slugViewSet{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(h, "PATCH", "/api/products/desk-lamp/", `{"stock": 7}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"stock":7`) {
		t.Errorf("PATCH by slug: %d %s; want 200 with stock 7", rec.Code, rec.Body)
	}
	if rec := do(h, "DELETE", "/api/products/desk-lamp/", ""); rec.Code != 204 {
		t.Errorf("DELETE by slug: %d %s; want 204", rec.Code, rec.Body)
	}
}

func TestEveryTypeRoundTrip(t *testing.T) {
	fx := newFixture(t)
	rec := fx.do("POST", "/api/samples/", `{
		"label": "Fish & <Chips>", "notes": "café", "big": 1099511627776, "int": -7, "medium": 2147483647,
		"small": -32768, "double": 12.5, "real": 0.1, "flag": true, "at": "2026-01-02T03:04:05Z", "day": "2026-01-02",
		"label_ptr": null, "notes_ptr": "x", "int_ptr": 0, "small_ptr": 3, "double_ptr": 10,
		"flag_ptr": false, "at_ptr": "2026-01-02T03:04:05.000123Z", "day_ptr": null, "category": $lamps, "parent": null, "tags": []}`)
	if rec.Code != 201 {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body)
	}
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_sample").Scan(&id); err != nil {
		t.Fatal(err)
	}
	want := fx.fill(fmt.Sprintf(`{"id":%d,"label":"Fish & <Chips>","notes":"café","big":1099511627776,"int":-7,`+
		`"medium":2147483647,"small":-32768,"double":12.5,"real":0.1,"flag":true,"at":"2026-01-02T03:04:05Z",`+
		`"day":"2026-01-02","label_ptr":null,"notes_ptr":"x","big_ptr":null,"int_ptr":0,"medium_ptr":null,"small_ptr":3,`+
		`"double_ptr":10,"real_ptr":null,"flag_ptr":false,"at_ptr":"2026-01-02T03:04:05.000123Z",`+
		`"day_ptr":null,"category":$lamps,"parent":null,"tags":[]}`, id))
	if rec.Body.String() != want {
		t.Errorf("POST response\n  %s\nwant\n  %s", rec.Body, want)
	}
	if got := fx.do("GET", fmt.Sprintf("/api/samples/%d/", id), "").Body.String(); got != want {
		t.Errorf("GET\n  %s\nwant\n  %s", got, want)
	}
	var nulls int
	if err := fx.db.QueryRow(context.Background(), `SELECT count(*) FROM shop_sample
		WHERE label_ptr IS NULL AND big_ptr IS NULL AND parent_id IS NULL AND day_ptr IS NULL AND int_ptr = 0`).Scan(&nulls); err != nil || nulls != 1 {
		t.Errorf("NULLs stored: %d, %v; want label_ptr, big_ptr, day_ptr and parent NULL, and int_ptr 0", nulls, err)
	}
}

func TestWriteOnlyAndReadOnlyFields(t *testing.T) {
	fx := newFixture(t)
	rec := fx.do("POST", "/api/write-only/", `{"title": "Desk Lamp", "stock": 4, "body": "secret", "in_stock": false, "category": $lamps}`)
	if rec.Code != 201 {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body)
	}
	for _, hidden := range []string{`"stock"`, `"body"`} {
		if strings.Contains(rec.Body.String(), hidden) {
			t.Errorf("write-only %s is in the output: %s", hidden, rec.Body)
		}
	}
	var stock int
	var body string
	var inStock bool
	if err := fx.db.QueryRow(context.Background(), "SELECT stock, body, in_stock FROM shop_product").Scan(&stock, &body, &inStock); err != nil {
		t.Fatal(err)
	}
	if stock != 4 || body != "secret" || inStock {
		t.Errorf("stored stock %d, body %q, in_stock %v; want 4, secret, and false: in_stock is read-only, so the model's zero value", stock, body, inStock)
	}
}

func TestRequestBodyErrors(t *testing.T) {
	fx := newFixture(t)
	send := func(method, path, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://example.com"+fx.fill(path), strings.NewReader(fx.fill(body)))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		rec := httptest.NewRecorder()
		fx.h.ServeHTTP(rec, req)
		return rec
	}
	expect(t, send("POST", "/api/products/", "application/json", ""), 400, `{"non_field_errors": ["No data provided"]}`)
	expect(t, send("POST", "/api/products/", "application/json", "[]"), 400,
		`{"non_field_errors": ["Invalid data. Expected a dictionary, but got list."]}`)
	expect(t, send("POST", "/api/products/", "text/plain", "title=Lamp"), 415,
		`{"detail": "Unsupported media type \"text/plain\" in request."}`)
	// The value is shown as sent, as DRF formats it, not escaped again.
	expect(t, send("POST", "/api/products/", `text/plain; charset="utf-8"`, "title=Lamp"), 415,
		`{"detail": "Unsupported media type \"text/plain; charset=\"utf-8\"\" in request."}`)
	rec := send("POST", "/api/products/", "application/json", `{"title":`)
	if rec.Code != 400 || !strings.HasPrefix(rec.Body.String(), `{"detail":"JSON parse error - `) {
		t.Errorf("malformed JSON: %d %s; want 400 with a JSON parse error detail", rec.Code, rec.Body)
	}
	rec = send("POST", "/api/products/", "application/json; charset=utf-8",
		`{"title": "Lamp", "stock": 1, "in_stock": true, "category": $lamps}`)
	if rec.Code != 201 {
		t.Errorf("charset=utf-8: %d %s; want 201", rec.Code, rec.Body)
	}
	id := fmt.Sprint(fx.createProduct(t, `{"title": "Chair", "stock": 1, "in_stock": true, "category": $chairs}`))
	expect(t, send("PATCH", "/api/products/"+id+"/", "application/json", ""), 400, `{"non_field_errors": ["No data provided"]}`)
	expect(t, send("PUT", "/api/products/"+id+"/", "text/plain", "x"), 415,
		`{"detail": "Unsupported media type \"text/plain\" in request."}`)
}

func TestUniqueChecks(t *testing.T) {
	fx := newFixture(t)
	fx.createProduct(t, `{"title": "Desk Lamp", "display_title": "The lamp", "stock": 1, "in_stock": true, "category": $lamps}`)
	expect(t, fx.do("POST", "/api/products/", `{"title": "Desk Lamp", "stock": 1, "in_stock": true, "category": $lamps}`),
		400, `{"title": ["product with this title already exists."]}`)
	expect(t, fx.do("POST", "/api/products/", `{"title": "Other", "display_title": "The lamp", "stock": 1, "in_stock": true, "category": $lamps}`),
		400, `{"display_title": ["product with this product title already exists."]}`)
	expect(t, fx.do("POST", "/api/products/", `{"title": "Desk Lamp", "stock": "x", "in_stock": true, "category": $lamps}`),
		400, `{"title": ["product with this title already exists."], "stock": ["A valid integer is required."]}`)
	// Exact comparison, as Django's: another case is another title.
	if rec := fx.do("POST", "/api/products/", `{"title": "desk lamp", "stock": 1, "in_stock": true, "category": $lamps}`); rec.Code != 201 {
		t.Errorf("a title differing in case: %d %s; want 201", rec.Code, rec.Body)
	}
	// NULLs never collide.
	for _, title := range []string{"A", "B"} {
		if rec := fx.do("POST", "/api/products/", `{"title": "`+title+`", "display_title": null, "stock": 1, "in_stock": true, "category": $lamps}`); rec.Code != 201 {
			t.Errorf("display_title null: %d %s; want 201", rec.Code, rec.Body)
		}
	}

	// An update keeping its own unique title is fine; taking another's is not.
	var id int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_product WHERE title = 'Desk Lamp'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/products/%d/", id)
	if rec := fx.do("PUT", path, `{"title": "Desk Lamp", "display_title": "The lamp", "stock": 9, "in_stock": true, "category": $lamps}`); rec.Code != 200 {
		t.Errorf("PUT keeping its title: %d %s; want 200", rec.Code, rec.Body)
	}
	expect(t, fx.do("PATCH", path, `{"title": "A"}`), 400, `{"title": ["product with this title already exists."]}`)

	if rec := fx.do("POST", "/api/order-items/", `{"code": "X1"}`); rec.Code != 201 {
		t.Fatalf("POST order item: %d %s", rec.Code, rec.Body)
	}
	expect(t, fx.do("POST", "/api/order-items/", `{"code": "X1", "quantity": 2}`), 400,
		`{"code": ["order item with this code already exists."]}`)

	if rec := fx.do("POST", "/api/listings/", `{"title": "Lamp", "category": $lamps}`); rec.Code != 201 {
		t.Fatalf("POST listing: %d %s", rec.Code, rec.Body)
	}
	if rec := fx.do("POST", "/api/listings/", `{"title": "Lamp", "category": $chairs}`); rec.Code != 201 {
		t.Errorf("same title in another category: %d %s; want 201", rec.Code, rec.Body)
	}
	expect(t, fx.do("POST", "/api/listings/", `{"title": "Lamp", "category": $lamps}`), 400,
		`{"non_field_errors": ["The fields category, title must make a unique set."]}`)
	var listing int64
	if err := fx.db.QueryRow(context.Background(), "SELECT id FROM shop_listing WHERE category_id = $1", fx.chairs).Scan(&listing); err != nil {
		t.Fatal(err)
	}
	expect(t, fx.do("PATCH", fmt.Sprintf("/api/listings/%d/", listing), `{"category": $lamps}`), 400,
		`{"non_field_errors": ["The fields category, title must make a unique set."]}`)
}

func TestConcurrentCreatesOfOneTitle(t *testing.T) {
	fx := newFixture(t)
	const n = 8
	codes := make([]int, n)
	bodies := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			rec := fx.do("POST", "/api/products/", `{"title": "Desk Lamp", "stock": 1, "in_stock": true, "category": $lamps}`)
			codes[i], bodies[i] = rec.Code, rec.Body.String()
		})
	}
	wg.Wait()
	created := 0
	for i, code := range codes {
		switch code {
		case 201:
			created++
		case 400:
			assertJSON(t, []byte(bodies[i]), `{"title": ["product with this title already exists."]}`)
		default:
			t.Errorf("request %d: %d %s; want 201 or 400, never a 500", i, code, bodies[i])
		}
	}
	if created != 1 || count(t, fx.db, "shop_product") != 1 {
		t.Errorf("%d created, %d rows; want exactly one", created, count(t, fx.db, "shop_product"))
	}
}

func TestUniqueRaceCaughtByPostgres(t *testing.T) {
	fx := newFixture(t)
	ctx := context.Background()
	// Another transaction inserts the title and holds it uncommitted, so the
	// request's check before saving can't see it and its INSERT waits for
	// the unique index.
	tx, err := fx.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO shop_product (title, slug, body, price, stock, in_stock, created_at, updated_at, category_id)
		VALUES ('Desk Lamp', '', '', 0, 1, true, now(), now(), $1)`, fx.lamps); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- fx.do("POST", "/api/products/", `{"title": "Desk Lamp", "stock": 1, "in_stock": true, "category": $lamps}`)
	}()
	waitForLock(t, fx.db)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, <-done, 400, `{"title": ["product with this title already exists."]}`)
}

// waitForLock waits until a session of db waits for a lock, as the
// request's INSERT does behind the uncommitted row.
func waitForLock(t *testing.T, db painless.DB) {
	t.Helper()
	for range 500 {
		var waiting bool
		err := db.QueryRow(context.Background(),
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database())`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the request never waited for the uncommitted row")
}

func TestUniqueRaceIsA400(t *testing.T) {
	product, err := painless.Info[Product]()
	if err != nil {
		t.Fatal(err)
	}
	listing, err := painless.Info[Listing]()
	if err != nil {
		t.Fatal(err)
	}
	violation := func(table string, fields ...string) error {
		return fmt.Errorf("saving: %w", &painless.IntegrityError{
			Table: table, Fields: fields, Err: &pgconn.PgError{Code: "23505", TableName: table}})
	}
	plain := errors.New("connection reset")
	foreignKey := &painless.IntegrityError{Table: "shop_product", Fields: []string{"category"},
		Err: &pgconn.PgError{Code: "23503", TableName: "shop_product"}}
	tests := []struct {
		info   *painless.ModelInfo
		err    error
		status int
		body   string
	}{
		{product, violation("shop_product", "title"), 400, `{"title": ["product with this title already exists."]}`},
		{product, violation("shop_product", "display_title"), 400, `{"display_title": ["product with this product title already exists."]}`},
		{listing, violation("shop_listing", "title", "category"), 400,
			`{"non_field_errors": ["The fields category, title must make a unique set."]}`},
		{product, violation("shop_category", "name"), 500, `{"detail": "A server error occurred."}`},
		{product, foreignKey, 500, `{"detail": "A server error occurred."}`},
		{product, plain, 500, `{"detail": "A server error occurred."}`},
	}
	for _, tt := range tests {
		r := &resource[Product]{info: tt.info}
		status, body := errorBody(t, r.uniqueError(tt.err))
		if status != tt.status {
			t.Errorf("%v: status %d; want %d", tt.err, status, tt.status)
		}
		assertJSON(t, body, tt.body)
	}
}

func TestProtectedDelete(t *testing.T) {
	fx := newFixture(t)
	fx.createProduct(t, `{"title": "Desk Lamp", "stock": 1, "in_stock": true, "category": $lamps}`)
	expect(t, fx.do("DELETE", "/api/categories/$lamps/", ""), 409, `{"detail": "Cannot delete: other objects still refer to it."}`)
	if n := count(t, fx.db, "shop_category"); n != 2 {
		t.Errorf("%d categories; want both still there", n)
	}
	if rec := fx.do("DELETE", "/api/categories/$chairs/", ""); rec.Code != 204 {
		t.Errorf("DELETE an unreferenced category: %d %s; want 204", rec.Code, rec.Body)
	}
}

func TestFailingHookLeavesNothingSaved(t *testing.T) {
	fx := newFixture(t)
	for _, prefix := range []string{"failing", "panicking"} {
		rec := fx.do("POST", "/api/"+prefix+"/", `{"title": "Desk Lamp", "stock": 1, "in_stock": true, "category": $lamps, "tags": [$red, $blue]}`)
		if rec.Body.String() != `{"detail":"A server error occurred."}` || rec.Code != 500 {
			t.Errorf("%s: %d %s; want 500 with only the generic detail", prefix, rec.Code, rec.Body)
		}
		if p, l := count(t, fx.db, "shop_product"), count(t, fx.db, "shop_product_tags"); p != 0 || l != 0 {
			t.Errorf("%s: %d products and %d tag links; want none: the transaction is rolled back", prefix, p, l)
		}
	}
}

func TestServerErrorsAreLogged(t *testing.T) {
	db := testDB(t)
	lamps := save(t, db, &Category{Name: "Lamps"})
	log, logged := testLogger()
	r := NewRouter(db, "/api", Settings{Logger: log})
	r.Register("panicking", &panickingCreate{})
	h, err := r.Handler()
	if err != nil {
		t.Fatal(err)
	}
	do(h, "POST", "/api/panicking/", fmt.Sprintf(`{"title": "Lamp", "stock": 1, "in_stock": true, "category": %d}`, lamps.ID))
	if !strings.Contains(logged.String(), "boom: SELECT * FROM shop_secret") || !strings.Contains(logged.String(), "stack=") {
		t.Errorf("log %q; want the panic and its stack", logged)
	}
}

func TestVerboseName(t *testing.T) {
	for name, want := range map[string]string{"Product": "product", "OrderItem": "order item", "HTTPServer": "http server",
		"URL": "url", "MyURLField": "my url field", "Item2Go": "item2 go"} {
		if got := verboseName(name); got != want {
			t.Errorf("verboseName(%q) = %q; want %q", name, got, want)
		}
	}
}
