package rest

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/migrate"
)

// Commands returns the management commands runserver and startapp, for
// painless.Manage in the project's cmd/manage/main.go:
//
//	painless.Manage(
//	    painless.App("catalog", catalog.Models()...),
//	    rest.Commands(shop.URLs, shop.RestFramework),
//	)
//
// runserver [addr] serves urls with settings on the database at
// DATABASE_URL, at 127.0.0.1:8000 unless addr says otherwise, until
// interrupted. startapp <name> writes a new app's starter files.
func Commands(urls URLConf, settings Settings) painless.Commands {
	return painless.Commands{
		{
			Name: "runserver", Args: "[addr]",
			Help: "Serve the API on $DATABASE_URL at addr, 127.0.0.1:8000 by default.",
			Run: func(ctx context.Context, env painless.CommandEnv, args []string) error {
				return runserver(ctx, env, args, urls, settings)
			},
		},
		{
			Name: "startapp", Args: "<name>",
			Help: "Write a new app's models.go, serializers.go, views.go and urls.go in the directory name.",
			Run: func(_ context.Context, env painless.CommandEnv, args []string) error {
				return startapp(env, args)
			},
		},
	}
}

// defaultAddr is where runserver listens without an address, as Django's
// runserver does.
const defaultAddr = "127.0.0.1:8000"

// portPattern is a port number on its own, as in runserver 9000.
var portPattern = regexp.MustCompile(`^[0-9]+$`)

// listenAddr turns runserver's argument into the address to listen on:
// "9000" is 127.0.0.1:9000, and host:port is kept, as in Django.
func listenAddr(arg string) (string, error) {
	if portPattern.MatchString(arg) {
		return net.JoinHostPort("127.0.0.1", arg), nil
	}
	host, port, err := net.SplitHostPort(arg)
	if err != nil || host == "" || !portPattern.MatchString(port) {
		return "", fmt.Errorf("CommandError: %q is not a valid port number or address:port pair.", arg)
	}
	return arg, nil
}

func runserver(ctx context.Context, env painless.CommandEnv, args []string, urls URLConf, settings Settings) error {
	if len(args) > 1 {
		return painless.UsageError{Msg: "runserver takes at most an address, such as: runserver 0.0.0.0:8000"}
	}
	addr := defaultAddr
	if len(args) == 1 {
		var err error
		if addr, err = listenAddr(args[0]); err != nil {
			return err
		}
	}
	url := env.Getenv(painless.DatabaseURLEnv)
	if url == "" {
		return fmt.Errorf("%s is not set: set it to your database's postgres:// URL", painless.DatabaseURLEnv)
	}
	db, err := painless.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer db.Close()

	fmt.Fprint(env.Stdout, "Performing system checks...\n\n")
	h, problems := urls.build(db, settings)
	if len(problems) > 0 {
		return systemCheckError(problems)
	}
	fmt.Fprintln(env.Stdout, "System check identified no issues (0 silenced).")
	if err := warnUnapplied(ctx, env, db); err != nil {
		return err
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return listenError(err)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.Join(err, ln.Close())
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return errors.Join(err, ln.Close())
	}
	fmt.Fprintf(env.Stdout, "Starting development server at http://%s/\nQuit the server with CONTROL-C.\n", net.JoinHostPort(host, port))
	return serve(ctx, ln, h)
}

// systemCheckError reports configuration problems as Django's runserver
// does when a system check fails.
func systemCheckError(problems []problem) error {
	lines := make([]string, len(problems))
	for i, p := range problems {
		lines[i] = p.String()
	}
	slices.Sort(lines)
	count := "1 issue"
	if len(lines) > 1 {
		count = fmt.Sprintf("%d issues", len(lines))
	}
	return fmt.Errorf("SystemCheckError: System check identified some issues:\n\nERRORS:\n%s\n\nSystem check identified %s (0 silenced).",
		strings.Join(lines, "\n"), count)
}

