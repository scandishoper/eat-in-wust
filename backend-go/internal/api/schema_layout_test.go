package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationProductionDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := integrationDB(t)
	applyIntegrationMigrations(t, pool, true)
	return pool
}

func TestDetectSchemaLayout(t *testing.T) {
	ctx := context.Background()
	app := coreApp(integrationDB(t))
	if err := app.DetectSchemaLayout(ctx); err != nil || app.schemaLayout != SchemaLayout0019 {
		t.Fatalf("baseline layout = %q, error = %v", app.schemaLayout, err)
	}
	app.Config.RequiredSchemaLayout = "0026"
	if err := app.DetectSchemaLayout(ctx); err == nil || !strings.Contains(err.Error(), "required schema layout 0026, detected 0019") {
		t.Fatalf("required layout mismatch: %v", err)
	}
	applyIntegrationMigrations(t, app.DB, true)
	if err := app.DetectSchemaLayout(ctx); err != nil || app.schemaLayout != SchemaLayout0026 {
		t.Fatalf("production layout = %q, error = %v", app.schemaLayout, err)
	}
	if _, err := app.DB.Exec(ctx, "DROP TABLE homepage_layouts; ALTER TABLE comments DROP COLUMN profile_visible CASCADE"); err != nil {
		t.Fatal(err)
	}
	err := app.DetectSchemaLayout(ctx)
	for _, diagnostic := range []string{"partial 0026", "homepage_layouts", "comments.profile_visible"} {
		if err == nil || !strings.Contains(err.Error(), diagnostic) {
			t.Fatalf("expected %q in %v", diagnostic, err)
		}
	}
}

func TestPasswordRouteRegistration(t *testing.T) {
	for _, path := range []string{"/api/v1/auth/password/register", "/api/v1/auth/password/login"} {
		app := coreApp(nil)
		if w := coreRequest(app.Handler(), "POST", path, "", "{}"); w.Code != 404 {
			t.Fatalf("disabled %s returned %d", path, w.Code)
		}
	}
}

func TestProduction0026RestrictedRuntimeRole(t *testing.T) {
	owner := integrationProductionDB(t)
	ctx := context.Background()
	fixture := mediaSeed(t, owner)
	const grantRuntime = `
		GRANT USAGE ON SCHEMA public TO %[1]s;
		GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %[1]s;
		GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO %[1]s;`
	role := pgx.Identifier{"eat_runtime_" + randomHex(8)}.Sanitize()
	if _, err := owner.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(ctx, "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	if _, err := owner.Exec(ctx, "GRANT "+role+" TO CURRENT_USER;"+fmt.Sprintf(grantRuntime, role)); err != nil {
		t.Fatal(err)
	}

	// Separate connections retain the role for all runtime queries, including
	// health and schema detection. The role owns no database objects.
	cfg := owner.Config()
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE "+role)
		return err
	}
	runtime, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(runtime.Close)
	for _, ddl := range []string{"CREATE TABLE public.runtime_ddl_probe (id int)", "ALTER TABLE public.users ADD COLUMN runtime_ddl_probe int"} {
		var denied *pgconn.PgError
		if _, err := runtime.Exec(ctx, ddl); !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("runtime DDL %q must be denied, got %v", ddl, err)
		}
	}
	app := coreApp(runtime)
	app.Config.RequiredSchemaLayout = "0026"
	if err := app.DetectSchemaLayout(ctx); err != nil || app.schemaLayout != SchemaLayout0026 {
		t.Fatalf("restricted schema detection = %q, error = %v", app.schemaLayout, err)
	}

	longID := strings.Repeat("饭", 60)
	var dishID string
	if err := owner.QueryRow(ctx, "INSERT INTO dishes(external_id,stall_id,name,price) VALUES($1,$2,'外部编号测试',8) RETURNING id::text", longID, fixture.Stall).Scan(&dishID); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	dishPath := "/api/v1/dishes/" + url.PathEscape(longID)
	for _, req := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", dishPath + "/comments", "", 200},
		{"PUT", dishPath + "/rating", `{"score":4.5}`, 200},
		{"GET", "/api/v1/comments/feed?canteenId=" + url.QueryEscape(longID), "", 200},
		{"GET", "/api/v1/comments/feed?canteenIds=" + url.QueryEscape(longID), "", 200},
	} {
		if w := coreRequest(h, req.method, req.path, fixture.Token, req.body); w.Code != req.status {
			t.Fatalf("%s %s = %d %s", req.method, req.path, w.Code, w.Body)
		}
	}
	var score float64
	if err := owner.QueryRow(ctx, "SELECT score::float FROM ratings WHERE user_id=$1 AND dish_id=$2", fixture.User, dishID).Scan(&score); err != nil || score != 4.5 {
		t.Fatalf("restricted rating write = %v, error = %v", score, err)
	}

	if _, err := owner.Exec(ctx, "ALTER TABLE comment_replies DISABLE TRIGGER replies_branch_trigger"); err != nil {
		t.Fatal(err)
	}
	if err := app.DetectSchemaLayout(ctx); err == nil || !strings.Contains(err.Error(), "comment_replies.replies_branch_trigger") {
		t.Fatalf("disabled trigger detection = %v", err)
	}
}
