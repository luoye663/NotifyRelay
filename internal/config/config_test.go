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
	if cfg.Bind != "0.0.0.0:8080" || cfg.DataDir != "./data" || cfg.LogLevel != "info" || cfg.LogFormat != "json" || cfg.Timezone != "Asia/Shanghai" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestFlagOverridesEnvironment(t *testing.T) {
	env := map[string]string{"APP_BIND": "127.0.0.1:9000", "APP_DATA_DIR": "from-env"}
	lookup := func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
	cfg, err := Load([]string{"--bind", "127.0.0.1:9001", "--data-dir", "from-flag"}, lookup, io.Discard)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Bind != "127.0.0.1:9001" || cfg.DataDir != "from-flag" {
		t.Fatalf("flags did not override environment: %+v", cfg)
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
