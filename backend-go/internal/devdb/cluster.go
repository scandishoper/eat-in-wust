package devdb

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect verifies the cluster that the local runner just created, before
// any DDL. Never accept a general-purpose database URL or an external host.
func Connect(ctx context.Context, dir, port, password string) (*pgxpool.Pool, error) {
	n, err := strconv.Atoi(port)
	if !filepath.IsAbs(dir) || filepath.Base(dir) != "data" || n < 1024 || n > 65535 || len(password) < 32 {
		return nil, errors.New("use npm run check:full or npm run dev:local to start a new local cluster")
	}
	dsn := fmt.Sprintf("postgresql://%s@127.0.0.1:%d/postgres?sslmode=disable", url.UserPassword("demo_owner", password), n)
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("invalid local PostgreSQL configuration")
	}
	var actual string
	if err := pool.QueryRow(ctx, "SHOW data_directory").Scan(&actual); err != nil || actual != dir {
		pool.Close()
		return nil, errors.New("unverified temporary PostgreSQL cluster")
	}
	return pool, nil
}
