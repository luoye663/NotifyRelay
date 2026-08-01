package config

import (
	"io"
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	cfg, err := Load(nil, nil, io.Discard)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Bind != "0.0.0.0:8080" || cfg.DataDir != "./data" || cfg.LogLevel != "info" || cfg.LogFormat != "json" || cfg.Timezone != "Asia/Shanghai" || cfg.AllowPrivateWebhookTargets {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestFlagOverridesEnvironment(t *testing.T) {
	env := map[string]string{"APP_BIND": "127.0.0.1:9000", "APP_DATA_DIR": "from-env", "APP_ALLOW_PRIVATE_WEBHOOK_TARGETS": "true"}
	lookup := func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
	cfg, err := Load([]string{"--bind", "127.0.0.1:9001", "--data-dir", "from-flag", "--allow-private-webhook-targets=false"}, lookup, io.Discard)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Bind != "127.0.0.1:9001" || cfg.DataDir != "from-flag" || cfg.AllowPrivateWebhookTargets {
		t.Fatalf("flags did not override environment: %+v", cfg)
	}
}

func TestPrivateWebhookEnvironmentAndFlagPrecedence(t *testing.T) {
	lookup := func(key string) (string, bool) {
		if key == "APP_ALLOW_PRIVATE_WEBHOOK_TARGETS" {
			return "false", true
		}
		return "", false
	}
	cfg, err := Load([]string{"--allow-private-webhook-targets"}, lookup, io.Discard)
	if err != nil || !cfg.AllowPrivateWebhookTargets {
		t.Fatalf("allow_private_webhook_targets=%v err=%v", cfg.AllowPrivateWebhookTargets, err)
	}

	invalid := func(key string) (string, bool) {
		if key == "APP_ALLOW_PRIVATE_WEBHOOK_TARGETS" {
			return "TRUE", true
		}
		return "", false
	}
	if _, err := Load(nil, invalid, io.Discard); err == nil || !strings.Contains(err.Error(), "configuration error: allow_private_webhook_targets: must be true or false") {
		t.Fatalf("invalid bool error=%v", err)
	}
	// A valid higher-precedence flag replaces even an invalid environment value.
	cfg, err = Load([]string{"--allow-private-webhook-targets=true"}, invalid, io.Discard)
	if err != nil || !cfg.AllowPrivateWebhookTargets {
		t.Fatalf("flag did not override invalid environment: cfg=%+v err=%v", cfg, err)
	}
}

func TestInvalidPortHasFieldError(t *testing.T) {
	_, err := Load([]string{"--bind", "127.0.0.1:70000"}, nil, io.Discard)
	if err == nil {
		t.Fatal("Load() error = nil, want validation error")
	}
	if !strings.Contains(err.Error(), "configuration error: bind: port") {
		t.Fatalf("error %q does not identify bind port", err)
	}
}

func TestTimezoneEnvironmentAndValidation(t *testing.T) {
	lookup := func(key string) (string, bool) {
		if key == "APP_TIMEZONE" {
			return "UTC", true
		}
		return "", false
	}
	cfg, err := Load(nil, lookup, io.Discard)
	if err != nil || cfg.Timezone != "UTC" {
		t.Fatalf("timezone=%q err=%v", cfg.Timezone, err)
	}
	_, err = Load([]string{"--timezone", "Not/A_Real_Zone"}, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "configuration error: timezone") {
		t.Fatalf("invalid timezone error=%v", err)
	}
}

func TestTrustedProxyAndPublicOriginValidation(t *testing.T) {
	cfg, err := Load([]string{"--trusted-proxies", "127.0.0.1,10.0.0.0/8,::ffff:192.0.2.1", "--public-base-url", "https://relay.example:8443"}, nil, io.Discard)
	if err != nil || len(cfg.TrustedProxyNetworks()) != 3 {
		t.Fatalf("valid security config: cfg=%+v err=%v", cfg, err)
	}
	for _, value := range []string{"bad", "10.0.0.0/99", "10.0.0.1/8", "fe80::1%eth0", "10.0.0.1,,127.0.0.1"} {
		if _, err := Load([]string{"--trusted-proxies", value}, nil, io.Discard); err == nil {
			t.Fatalf("trusted proxy %q was accepted", value)
		}
	}
	for _, value := range []string{"https://user@example.com", "https://example.com/path", "https://example.com?token=x", "https://example.com:99999", "https://example.com,evil.test", "https://-invalid.example"} {
		if _, err := Load([]string{"--public-base-url", value}, nil, io.Discard); err == nil {
			t.Fatalf("public base URL %q was accepted", value)
		}
	}
}
