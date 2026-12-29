package config

import (
	"strings"
	"testing"
)

func TestLoadValidatesSettingsWithoutEchoingSecrets(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgresql://test:secret@127.0.0.1:55432/test", "SESSION_SECRET": strings.Repeat("s", 32)}
	for _, key := range []string{"DATABASE_URL", "SESSION_SECRET", "API_PORT", "DATABASE_MAX_CONNECTIONS", "MEDIA_STORAGE_MAX_BYTES", "MEDIA_IMAGE_BACKEND", "AI_MODERATION_URL", "NODE_ENV", "LOG_LEVEL", "REQUIRED_SCHEMA_LAYOUT"} {
		t.Run(key, func(t *testing.T) {
			copy := map[string]string{}
			for k, v := range base {
				copy[k] = v
			}
			copy[key] = "secret-invalid-value"
			_, err := Load(func(k string) string { return copy[k] })
			if err == nil || strings.Contains(err.Error(), "secret-invalid-value") {
				t.Fatalf("unsafe error: %v", err)
			}
		})
	}
	c, err := Load(func(k string) string { return base[k] })
	if err != nil || c.Address != "127.0.0.1:3000" || c.DatabaseMaxConnections != 10 || c.MediaStorageMinFreeBytes != 5<<30 || c.MediaImageBackend != "legacy" {
		t.Fatalf("unexpected defaults: %+v %v", c, err)
	}
}

func TestMediaImageBackendExplicitChoice(t *testing.T) {
	for _, backend := range []string{"legacy", "vips"} {
		c, err := Load(func(key string) string {
			switch key {
			case "DATABASE_URL":
				return "postgresql://test@127.0.0.1/test"
			case "SESSION_SECRET":
				return strings.Repeat("s", 32)
			case "MEDIA_IMAGE_BACKEND":
				return backend
			}
			return ""
		})
		if err != nil || c.MediaImageBackend != backend {
			t.Fatalf("explicit backend not preserved: %q %v", c.MediaImageBackend, err)
		}
	}
}

func TestLogLevelMustBeOneExactEnumValue(t *testing.T) {
	_, err := Load(func(key string) string {
		switch key {
		case "DATABASE_URL":
			return "postgresql://test@127.0.0.1/test"
		case "SESSION_SECRET":
			return strings.Repeat("s", 32)
		case "LOG_LEVEL":
			return "error|warn"
		}
		return ""
	})
	if err == nil {
		t.Fatal("combined log levels passed enum validation")
	}
}

func TestMetricsRequireAnExplicitValidListenerAndDefaultToDisabled(t *testing.T) {
	for _, test := range []struct {
		address string
		valid   bool
	}{
		{"", true}, {"127.0.0.1:9090", true}, {"localhost:9090", true}, {"0.0.0.0:9090", true}, {"[::1]:9090", true}, {"[::]:9090", true},
		{":9090", false}, {"127.0.0.1:0", false}, {"127.0.0.1:65536", false}, {"127.0.0.1:-1", false}, {"metrics.example:9090", false}, {"https://secret.invalid:9090", false}, {"secret:password@127.0.0.1:9090", false},
	} {
		t.Run(test.address, func(t *testing.T) {
			c, err := Load(func(key string) string {
				switch key {
				case "DATABASE_URL":
					return "postgresql://test@127.0.0.1/test"
				case "SESSION_SECRET":
					return strings.Repeat("s", 32)
				case "METRICS_ADDR":
					return test.address
				}
				return ""
			})
			if (err == nil) != test.valid {
				t.Fatalf("valid=%v, error=%v", test.valid, err)
			}
			if err == nil && c.MetricsAddress != test.address {
				t.Fatalf("listener changed: %q", c.MetricsAddress)
			}
			if err != nil && strings.Contains(err.Error(), test.address) {
				t.Fatal("invalid metrics address echoed into an error")
			}
		})
	}
}

func TestProductionLayoutAndMealConfig(t *testing.T) {
	for _, raw := range []string{"", "false", "true", "False", " false "} {
		c, err := Load(func(key string) string {
			switch key {
			case "DATABASE_URL":
				return "postgresql://test@localhost/test"
			case "SESSION_SECRET":
				return strings.Repeat("s", 32)
			case "MEAL_OPEN_WRITES_ENABLED":
				return raw
			case "REQUIRED_SCHEMA_LAYOUT":
				return "0026"
			}
			return ""
		})
		if err != nil || c.MealOpenWritesEnabled != (raw != "false") || c.RequiredSchemaLayout != "0026" {
			t.Errorf("unexpected config for MEAL_OPEN_WRITES_ENABLED=%q: %v", raw, err)
		}
	}
}
