// Package pgtest gives each test package a fresh Postgres database.
//
// The server comes from the PAINLESS_TEST_POSTGRES environment variable (a
// postgres:// URL of a role allowed to create databases) or, when that is not
// set, from a throwaway container started with the docker command and always
// removed afterwards. When neither is available, database tests skip with a
// message saying how to enable them.
//
// A test package opts in from its TestMain:
//
//	func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
//
// and its database tests call URL. Nothing starts until the first call to URL,
// so running only the package's unit tests needs no database.
package pgtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// EnvURL names the environment variable that points the tests at an existing
// Postgres server instead of a Docker container.
const EnvURL = "PAINLESS_TEST_POSTGRES"

// image is the container image used when EnvURL is not set.
const image = "postgres:18"

const (
	startTimeout   = 5 * time.Minute // covers pulling the image the first time
	connectTimeout = 2 * time.Second
	cleanupTimeout = time.Minute
)

// server is the database a test package runs against.
type server struct {
	adminURL    string // a maintenance database on the server, used to create and drop
	dbName      string
	url         string
	containerID string // empty when the server came from EnvURL
}

var (
	mainStarted bool
	once        sync.Once
	srv         *server
	skipReason  string
	startErr    error
)

// Main runs the test package's tests and then drops its database and removes
// its container, if the tests started one. Call it from TestMain and pass its
// result to os.Exit.
func Main(m *testing.M) int {
	mainStarted = true
	code := m.Run()
	if err := shutdown(); err != nil {
		fmt.Fprintf(os.Stderr, "pgtest: cleanup failed: %v\n", err)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// URL returns the postgres:// URL of this test package's fresh database,
// starting the server on first use. It skips the test with a message when no
// server is available, and fails it when one is configured but cannot be used.
func URL(tb testing.TB) string {
	tb.Helper()
	if !mainStarted {
		tb.Fatal("pgtest: TestMain must call pgtest.Main so the database is cleaned up")
	}
	once.Do(start)
	if skipReason != "" {
		tb.Skip(skipReason)
	}
	if startErr != nil {
		tb.Fatal(startErr)
	}
	return srv.url
}

func start() {
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()

	envURL := os.Getenv(EnvURL)
	var dockerErr error
	if envURL == "" {
		dockerErr = checkDocker(ctx)
	}
	if skipReason = skipMessage(envURL, dockerErr); skipReason != "" {
		return
	}

	s := &server{adminURL: envURL}
	if envURL == "" {
		id, adminURL, err := startContainer(ctx)
		if err != nil {
			startErr = err
			return
		}
		s.containerID, s.adminURL = id, adminURL
	}
	s.dbName = databaseName(filepath.Base(os.Args[0]))
	dbURL, err := withDatabase(s.adminURL, s.dbName)
	if err == nil {
		err = createDatabase(ctx, s.adminURL, s.dbName)
	}
	if err != nil {
		startErr = errors.Join(err, removeContainer(s.containerID))
		return
	}
	s.url = dbURL
	srv = s
}

// skipMessage says why database tests must skip, or returns "" when they can
// run because a URL is configured or Docker works.
func skipMessage(envURL string, dockerErr error) string {
	if envURL != "" || dockerErr == nil {
		return ""
	}
	return fmt.Sprintf("pgtest: database tests skipped: set %s to a Postgres URL, "+
		"or install and start Docker (%v)", EnvURL, dockerErr)
}

func checkDocker(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return err
	}
	_, err := docker(ctx, "info", "--format", "{{.ServerVersion}}")
	return err
}

// startContainer runs a Postgres container on a free local port and waits
// until it accepts connections. It returns the container id and a URL for the
// server's postgres database.
func startContainer(ctx context.Context) (id, adminURL string, err error) {
	password := rand.Text()
	id, err = docker(ctx, "run", "--detach", "--rm",
		"--label", "painless-test=1",
		"--env", "POSTGRES_PASSWORD="+password,
		"--publish", "127.0.0.1::5432",
		image,
		// Durability is pointless for a throwaway database; this makes tests faster.
		"-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off")
	if err != nil {
		return "", "", err
	}
	adminURL, err = containerURL(ctx, id, password)
	if err == nil {
		err = waitReady(ctx, adminURL)
	}
	if err != nil {
		return "", "", errors.Join(err, removeContainer(id))
	}
	return id, adminURL, nil
}

func containerURL(ctx context.Context, id, password string) (string, error) {
	out, err := docker(ctx, "port", id, "5432/tcp")
	if err != nil {
		return "", err
	}
	// One line per published address, such as "127.0.0.1:49153".
	hostPort, _, _ := strings.Cut(out, "\n")
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		return "", fmt.Errorf("docker port printed %q: %w", out, err)
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword("postgres", password),
		Host:     hostPort,
		Path:     "/postgres",
		RawQuery: "sslmode=disable",
	}
	return u.String(), nil
}

// waitReady retries until the server answers a query. The image's start-up
// script runs a temporary server without TCP first, so a successful query
// means the real server is up.
func waitReady(ctx context.Context, adminURL string) error {
	for {
		err := ping(ctx, adminURL)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("postgres container did not become ready: %w", err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func ping(ctx context.Context, connURL string) error {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.Connect(ctx, connURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	return conn.Ping(ctx)
}

// databaseName builds a unique database name from the test binary's name,
// such as painless_test_pgtest_k3j9x2m4qa.
func databaseName(binary string) string {
	pkg := strings.ToLower(strings.TrimSuffix(binary, ".test"))
	pkg = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return '_'
	}, pkg)
	if len(pkg) > 20 {
		pkg = pkg[:20]
	}
	return "painless_test_" + pkg + "_" + strings.ToLower(rand.Text()[:10])
}

// withDatabase returns serverURL with its database replaced by name.
func withDatabase(serverURL, name string) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return "", fmt.Errorf("%s must be a URL like postgres://user:password@localhost:5432/postgres", EnvURL)
	}
	u.Path = "/" + name
	u.RawPath = ""
	return u.String(), nil
}

func createDatabase(ctx context.Context, adminURL, name string) error {
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("connect to test postgres: %w", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return fmt.Errorf("create test database %s: %w", name, err)
	}
	return nil
}

func dropDatabase(ctx context.Context, adminURL, name string) error {
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return fmt.Errorf("connect to test postgres: %w", err)
	}
	defer conn.Close(ctx)
	// FORCE ends sessions a test left open, which would otherwise block the drop.
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		return fmt.Errorf("drop test database %s: %w", name, err)
	}
	return nil
}

func shutdown() error {
	if srv == nil {
		return nil
	}
	if srv.containerID != "" {
		// Removing the container removes its databases too.
		return removeContainer(srv.containerID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	return dropDatabase(ctx, srv.adminURL, srv.dbName)
}

func removeContainer(id string) error {
	if id == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	_, err := docker(ctx, "rm", "--force", "--volumes", id)
	return err
}

// docker runs the docker command and returns its trimmed output. Errors
// include what docker printed on stderr.
func docker(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
