// Command local runs the same Go handlers against a disposable, loopback-only
// PostgreSQL cluster. Its demonstration identity is absent from cmd/api.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"eatinwust/backend-go/internal/api"
	"eatinwust/backend-go/internal/config"
	"eatinwust/backend-go/internal/devdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// No WeChat, moderation or Directus service may receive a demo request.
type offlineTransport struct{}

func (offlineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("external services disabled in local mode")
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() (result error) {
	if len(os.Args) != 2 || (os.Args[1] != "serve" && os.Args[1] != "check") {
		return errors.New("请使用 npm run dev:local 或 npm run check:full")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The Node parent closes this pipe on exit, including on Windows/WSL.
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); stop() }()
	root, err := os.MkdirTemp("", "eat-in-wust-")
	if err != nil {
		return err
	}
	c, err := startCluster(root)
	defer func() { result = errors.Join(result, c.cleanup(root)) }()
	if err != nil {
		return err
	}
	address := "127.0.0.1:8080"
	if os.Args[1] == "check" {
		if err = c.test(ctx); err != nil {
			return err
		}
		address = "127.0.0.1:0"
	}
	conn, err := c.demoDatabase(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	app := &api.App{
		DB: conn, Logger: slog.Default(),
		Client: &http.Client{Transport: offlineTransport{}},
		Config: config.Config{
			Environment: "development", RequiredSchemaLayout: "0026",
			SessionSecret: secret(), WeChatAppID: "local-only", MealOpenWritesEnabled: true,
			MediaStorageRoot: filepath.Join(root, "media"), PublicRoot: filepath.Join(root, "public"),
			MediaStorageMaxBytes: 256 << 20,
		},
		ExchangeCode: func(_ context.Context, code string) (api.Identity, error) {
			if code != "local-demo" {
				return api.Identity{}, errors.New("expected demonstration code")
			}
			return api.Identity{OpenID: "demo-student"}, nil
		},
	}
	if err = app.DetectSchemaLayout(ctx); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Println("LOCAL_API_READY", listener.Addr().(*net.TCPAddr).Port)
	select {
	case err = <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func (c cluster) demoDatabase(ctx context.Context) (*pgxpool.Pool, error) {
	owner, err := devdb.Connect(ctx, c.dir, c.port, c.password)
	if err != nil {
		return nil, err
	}
	defer owner.Close()
	files, err := devdb.Load("../db")
	if err != nil {
		return nil, err
	}
	if err = devdb.Apply(ctx, owner, files); err != nil {
		return nil, err
	}
	sql, err := os.ReadFile("../db/demo.sql")
	if err != nil {
		return nil, err
	}
	if _, err = owner.Exec(ctx, string(sql)); err != nil {
		return nil, fmt.Errorf("demo data: %w", err)
	}
	// Hex from a local random source, never taken from input or configuration.
	password := secret()
	if _, err = owner.Exec(ctx, "CREATE ROLE demo_runtime LOGIN PASSWORD '"+password+"' NOSUPERUSER NOCREATEDB NOCREATEROLE;"+
		"GRANT USAGE ON SCHEMA public TO demo_runtime;"+
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO demo_runtime;"+
		"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO demo_runtime;"); err != nil {
		return nil, errors.New("cannot provision the limited local runtime role")
	}
	dsn := "postgresql://demo_runtime:" + password + "@127.0.0.1:" + c.port + "/postgres?sslmode=disable"
	return pgxpool.New(ctx, dsn)
}
