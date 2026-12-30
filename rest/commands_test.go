package rest

import (
	"context"
	"errors"
	"go/format"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/migrate"
)

// syncBuffer is output that a command writes while the test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// command returns the command called name from Commands.
func command(t *testing.T, urls URLConf, name string) painless.Command {
	t.Helper()
	for _, c := range Commands(urls, Settings{}) {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("Commands has no %s", name)
	return painless.Command{}
}

// commandEnv returns an environment with databaseURL as DATABASE_URL.
func commandEnv(stdout io.Writer, dir, databaseURL string, migrations *migrate.Registry) painless.CommandEnv {
	return painless.CommandEnv{
		Stdin: strings.NewReader(""), Stdout: stdout, Stderr: io.Discard, Dir: dir, Migrations: migrations,
		Getenv: func(key string) string {
			if key == painless.DatabaseURLEnv {
				return databaseURL
			}
			return ""
		},
	}
}

var startedPattern = regexp.MustCompile(`Starting development server at http://([^/]+)/\nQuit the server with CONTROL-C.\n$`)

// startServer runs runserver with args until the test ends, and returns its
// output once it is serving and the host:port it printed.
func startServer(t *testing.T, urls URLConf, env painless.CommandEnv, out *syncBuffer, args ...string) (stdout, addr string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- command(t, urls, "runserver").Run(ctx, env, args) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("runserver returned %v after being interrupted; want nil", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("runserver did not stop after being interrupted")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m := startedPattern.FindStringSubmatch(out.String()); m != nil {
			return out.String(), m[1]
		}
		select {
		case err := <-done:
			t.Fatalf("runserver returned %v before serving; output %q", err, out.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("runserver did not start; output %q", out.String())
	return "", ""
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestRunserverServesTheURLPatterns(t *testing.T) {
	db := testDB(t)
	save(t, db, &Tag{Name: "red"})
	urls := URLPatterns(Include("api/", catalogURLs), Include("api/", blogURLs))
	out := &syncBuffer{}
	stdout, addr := startServer(t, urls, commandEnv(out, t.TempDir(), db.Config().ConnString(), initialMigrations(t)), out, "127.0.0.1:0")

	want := "Performing system checks...\n\nSystem check identified no issues (0 silenced).\n" +
		"Starting development server at http://" + addr + "/\nQuit the server with CONTROL-C.\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") || addr == "127.0.0.1:0" {
		t.Errorf("address %q; want 127.0.0.1 and the port it listens on", addr)
	}
	status, body := get(t, "http://"+addr+"/api/")
	if status != http.StatusOK {
		t.Fatalf("GET /api/: status %d, body %s", status, body)
	}
	assertJSON(t, []byte(body), `{"products": "http://`+addr+`/api/products/", "posts": "http://`+addr+`/api/posts/"}`)
	if status, body := get(t, "http://"+addr+"/api/posts/"); status != http.StatusOK || !strings.Contains(body, `"name":"red"`) {
		t.Errorf("GET /api/posts/: status %d, body %s; want 200 with the tag", status, body)
	}
}

func TestRunserverWarnsAboutUnappliedMigrations(t *testing.T) {
	db := testDB(t)
	migrations := initialMigrations(t)
	migrations.Register("catalog", migrate.Migration{Name: "0001_initial"})
	out := &syncBuffer{}
	stdout, addr := startServer(t, URLPatterns(Include("api/", catalogURLs)), commandEnv(out, t.TempDir(), db.Config().ConnString(), migrations), out, "127.0.0.1:0")
	want := "Performing system checks...\n\nSystem check identified no issues (0 silenced).\n" +
		"\nYou have 1 unapplied migration(s). Your project may not work properly until you apply the migrations for app(s): catalog.\n" +
		"Run 'go run ./cmd/manage migrate' to apply them.\n" +
		"Starting development server at http://" + addr + "/\nQuit the server with CONTROL-C.\n"
	if stdout != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", stdout, want)
	}
}

func TestRunserverListensOnTheAddressGiven(t *testing.T) {
	db := testDB(t)
	out := &syncBuffer{}
	_, addr := startServer(t, URLPatterns(Include("api/", catalogURLs)), commandEnv(out, t.TempDir(), db.Config().ConnString(), initialMigrations(t)), out, "0.0.0.0:0")
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "0.0.0.0" {
		t.Fatalf("printed address %q; want 0.0.0.0 and its port", addr)
	}
	if status, _ := get(t, "http://127.0.0.1:"+port+"/api/products/"); status != http.StatusOK {
		t.Errorf("GET /api/products/ on 0.0.0.0's port: status %d", status)
	}

	for arg, want := range map[string]string{
		"9000":         "127.0.0.1:9000",
		"0.0.0.0:9000": "0.0.0.0:9000",
		"[::1]:8000":   "[::1]:8000",
	} {
		if got, err := listenAddr(arg); err != nil || got != want {
			t.Errorf("listenAddr(%q) = %q, %v; want %q", arg, got, err, want)
		}
	}
	for _, arg := range []string{"abc", ":8000", "127.0.0.1:x", "127.0.0.1"} {
		want := `CommandError: "` + arg + `" is not a valid port number or address:port pair.`
		if _, err := listenAddr(arg); err == nil || err.Error() != want {
			t.Errorf("listenAddr(%q): error %v; want %s", arg, err, want)
		}
	}
}

func TestRunserverRefuses(t *testing.T) {
	db := testDB(t)
	url := db.Config().ConnString()
	run := func(urls URLConf, databaseURL string, args ...string) (string, error) {
		var out strings.Builder
		err := command(t, urls, "runserver").Run(context.Background(), commandEnv(&out, t.TempDir(), databaseURL, initialMigrations(t)), args)
		return out.String(), err
	}
	catalog := URLPatterns(Include("api/", catalogURLs))

	misconfigured := URLPatterns(Include("api/", func(router *Router) { router.Register("misspelled", &misspelledViewSet{}) }))
	stdout, err := run(misconfigured, url, "127.0.0.1:0")
	want := `SystemCheckError: System check identified some issues:

ERRORS:
misspelledViewSet.Getqueryset: looks like a misspelling of GetQueryset
misspelledViewSet.PerfromCreate: looks like a misspelling of PerformCreate

System check identified 2 issues (0 silenced).`
	if err == nil || err.Error() != want || stdout != "Performing system checks...\n\n" {
		t.Errorf("misconfigured: stdout %q, error:\n%v\nwant the system checks line and:\n%s", stdout, err, want)
	}

	stdout, err = run(catalog, "", "127.0.0.1:0")
	if err == nil || err.Error() != "DATABASE_URL is not set: set it to your database's postgres:// URL" || stdout != "" {
		t.Errorf("without DATABASE_URL: stdout %q, error %v", stdout, err)
	}

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := taken.Close(); err != nil {
			t.Error(err)
		}
	}()
	stdout, err = run(catalog, url, taken.Addr().String())
	if err == nil || err.Error() != "Error: That port is already in use." || strings.Contains(stdout, "Starting development server") {
		t.Errorf("port in use: stdout %q, error %v; want Django's error without starting", stdout, err)
	}

	var usage painless.UsageError
	if _, err := run(catalog, url, "a", "b"); !errors.As(err, &usage) {
		t.Errorf("two arguments: error %v; want a UsageError", err)
	}
}

// newModule writes a Go module using this repository through a replace
// directive, as a user's project would, and returns its directory.
func newModule(t *testing.T) string {
	t.Helper()
	repo, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(repo, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	goMod := "module example.com/shop\n\ngo 1.27.3\n\nrequire github.com/Samarthegde/go-painless v0.0.0\n\n" +
		"replace github.com/Samarthegde/go-painless => " + repo + "\n"
	writeFile(t, filepath.Join(dir, "go.mod"), goMod)
	writeFile(t, filepath.Join(dir, "go.sum"), string(sum))
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// goCommand runs the go command in dir without the network, and returns its
// output.
func goCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("the go command is needed to compile the starter files: %v", err)
	}
	cmd := exec.Command(goBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func TestStartappWritesStartersThatCompile(t *testing.T) {
	dir := newModule(t)
	startapp := command(t, URLPatterns(), "startapp")
	var out strings.Builder
	if err := startapp.Run(context.Background(), commandEnv(&out, dir, "", migrate.NewRegistry()), []string{"blog"}); err != nil {
		t.Fatal(err)
	}
	want := `Created the app blog in blog. Import "example.com/shop/blog", then add it to Manage in cmd/manage/main.go:

	painless.App("blog", blog.Models()...),

and to URLPatterns in urls.go:

	rest.Include("api/", blog.URLs),
`
	if out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), want)
	}
	for _, name := range []string{"models.go", "serializers.go", "views.go", "urls.go"} {
		src, err := os.ReadFile(filepath.Join(dir, "blog", name))
		if err != nil {
			t.Fatal(err)
		}
		if formatted, err := format.Source(src); err != nil || string(formatted) != string(src) {
			t.Errorf("blog/%s is not gofmt-clean (%v):\n%s", name, err, src)
		}
	}

	// The project wires the app in with the two printed lines.
	writeFile(t, filepath.Join(dir, "urls.go"), `package shop

import (
	"github.com/Samarthegde/go-painless/rest"

	"example.com/shop/blog"
)

// URLs is the project's URL configuration.
var URLs = rest.URLPatterns(
	rest.Include("api/", blog.URLs),
)
`)
	writeFile(t, filepath.Join(dir, "cmd", "manage", "main.go"), `package main

import (
	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"

	"example.com/shop"
	"example.com/shop/blog"
)

func main() {
	painless.Manage(
		painless.App("blog", blog.Models()...),
		rest.Commands(shop.URLs, rest.Settings{}),
	)
}
`)
	goCommand(t, dir, "vet", "./...")
	bin := filepath.Join(dir, "manage.bin")
	goCommand(t, dir, "build", "-o", bin, "./cmd/manage")
	help, err := exec.Command(bin, "help").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"  runserver [addr]\n", "  startapp <name>\n"} {
		if !strings.Contains(string(help), line) {
			t.Errorf("help lacks %q:\n%s", line, help)
		}
	}
	check := exec.Command(bin, "makemigrations", "--check", "--noinput")
	check.Dir = dir
	if got, err := check.CombinedOutput(); err != nil || string(got) != "No changes detected\n" {
		t.Errorf("makemigrations --check with the new app: %v, output %q", err, got)
	}
}

