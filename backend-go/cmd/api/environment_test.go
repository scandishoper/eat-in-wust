package main

import (
	"strings"
	"testing"

	"eatinwust/backend-go/internal/config"
)

func TestExplicitDeploymentOnly(t *testing.T) {
	settings := map[string]string{
		"DATABASE_URL":             "postgresql://production@db.example.org/catalog",
		"SESSION_SECRET":           strings.Repeat("p", 32),
		"WECHAT_APP_SECRET":        "production-only",
		"MEDIA_STORAGE_ROOT":       "/service/media",
		"API_PORT":                 "4300",
		"TEST_API_PORT":            "4301",
		"ACCEPT_EXISTING_SESSIONS": "true",
	}
	get := func(key string) string { return settings[key] }
	for _, mode := range []string{"", "development", "prod", "unknown"} {
		settings["NODE_ENV"] = mode
		if _, err := serviceEnvironment(get); err == nil {
			t.Fatalf("implicit deployment %q accepted", mode)
		}
	}
	settings["NODE_ENV"] = "production"
	prod, err := serviceEnvironment(get)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(prod)
	if err != nil || c.Address != "127.0.0.1:4300" || c.DatabaseURL != settings["DATABASE_URL"] || c.AcceptExistingTestSessions {
		t.Fatal("production settings not preserved")
	}
	settings["NODE_ENV"] = "test"
	test, err := serviceEnvironment(get)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = config.Load(test); err == nil {
		t.Fatal("test service inherited production settings")
	}
	settings["TEST_DATABASE_URL"] = "postgresql://test@db.example.org/sandbox"
	settings["TEST_SESSION_SECRET"] = strings.Repeat("t", 32)
	c, err = config.Load(test)
	if err != nil || c.Address != "127.0.0.1:4301" || c.Environment != "test" || c.WeChatAppSecret != "" || c.AcceptExistingTestSessions ||
		c.DatabaseURL != settings["TEST_DATABASE_URL"] || c.MediaStorageRoot != ".local-data/test/media" || c.PublicRoot != ".local-data/test/public" {
		t.Fatal("test deployment did not use isolated settings")
	}
	settings["TEST_ACCEPT_EXISTING_SESSIONS"] = "true"
	c, err = config.Load(test)
	if err != nil || !c.AcceptExistingTestSessions {
		t.Fatal("explicit session verification requires test-only settings")
	}
}

func TestImageLimitCanOnlyLowerTheTestBudget(t *testing.T) {
	settings := map[string]string{
		"NODE_ENV": "test", "TEST_DATABASE_URL": "postgres://db.example.org/sandbox",
		"TEST_SESSION_SECRET": strings.Repeat("t", 32), "MEDIA_MAX_PIXELS": "999",
	}
	env, err := serviceEnvironment(func(k string) string { return settings[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c, err := config.Load(env); err != nil || c.TestMediaMaxPixels != 0 {
		t.Fatal("unexpected pixel budget")
	}
	for _, bad := range []string{"0", "-1", "25000001", "large"} {
		settings["TEST_MEDIA_MAX_PIXELS"] = bad
		if _, err := config.Load(env); err == nil {
			t.Fatal("invalid pixel limit")
		}
	}
	settings["TEST_MEDIA_MAX_PIXELS"] = "4000000"
	if c, err := config.Load(env); err != nil || c.TestMediaMaxPixels != 4000000 {
		t.Fatal("expected an isolated pixel limit")
	}
}

func TestRejectSharedResourcesBeforeConnecting(t *testing.T) {
	for name, pair := range map[string][2]string{
		"DATABASE_URL":       {"postgresql://one@db.example.org/app", "postgres://two@DB.example.org:5432/app?sslmode=require"},
		"SESSION_SECRET":     {"shared-fixture", "shared-fixture"},
		"MEDIA_STORAGE_ROOT": {"/shared-media", "/shared-media"},
		"PUBLIC_ROOT":        {"/shared-public", "/shared-public"},
	} {
		settings := map[string]string{"NODE_ENV": "test", name: pair[0], "TEST_" + name: pair[1]}
		_, err := serviceEnvironment(func(key string) string { return settings[key] })
		if err == nil || strings.Contains(err.Error(), pair[0]) || strings.Contains(err.Error(), pair[1]) {
			t.Fatalf("missing or unsafe diagnostic for %s", name)
		}
	}
}

func TestExchangeSocketOnlyForIsolatedTestService(t *testing.T) {
	settings := map[string]string{
		"NODE_ENV": "test", "TEST_DATABASE_URL": "postgres://db.example.org/sandbox",
		"TEST_SESSION_SECRET": strings.Repeat("t", 32), "WECHAT_APP_SECRET": "production-only",
		"WECHAT_EXCHANGE_SOCKET": "/wrong.sock",
	}
	get := func(key string) string { return settings[key] }
	env, err := serviceEnvironment(get)
	if err != nil {
		t.Fatal(err)
	}
	for _, socket := range []string{"https://example.org", "relative.sock", "/run/../other.sock", "/", "@socket", "/" + strings.Repeat("a", 110)} {
		settings["TEST_WECHAT_EXCHANGE_SOCKET"] = socket
		if _, err := config.Load(env); err == nil {
			t.Fatal("invalid socket accepted")
		}
	}
	settings["TEST_WECHAT_EXCHANGE_SOCKET"] = "/run/exchange.sock"
	c, err := config.Load(env)
	if err != nil || c.TestExchangeSocket != "/run/exchange.sock" || c.WeChatAppSecret != "" || c.WeChatAppID != "test-exchange-v1" {
		t.Fatal("isolated test broker configuration rejected")
	}
	for _, key := range []string{"TEST_WECHAT_APP_ID", "TEST_WECHAT_APP_SECRET"} {
		settings[key] = "direct-provider"
		if _, err := config.Load(env); err == nil {
			t.Fatal("ambiguous credentials accepted")
		}
		delete(settings, key)
	}
	settings["NODE_ENV"] = "production"
	settings["SESSION_SECRET"] = strings.Repeat("p", 32)
	settings["DATABASE_URL"] = "postgres://db.example.org/live"
	env, err = serviceEnvironment(get)
	if err != nil {
		t.Fatal(err)
	}
	c, err = config.Load(env)
	if err != nil || c.TestExchangeSocket != "" || c.WeChatAppSecret != "production-only" {
		t.Fatal("test exchange settings leaked into production")
	}
}
