// Package config validates runtime settings without logging secret values.
package config

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Config holds the settings shared by the HTTP server and background workers.
type Config struct {
	Address, DatabaseURL, SessionSecret, Environment, LogLevel           string
	MetricsAddress                                                       string
	WeChatAppID, WeChatAppSecret                                         string
	TestExchangeSocket                                                   string
	AcceptExistingTestSessions                                           bool
	MealOpenWritesEnabled                                                bool
	RequiredSchemaLayout                                                 string
	DirectusInternalURL, DirectusBackofficeSharedSecret, AIModerationURL string
	MediaStorageRoot, PublicRoot                                         string
	MediaImageBackend                                                    string
	MediaStorageMaxBytes, MediaStorageMinFreeBytes                       int64
	TestMediaMaxPixels                                                   int64
	DatabaseMaxConnections                                               int32
}

// Load rejects invalid settings; errors identify keys but never their values.
func Load(getenv func(string) string) (Config, error) {
	value := func(key, fallback string) string {
		if s := strings.TrimSpace(getenv(key)); s != "" {
			return s
		}
		return fallback
	}
	c := Config{DatabaseURL: getenv("DATABASE_URL"), SessionSecret: getenv("SESSION_SECRET"),
		MealOpenWritesEnabled: getenv("MEAL_OPEN_WRITES_ENABLED") != "false",
		RequiredSchemaLayout:  getenv("REQUIRED_SCHEMA_LAYOUT"),
		MediaImageBackend:     value("MEDIA_IMAGE_BACKEND", "legacy"),
		Environment:           value("NODE_ENV", "development"), LogLevel: value("LOG_LEVEL", "info"),
		WeChatAppID: value("WECHAT_APP_ID", ""), WeChatAppSecret: value("WECHAT_APP_SECRET", ""),
		DirectusInternalURL: value("DIRECTUS_INTERNAL_URL", ""), DirectusBackofficeSharedSecret: value("DIRECTUS_BACKOFFICE_SHARED_SECRET", ""),
		AIModerationURL: value("AI_MODERATION_URL", ""), MediaStorageRoot: value("MEDIA_STORAGE_ROOT", ".local-data/media"), PublicRoot: value("PUBLIC_ROOT", "public")}
	// Only the test deployment may verify existing sessions without a login provider.
	c.AcceptExistingTestSessions = c.Environment == "test" && getenv("ACCEPT_EXISTING_SESSIONS") == "true"
	if c.Environment == "test" {
		c.TestExchangeSocket = value("WECHAT_EXCHANGE_SOCKET", "")
		if socket := c.TestExchangeSocket; socket != "" {
			if !path.IsAbs(socket) || path.Clean(socket) != socket || socket == "/" ||
				len(socket) > 107 || strings.ContainsRune(socket, 0) {
				return c, fmt.Errorf("invalid WECHAT_EXCHANGE_SOCKET")
			}
			if c.WeChatAppID != "" || c.WeChatAppSecret != "" {
				return c, fmt.Errorf("do not provide WeChat credentials with an exchange socket")
			}
			// A dedicated provider namespace, never a real mini-program identifier.
			c.WeChatAppID = "test-exchange-v1"
		}
	}
	switch c.RequiredSchemaLayout {
	case "", "0019", "0026":
	default:
		return c, fmt.Errorf("invalid REQUIRED_SCHEMA_LAYOUT")
	}
	for key, raw := range map[string]string{"DATABASE_URL": c.DatabaseURL, "DIRECTUS_INTERNAL_URL": c.DirectusInternalURL, "AI_MODERATION_URL": c.AIModerationURL} {
		if raw == "" && key != "DATABASE_URL" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (key == "DATABASE_URL" && u.Scheme != "postgres" && u.Scheme != "postgresql") || (key != "DATABASE_URL" && u.Scheme != "http" && u.Scheme != "https") {
			return c, fmt.Errorf("invalid %s", key)
		}
	}
	if len(c.SessionSecret) < 32 {
		return c, fmt.Errorf("SESSION_SECRET must contain at least 32 bytes")
	}
	if c.MediaImageBackend != "legacy" && c.MediaImageBackend != "vips" {
		return c, fmt.Errorf("invalid MEDIA_IMAGE_BACKEND")
	}
	if c.Environment != "development" && c.Environment != "test" && c.Environment != "production" {
		return c, fmt.Errorf("invalid NODE_ENV")
	}
	if !map[string]bool{"fatal": true, "error": true, "warn": true, "info": true, "debug": true, "trace": true, "silent": true}[c.LogLevel] {
		return c, fmt.Errorf("invalid LOG_LEVEL")
	}
	integer := func(key string, fallback, min, max int64) (int64, error) {
		n, err := strconv.ParseInt(value(key, strconv.FormatInt(fallback, 10)), 10, 64)
		if err != nil || n < min || n > max {
			return 0, fmt.Errorf("invalid %s", key)
		}
		return n, nil
	}
	port, err := integer("API_PORT", 3000, 1, 65535)
	if err != nil {
		return c, err
	}
	c.Address = net.JoinHostPort(value("API_HOST", "127.0.0.1"), strconv.FormatInt(port, 10))
	if c.MetricsAddress = value("METRICS_ADDR", ""); c.MetricsAddress != "" {
		host, rawPort, splitErr := net.SplitHostPort(c.MetricsAddress)
		n, portErr := strconv.Atoi(rawPort)
		if splitErr != nil || (host != "localhost" && net.ParseIP(host) == nil) || portErr != nil || n < 1 || n > 65535 {
			return c, fmt.Errorf("invalid METRICS_ADDR")
		}
	}
	if c.MediaStorageMaxBytes, err = integer("MEDIA_STORAGE_MAX_BYTES", 15<<30, 1, 1<<62); err != nil {
		return c, err
	}
	if c.MediaStorageMinFreeBytes, err = integer("MEDIA_STORAGE_MIN_FREE_BYTES", 5<<30, 0, 1<<62); err != nil {
		return c, err
	}
	if c.Environment == "test" && value("MEDIA_MAX_PIXELS", "") != "" {
		if c.TestMediaMaxPixels, err = integer("MEDIA_MAX_PIXELS", 0, 1, 25_000_000); err != nil {
			return c, err
		}
	}
	n, err := integer("DATABASE_MAX_CONNECTIONS", 10, 1, 100)
	c.DatabaseMaxConnections = int32(n)
	return c, err
}
