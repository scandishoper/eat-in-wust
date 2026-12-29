package api

import (
	"context"
	"net/url"
	"os"
	"testing"

	"eatinwust/backend-go/internal/devdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dir := os.Getenv("DEMO_TEST_PGDATA")
	if dir == "" {
		t.Skip("npm run check:full creates the disposable PostgreSQL cluster")
	}
	ctx := context.Background()
	admin, err := devdb.Connect(ctx, dir, os.Getenv("DEMO_TEST_PORT"), os.Getenv("DEMO_TEST_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	name := "eat_go_test_" + randomHex(8)
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(admin.Config().ConnString())
	if err != nil {
		t.Fatal("invalid local connection")
	}
	u.Path = "/" + name
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	applyIntegrationMigrations(t, pool, false)
	return pool
}

func applyIntegrationMigrations(t *testing.T, pool *pgxpool.Pool, upgrade bool) {
	t.Helper()
	files, err := devdb.Load("../../../db")
	if err != nil {
		t.Fatal(err)
	}
	if upgrade {
		files = files[devdb.Through0019:]
	} else {
		files = files[:devdb.Through0019]
	}
	if err := devdb.Apply(context.Background(), pool, files); err != nil {
		t.Fatal(err)
	}
}
