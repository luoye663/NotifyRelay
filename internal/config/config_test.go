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

func TestMetricsTokenEnvironmentAndFlagPrecedence(t *testing.T) {
	env := map[string]string{"APP_METRICS_TOKEN": "env-metrics-secret"}
	lookup := func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
	cfg, err := Load(nil, lookup, io.Discard)
	if err != nil || cfg.MetricsToken != "env-metrics-secret" {
		t.Fatalf("env metrics token=%q err=%v", cfg.MetricsToken, err)
	}
	cfg, err = Load([]string{"--metrics-token", "flag-metrics-secret"}, lookup, io.Discard)
	if err != nil || cfg.MetricsToken != "flag-metrics-secret" {
		t.Fatalf("flag metrics token=%q err=%v", cfg.MetricsToken, err)
	}
}

func TestRemovedProxyEnvironmentIsIgnoredAndFlagsAreRejected(t *testing.T) {
	lookup := func(key string) (string, bool) {
		values := map[string]string{
			"APP_PUBLIC_BASE_URL": "not a URL",
			"APP_TRUSTED_PROXIES": "not a network",
		}
		value, ok := values[key]
		return value, ok
	}
	if _, err := Load(nil, lookup, io.Discard); err != nil {
		t.Fatalf("removed environment variables should be ignored: %v", err)
	}
	for _, flag := range []string{"--public-base-url", "--trusted-proxies"} {
		if _, err := Load([]string{flag, "value"}, nil, io.Discard); err == nil {
			t.Fatalf("removed flag %q was accepted", flag)
		}
	}
}

func TestPushConfiguration(t *testing.T) {
	defaults, err := Load(nil, nil, io.Discard)
	if err != nil || defaults.Push.Enabled || defaults.Push.MaxConnections != 2000 || defaults.Push.Bind != "0.0.0.0:26549" {
		t.Fatalf("defaults=%+v err=%v", defaults.Push, err)
	}
	env := map[string]string{"APP_PUSH_ENABLED": "true", "APP_PUSH_PUBLIC_ADDR": "example.com:26549", "APP_PUSH_MAX_CONNECTIONS": "128"}
	lookup := func(key string) (string, bool) { val, ok := env[key]; return val, ok }
	cfg, err := Load([]string{"--push-bind", "[::1]:26550", "--push-max-connections", "64"}, lookup, io.Discard)
	if err != nil || !cfg.Push.Enabled || cfg.Push.Bind != "[::1]:26550" || cfg.Push.PublicAddr != "example.com:26549" || cfg.Push.MaxConnections != 64 {
		t.Fatalf("effective config=%+v err=%v", cfg.Push, err)
	}
	// 主节点不再要求共享公网地址，实际地址在每台 Agent 的配置中指定。
	if _, err := Load([]string{"--push-public-addr="}, lookup, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--push-public-addr=0.0.0.0:1"}, {"--push-public-addr=http://host:77"}, {"--push-max-connections=0"}, {"--push-bind=:65536"}} {
		if _, err := Load(args, lookup, io.Discard); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestPushAddressMatchesMobileEndpoint(t *testing.T) {
	for _, addr := range []string{"relay.internal:26549", "localhost:80", "127.0.0.1:1", "[2001:db8::1]:65535"} {
		if !ValidPushAddress(addr, true) {
			t.Errorf("valid address rejected: %s", addr)
		}
	}
	for _, addr := range []string{"", ":26549", "0.0.0.0:1", "[::]:1", "tcp://example.org:123", "foo@bar:1", "a..b:1", "foo:0", "bad:65536", "a:1/x", "host:-1", "host:000001", "x:1?foo", "fe80::1:80", "[not-ip]:80", "example.org:abc"} {
		if ValidPushAddress(addr, true) {
			t.Errorf("invalid public address accepted: %s", addr)
		}
	}
	for _, args := range [][]string{{"--push-bind", "127.0.0.1:0"}, {"--push-max-connections", "0"}} {
		if _, err := Load(args, nil, io.Discard); err == nil {
			t.Errorf("invalid listener default accepted while disabled: %v", args)
		}
	}
}

func TestPushWSSSettings(t *testing.T) {
	for _, addr := range []string{"wss://relay.example.org/v2/push", "wss://[2001:db8::1]:8443/v2/push", "wss://127.0.0.1:443/v2/push"} {
		if !ValidWSSURL(addr) {
			t.Errorf("valid address rejected: %q", addr)
		}
	}
	for _, addr := range []string{"ws://relay/v2/push", "wss://host:0/v2/push", "wss://host:/v2/push", "wss://u@relay/v2/push", "wss://relay/v2/push?", "wss://relay/v2/push#", "wss://relay/v2/%70ush", "wss://[::]/v2/push", "wss://relay/v2/push/", "wss://relay/v2/push?token=x", "wss://relay:65536/v2/push"} {
		if ValidWSSURL(addr) {
			t.Errorf("invalid address accepted: %q", addr)
		}
	}
	for _, arg := range []string{"--push-ws-bind=host", "--push-ws-trusted-proxies=unknown", "--push-ws-trusted-proxies=10.1.0.0/33"} {
		if _, err := Load([]string{arg}, nil, io.Discard); err == nil {
			t.Errorf("accepted %q", arg)
		}
	}
}
