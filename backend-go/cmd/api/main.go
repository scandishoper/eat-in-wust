package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"eatinwust/backend-go/internal/api"
	"eatinwust/backend-go/internal/config"
	"eatinwust/backend-go/internal/maintenance"
	"eatinwust/backend-go/internal/observability"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	command, apply, ok := parseCommand(os.Args[1:])
	if !ok {
		fmt.Fprintln(os.Stderr, "Usage: api [healthcheck | refresh-stall-cover-candidates | media-gc [--apply]]")
		os.Exit(2)
	}
	env, err := serviceEnvironment(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if env("NODE_ENV") == "test" {
		clearPostgresOverrides()
	}
	if command == "healthcheck" {
		port := env("API_PORT")
		if port == "" {
			port = "3000"
		}
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get("http://127.0.0.1:" + port + "/health/db")
		if err != nil {
			os.Exit(1)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}
	if err := run(command, apply, env); err != nil {
		slog.Error("API stopped", "reason", err.Error())
		os.Exit(1)
	}
}
func parseCommand(args []string) (command string, apply, ok bool) {
	switch len(args) {
	case 0:
		return "", false, true
	case 1:
		switch args[0] {
		case "healthcheck", "refresh-stall-cover-candidates", "media-gc":
			return args[0], false, true
		}
	case 2:
		if args[0] == "media-gc" && args[1] == "--apply" {
			return args[0], true, true
		}
	}
	return "", false, false
}

func run(command string, apply bool, env func(string) string) error {
	c, err := config.Load(env)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pc, err := pgxpool.ParseConfig(c.DatabaseURL)
	if err != nil {
		return errors.New("invalid DATABASE_URL")
	}
	pc.ConnConfig.ConnectTimeout = 5 * time.Second
	if command != "" {
		pc.MaxConns = 1
	} else {
		pc.MaxConns = c.DatabaseMaxConnections
		pc.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
		pc.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "15000"
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return errors.New("database pool unavailable")
	}
	defer pool.Close()
	switch command {
	case "refresh-stall-cover-candidates":
		return maintenance.RefreshStallCoverCandidates(ctx, pool, os.Stdout)
	case "media-gc":
		return maintenance.CollectMedia(ctx, pool, c.MediaStorageRoot, apply, os.Stdout)
	}
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if pool.Ping(startup) != nil {
		return errors.New("database unreachable")
	}
	level := slog.LevelInfo
	if c.LogLevel == "debug" || c.LogLevel == "trace" {
		level = slog.LevelDebug
	}
	if c.LogLevel == "error" || c.LogLevel == "fatal" {
		level = slog.LevelError
	}
	if c.LogLevel == "warn" {
		level = slog.LevelWarn
	}
	if c.LogLevel == "silent" {
		level = slog.Level(100)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	var metrics *observability.Metrics
	if c.MetricsAddress != "" {
		metrics = observability.New(pool)
	}
	app := &api.App{DB: pool, Config: c, Logger: logger, Metrics: metrics}
	if err := app.DetectSchemaLayout(startup); err != nil {
		return err
	}
	closeMedia, err := api.InitMediaProcessor(c.MediaImageBackend)
	if err != nil {
		return err
	}
	defer closeMedia()
	server := &http.Server{Addr: c.Address, Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	servers := []*http.Server{server}
	if metrics != nil {
		servers = append(servers, &http.Server{Addr: c.MetricsAddress, Handler: metrics.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10})
	}
	endpoints, err := listenHTTPServers(servers...)
	if err != nil {
		return err
	}
	defer func() {
		for _, endpoint := range endpoints {
			_ = endpoint.listener.Close()
		}
	}()
	var workers sync.WaitGroup
	workers.Go(func() { app.RunModeration(ctx) })
	defer func() { stop(); workers.Wait() }()
	logger.Info("API listening", "address", c.Address)
	return serveHTTPServers(ctx, endpoints, 15*time.Second)
}
