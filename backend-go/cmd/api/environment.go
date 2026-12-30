package main

import (
	"errors"
	"net/url"
	"os"
	"strings"
)

// The standalone service and maintenance commands must select a deployment
// before opening a database. Local development has its own entry in cmd/local.
func serviceEnvironment(getenv func(string) string) (func(string) string, error) {
	switch getenv("NODE_ENV") {
	case "production":
		return getenv, nil
	case "test":
		if sameDatabase(getenv("TEST_DATABASE_URL"), getenv("DATABASE_URL")) {
			return nil, errors.New("test and production must not share a database")
		}
		for _, name := range []string{"SESSION_SECRET", "MEDIA_STORAGE_ROOT", "PUBLIC_ROOT"} {
			if value := strings.TrimSpace(getenv("TEST_" + name)); value != "" && value == strings.TrimSpace(getenv(name)) {
				return nil, errors.New("test and production must not share " + name)
			}
		}
		return func(key string) string {
			if key == "NODE_ENV" {
				return "test"
			}
			if value := getenv("TEST_" + key); strings.TrimSpace(value) != "" {
				return value
			}
			switch key {
			case "API_PORT":
				return "3001"
			case "MEDIA_STORAGE_ROOT":
				return ".local-data/test/media"
			case "PUBLIC_ROOT":
				return ".local-data/test/public"
			}
			return ""
		}, nil
	default:
		return nil, errors.New("set NODE_ENV to production or test for cmd/api, or use npm run dev:local")
	}
}

// Catch obvious mixups even when the role or SSL options differ. Independent
// database roles and network policies are still needed across deployments.
func sameDatabase(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	x, errX := url.Parse(a)
	y, errY := url.Parse(b)
	if errX != nil || errY != nil {
		return a == b
	}
	port := func(u *url.URL) string {
		if u.Port() == "" {
			return "5432"
		}
		return u.Port()
	}
	return strings.EqualFold(x.Hostname(), y.Hostname()) && port(x) == port(y) && x.Path == y.Path
}

// pgx reads these separately from the configured connection URL.
func clearPostgresOverrides() {
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(key, "PG") {
			os.Unsetenv(key)
		}
	}
}
