// Package devdb bootstraps disposable local databases, never an existing deployment.
package devdb

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Migration struct {
	Name, SQL string
}

var sqlName = regexp.MustCompile("^[0-9]{4}_[a-z0-9_]+[.]sql$")

// Load checks the complete manifest before executing any SQL. Two distinct
// 0010 files exist. Their original execution order differs from lexical order.
func Load(root string) ([]Migration, error) {
	manifest, err := os.ReadFile(filepath.Join(root, "migrations.sha256"))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "migrations")
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(manifest)), "\n")
	if len(lines) < 28 || len(lines) != len(files) {
		return nil, fmt.Errorf("incomplete migration manifest (%d records, %d files)", len(lines), len(files))
	}
	seen := make(map[string]bool)
	var migrations []Migration
	for i, line := range lines {
		digest, name, ok := strings.Cut(line, "  ")
		n := i
		if i > 10 {
			n--
		}
		if !ok || !sqlName.MatchString(name) || seen[name] || !strings.HasPrefix(name, fmt.Sprintf("%04d_", n)) ||
			(i == 10 && name != "0010_wechat_content_security.sql") || (i == 11 && name != "0010_comment_ai_moderation_queue.sql") {
			return nil, fmt.Errorf("invalid migration or order on manifest line %d", i+1)
		}
		seen[name] = true
		sql, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(sql)) != digest {
			return nil, fmt.Errorf("migration checksum mismatch: %s", name)
		}
		migrations = append(migrations, Migration{name, string(sql)})
	}
	return migrations, nil
}

// Apply runs an ordered slice on a newly created local database. The split
// lets compatibility tests exercise the old 0019 layout before upgrading it.
func Apply(ctx context.Context, pool *pgxpool.Pool, migrations []Migration) error {
	for _, m := range migrations {
		if _, err := pool.Exec(ctx, m.SQL); err != nil {
			return fmt.Errorf("migration %s: %w", m.Name, err)
		}
	}
	return nil
}

const Through0019 = 21
