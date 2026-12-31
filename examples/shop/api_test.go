package shop_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Samarthegde/go-painless/internal/pgtest"
)

// apiSchemaURL creates a schema of the API test's own, so it doesn't share
// rows with TestShop's demo, and returns a URL whose search_path is it.
func apiSchemaURL(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA shop_api"); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", "shop_api")
	u.RawQuery = q.Encode()
	return u.String()
}

var startedLine = regexp.MustCompile(`^Starting development server at (http://[^/]+)/$`)

// startShop runs the shop's manage.go runserver on a free port until the
// test ends, and returns its base URL.
func startShop(t *testing.T, manage, dbURL string) string {
	t.Helper()
	cmd := exec.Command(manage, "runserver", "127.0.0.1:0")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "DATABASE_URL="+dbURL)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The reader keeps every line runserver prints, until it exits.
	var mu sync.Mutex
	var printed []string
	type start struct{ base, output string }
	started := make(chan start, 1)
	done := make(chan error, 1)
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			mu.Lock()
			printed = append(printed, lines.Text())
			soFar := strings.Join(printed, "\n")
			mu.Unlock()
			if m := startedLine.FindStringSubmatch(lines.Text()); m != nil {
				started <- start{base: m[1], output: soFar}
			}
		}
		done <- lines.Err()
	}()
	output := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(printed, "\n")
	}
	t.Cleanup(func() {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Errorf("interrupting runserver: %v", err)
		}
		if err := <-done; err != nil {
			t.Errorf("reading runserver's output: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Errorf("runserver after CONTROL-C: %v\nstderr:\n%s", err, stderr.String())
		}
	})
	select {
	case s := <-started:
		want := "Performing system checks...\n\nSystem check identified no issues (0 silenced).\n" +
			"Starting development server at " + s.base + "/"
		if s.output != want {
			t.Errorf("runserver printed:\n%s\nwant:\n%s", s.output, want)
		}
		return s.base
	case <-time.After(30 * time.Second):
		t.Fatalf("runserver did not start:\n%s\nstderr:\n%s", output(), stderr.String())
	}
	return ""
}

// call sends a request with an optional JSON body and returns the status
// and the decoded JSON response.
func call(t *testing.T, method, target, body string) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("%s %s: %d, body not a JSON object: %v", method, target, resp.StatusCode, err)
	}
	return resp.StatusCode, out
}

// titles returns the titles in a page of products.
func titles(page map[string]any) []string {
	var out []string
	results, _ := page["results"].([]any)
	for _, r := range results {
		if p, ok := r.(map[string]any); ok {
			out = append(out, fmt.Sprint(p["title"]))
		}
	}
	return out
}

// TestShopAPI runs the shop's API as the README does: migrate, then
// runserver, then requests over HTTP.
func TestShopAPI(t *testing.T) {
	dbURL := apiSchemaURL(t)
	manage := filepath.Join(t.TempDir(), "manage")
	run(t, nil, "go", "build", "-o", manage, "./examples/shop/cmd/manage")
	run(t, []string{"DATABASE_URL=" + dbURL}, manage, "migrate")
	base := startShop(t, manage, dbURL)

	status, root := call(t, "GET", base+"/api/", "")
	if status != 200 || root["products"] != base+"/api/products/" || root["categories"] != base+"/api/categories/" {
		t.Errorf("API root: %d %v", status, root)
	}
	status, books := call(t, "POST", base+"/api/categories/", `{"name": "Books"}`)
	if status != 201 {
		t.Fatalf("POST category: %d %v", status, books)
	}
	ids := map[string]any{}
	for _, p := range []struct {
		title string
		price float64
	}{{"Dune", 9.99}, {"The Hobbit", 12.5}, {"Learning Go", 30}} {
		status, created := call(t, "POST", base+"/api/products/",
			fmt.Sprintf(`{"title": %q, "price": %v, "category": %v}`, p.title, p.price, books["id"]))
		if status != 201 || created["category_name"] != "Books" || created["in_stock"] != true {
			t.Fatalf("POST %s: %d %v", p.title, status, created)
		}
		ids[p.title] = created["id"]
		time.Sleep(10 * time.Millisecond) // distinct created_at, which orders the list
	}

	// Pagination, the Meta ordering (newest first), search and ordering.
	status, page := call(t, "GET", base+"/api/products/", "")
	if status != 200 || page["count"] != 3.0 || page["next"] != nil || strings.Join(titles(page), ", ") != "Learning Go, The Hobbit, Dune" {
		t.Errorf("list: %d count %v next %v titles %q", status, page["count"], page["next"], titles(page))
	}
	if _, page := call(t, "GET", base+"/api/products/?search=hobbit", ""); page["count"] != 1.0 || strings.Join(titles(page), ", ") != "The Hobbit" {
		t.Errorf("search: %v", page)
	}
	if _, page := call(t, "GET", base+"/api/products/?ordering=price", ""); strings.Join(titles(page), ", ") != "Dune, The Hobbit, Learning Go" {
		t.Errorf("ordering by price: %q", titles(page))
	}

	// Validation errors, with DRF's messages.
	status, invalid := call(t, "POST", base+"/api/products/", `{"price": "cheap"}`)
	want := map[string]any{
		"title":    []any{"This field is required."},
		"price":    []any{"A valid number is required."},
		"category": []any{"This field is required."},
	}
	if got, _ := json.Marshal(invalid); status != 400 || !jsonMatches(got, want) {
		t.Errorf("invalid product: %d %s", status, got)
	}
	status, shouting := call(t, "POST", base+"/api/products/", fmt.Sprintf(`{"title": "DUNE", "category": %v}`, books["id"]))
	if got, _ := json.Marshal(shouting); status != 400 || string(got) != `{"title":["Please don't shout."]}` {
		t.Errorf("ValidateTitle: %d %s", status, got)
	}

	// The sold_out action, then a filter that finds it.
	status, sold := call(t, "POST", fmt.Sprintf("%s/api/products/%v/sold_out/", base, ids["Dune"]), "")
	if status != 200 || sold["in_stock"] != false {
		t.Errorf("sold_out: %d %v", status, sold)
	}
	if _, page := call(t, "GET", base+"/api/products/?in_stock=false", ""); page["count"] != 1.0 || strings.Join(titles(page), ", ") != "Dune" {
		t.Errorf("in_stock=false after sold_out: %v", page)
	}

	// A category with products is protected.
	status, refused := call(t, "DELETE", fmt.Sprintf("%s/api/categories/%v/", base, books["id"]), "")
	if status != 409 {
		t.Errorf("DELETE a category in use: %d %v; want 409", status, refused)
	}
}

// jsonMatches reports whether got is the JSON of want.
func jsonMatches(got []byte, want any) bool {
	wantJSON, err := json.Marshal(want)
	if err != nil {
		return false
	}
	var a, b any
	if errors.Join(json.Unmarshal(got, &a), json.Unmarshal(wantJSON, &b)) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}