// warnUnapplied prints Django's warning when the database lacks some of the
// program's migrations.
func warnUnapplied(ctx context.Context, env painless.CommandEnv, db migrate.Conn) error {
	g, err := env.Migrations.Graph()
	if err != nil {
		return err
	}
	applied, err := migrate.Applied(ctx, db)
	if err != nil {
		return err
	}
	var apps []string
	count := 0
	for _, d := range g.Order() {
		if _, ok := applied[d]; ok {
			continue
		}
		count++
		if !slices.Contains(apps, d.App) {
			apps = append(apps, d.App)
		}
	}
	if count == 0 {
		return nil
	}
	slices.Sort(apps)
	fmt.Fprintf(env.Stdout, "\nYou have %d unapplied migration(s). Your project may not work properly until you apply the migrations for app(s): %s.\n",
		count, strings.Join(apps, ", "))
	fmt.Fprintln(env.Stdout, "Run 'go run ./cmd/manage migrate' to apply them.")
	return nil
}

// listenError words a failure to listen as Django's runserver does.
func listenError(err error) error {
	switch {
	case errors.Is(err, syscall.EADDRINUSE):
		return errors.New("Error: That port is already in use.")
	case errors.Is(err, syscall.EACCES):
		return errors.New("Error: You don't have permission to access that port.")
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return errors.New("Error: That IP address can't be assigned to.")
	default:
		return fmt.Errorf("Error: %w", err)
	}
}

// shutdownTimeout is how long runserver waits for requests in flight once
// it is interrupted.
const shutdownTimeout = 5 * time.Second

// serve serves h on ln until ctx is done, then lets requests in flight
// finish.
func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func startapp(env painless.CommandEnv, args []string) error {
	if len(args) != 1 {
		return painless.UsageError{Msg: "startapp takes an app name, such as: startapp blog"}
	}
	name := args[0]
	if !token.IsIdentifier(name) {
		return fmt.Errorf("CommandError: '%s' is not a valid app name. Please make sure the name is a valid identifier.", name)
	}
	dir := filepath.Join(env.Dir, name)
	root, modulePath, err := migrate.FindModule(env.Dir)
	if err != nil {
		return fmt.Errorf("CommandError: startapp needs a go.mod in this directory or a parent, to know the new app's import path: %w", err)
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("CommandError: '%s' already exists", dir)
		}
		return err
	}
	for _, f := range starterFiles {
		content := strings.ReplaceAll(f.content, "{{app}}", name)
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(env.Stdout, `Created the app %[1]s in %[2]s. Import %[3]q, then add it to Manage in cmd/manage/main.go:

	painless.App(%[1]q, %[1]s.Models()...),

and to URLPatterns in urls.go:

	rest.Include("api/", %[1]s.URLs),
`, name, filepath.ToSlash(rel), modulePath+"/"+filepath.ToSlash(rel))
	return nil
}

// starterFiles are the files startapp writes, with {{app}} standing for the
// app's name.
var starterFiles = []struct{ name, content string }{
	{"models.go", `// Package {{app}} is an app: its models, serializers, views and URLs, as
// in a Django app.
package {{app}}

// Models lists the app's models, for painless.App("{{app}}", {{app}}.Models()...)
// in cmd/manage/main.go. Define the models in this file and list them here,
// such as Post{}.
func Models() []any {
	return []any{}
}
`},
	{"serializers.go", `package {{app}}

// Define the app's serializers in this file, such as:
//
//	type PostSerializer struct {
//		rest.ModelSerializer[Post] ` + "`" + `fields:"__all__"` + "`" + `
//	}
`},
	{"views.go", `package {{app}}

// Define the app's viewsets in this file, such as:
//
//	type PostViewSet struct {
//		rest.ModelViewSet[Post]
//		SerializerClass PostSerializer
//	}
`},
	{"urls.go", `package {{app}}

import "github.com/Samarthegde/go-painless/rest"

// URLs registers the app's viewsets on router, for
// rest.Include("api/", {{app}}.URLs) in the project's urls.go, such as:
//
//	router.Register("posts", &PostViewSet{})
func URLs(router *rest.Router) {}
`},
}