func TestStartappRefuses(t *testing.T) {
	dir := newModule(t)
	startapp := command(t, URLPatterns(), "startapp")
	run := func(dir string, args ...string) error {
		return startapp.Run(context.Background(), commandEnv(io.Discard, dir, "", migrate.NewRegistry()), args)
	}
	if err := os.Mkdir(filepath.Join(dir, "blog"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, "blog"); err == nil || err.Error() != "CommandError: '"+filepath.Join(dir, "blog")+"' already exists" {
		t.Errorf("existing directory: error %v", err)
	}
	for _, name := range []string{"Blog-2", "func", "2blog"} {
		want := "CommandError: '" + name + "' is not a valid app name. Please make sure the name is a valid identifier."
		if err := run(dir, name); err == nil || err.Error() != want {
			t.Errorf("startapp %s: error %v; want %s", name, err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("startapp %s made a directory", name)
		}
	}
	var usage painless.UsageError
	if err := run(dir); !errors.As(err, &usage) {
		t.Errorf("no name: error %v; want a UsageError", err)
	}
	outside := t.TempDir()
	if err := run(outside, "blog"); err == nil || !strings.HasPrefix(err.Error(), "CommandError: startapp needs a go.mod") {
		t.Errorf("outside a module: error %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "blog")); !errors.Is(err, os.ErrNotExist) {
		t.Error("startapp outside a module made a directory")
	}
}
