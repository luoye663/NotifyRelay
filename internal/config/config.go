// Package config loads and validates process configuration.
package config

import (
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultBind      = "0.0.0.0:8080"
	DefaultDataDir   = "./data"
	DefaultLogLevel  = "info"
	DefaultLogFormat = "json"
	DefaultTimezone  = "Asia/Shanghai"
)

type Config struct {
	Bind                       string
	DataDir                    string
	LogLevel                   string
	LogFormat                  string
	MasterKey                  string
	SetupToken                 string
	MetricsToken               string
	Timezone                   string
	AllowPrivateWebhookTargets bool
}

func (c Config) BindIsLoopback() bool {
	host, _, err := net.SplitHostPort(c.Bind)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type LookupEnv func(string) (string, bool)

type FieldError struct {
	Field   string
	Message string
}

type ValidationErrors []FieldError

func (e ValidationErrors) Error() string {
	lines := make([]string, 0, len(e))
	for _, fieldErr := range e {
		lines = append(lines, fmt.Sprintf("configuration error: %s: %s", fieldErr.Field, fieldErr.Message))
	}
	return strings.Join(lines, "\n")
}

func Defaults() Config {
	return Config{
		Bind:      DefaultBind,
		DataDir:   DefaultDataDir,
		LogLevel:  DefaultLogLevel,
		LogFormat: DefaultLogFormat,
		Timezone:  DefaultTimezone,
	}
}

func Load(args []string, lookup LookupEnv, output io.Writer) (Config, error) {
	cfg := Defaults()
	environmentError := applyEnvironment(&cfg, lookup)

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.Usage = func() {}
	values := map[string]*string{}
	for _, item := range []struct {
		name string
	}{
		{"bind"},
		{"data-dir"},
		{"log-level"},
		{"log-format"},
		{"master-key"},
		{"setup-token"},
		{"metrics-token"},
		{"timezone"},
	} {
		value := ""
		values[item.name] = &value
		fs.StringVar(&value, item.name, "", "")
	}
	fs.BoolVar(&cfg.AllowPrivateWebhookTargets, "allow-private-webhook-targets", cfg.AllowPrivateWebhookTargets, "")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	destinations := map[string]*string{
		"bind": &cfg.Bind, "data-dir": &cfg.DataDir,
		"log-level": &cfg.LogLevel, "log-format": &cfg.LogFormat,
		"master-key": &cfg.MasterKey, "setup-token": &cfg.SetupToken,
		"metrics-token": &cfg.MetricsToken, "timezone": &cfg.Timezone,
	}
	privateFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "allow-private-webhook-targets" {
			privateFlagSet = true
			return
		}
		*destinations[f.Name] = *values[f.Name]
	})
	if environmentError != nil && !privateFlagSet {
		return Config{}, ValidationErrors{*environmentError}
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyEnvironment(cfg *Config, lookup LookupEnv) *FieldError {
	if lookup == nil {
		return nil
	}
	for _, item := range []struct {
		name string
		dest *string
	}{
		{"APP_BIND", &cfg.Bind},
		{"APP_DATA_DIR", &cfg.DataDir},
		{"APP_LOG_LEVEL", &cfg.LogLevel},
		{"APP_LOG_FORMAT", &cfg.LogFormat},
		{"APP_MASTER_KEY", &cfg.MasterKey},
		{"APP_SETUP_TOKEN", &cfg.SetupToken},
		{"APP_METRICS_TOKEN", &cfg.MetricsToken},
		{"APP_TIMEZONE", &cfg.Timezone},
	} {
		if value, ok := lookup(item.name); ok {
			*item.dest = value
		}
	}
	if value, ok := lookup("APP_ALLOW_PRIVATE_WEBHOOK_TARGETS"); ok {
		switch value {
		case "true":
			cfg.AllowPrivateWebhookTargets = true
		case "false":
			cfg.AllowPrivateWebhookTargets = false
		default:
			return &FieldError{"allow_private_webhook_targets", "must be true or false"}
		}
	}
	return nil
}

func (c Config) Validate() error {
	var errors ValidationErrors
	_, portText, err := net.SplitHostPort(c.Bind)
	if err != nil {
		errors = append(errors, FieldError{"bind", "must be a host:port address"})
	} else {
		port, portErr := strconv.Atoi(portText)
		if portErr != nil || port < 1 || port > 65535 {
			errors = append(errors, FieldError{"bind", "port must be between 1 and 65535"})
		}
	}
	if strings.TrimSpace(c.DataDir) == "" {
		errors = append(errors, FieldError{"data_dir", "must not be empty"})
	}
	if c.LogLevel != "debug" && c.LogLevel != "info" && c.LogLevel != "warn" && c.LogLevel != "error" {
		errors = append(errors, FieldError{"log_level", "must be one of debug, info, warn, error"})
	}
	if c.LogFormat != "json" {
		errors = append(errors, FieldError{"log_format", "must be json"})
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		errors = append(errors, FieldError{"timezone", "must name a valid IANA time zone"})
	}
	if len(errors) != 0 {
		return errors
	}
	return nil
}
