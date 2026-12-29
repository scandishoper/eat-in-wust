package devdb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestOrderAndIntegrity(t *testing.T) {
	const root = "../../../db"
	files, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(files[Through0019-1].Name, "0019_") || !strings.HasPrefix(files[Through0019].Name, "0020_") {
		t.Fatal("invalid compatibility boundary")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "migrations")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(path, file.Name), []byte(file.SQL), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "migrations.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "migrations.sha256"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(string(raw), "\n")
	lines[10], lines[11] = lines[11], lines[10]
	write([]byte(strings.Join(lines, "\n")))
	if _, err = Load(dir); err == nil {
		t.Fatal("swapped historical 0010 files were accepted")
	}
	write(raw)
	if _, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, files[10].Name), []byte("SELECT 1"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(dir); err == nil {
		t.Fatal("modified migration was accepted")
	}
}

func TestConnectRejectsInvalidClusterParameters(t *testing.T) {
	t.Setenv("DATABASE_URL", "ignored")
	for _, port := range []string{"0", "5432?host=other", "65536", "-1"} {
		if _, err := Connect(context.Background(), filepath.Join(t.TempDir(), "data"), port, strings.Repeat("x", 32)); err == nil {
			t.Fatal("accepted invalid parameters")
		}
	}
}
