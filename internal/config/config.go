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

type Push struct {
	Enabled          bool
	Bind, PublicAddr string
	MaxConnections   int
}

type Config struct {
	Push                       Push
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
		Push:      Push{Bind: "0.0.0.0:26549", MaxConnections: 2000},
		DataDir:   DefaultDataDir,
		LogLevel:  DefaultLogLevel,
		LogFormat: DefaultLogFormat,
		Timezone:  DefaultTimezone,
	}
}

func Load(args []string, lookup LookupEnv, output io.Writer) (Config, error) {
	cfg := Defaults()
	environmentError := applyEnvironment(&cfg, lookup)
	env := func(key, fallback string) string {
		if lookup != nil {
			if v, ok := lookup(key); ok {
				return v
			}
		}
		return fallback
	}

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(output)
	fs.StringVar(&cfg.Push.Bind, "push-bind", env("APP_PUSH_BIND", cfg.Push.Bind), "")
	fs.StringVar(&cfg.Push.PublicAddr, "push-public-addr", env("APP_PUSH_PUBLIC_ADDR", ""), "")
	maxConns := fs.String("push-max-connections", env("APP_PUSH_MAX_CONNECTIONS", strconv.Itoa(cfg.Push.MaxConnections)), "")
	enabled := env("APP_PUSH_ENABLED", "false")
	fs.BoolVar(&cfg.Push.Enabled, "push-enabled", enabled == "true", "")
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
	var err error
	cfg.Push.MaxConnections, err = strconv.Atoi(*maxConns)
	if err != nil {
		return Config{}, ValidationErrors{{"push_max_connections", "must be an integer"}}
	}
	privateFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if strings.HasPrefix(f.Name, "push-") {
			if f.Name == "push-enabled" {
				enabled = f.Value.String()
			}
			return
		}
		if f.Name == "allow-private-webhook-targets" {
			privateFlagSet = true
			return
		}
		*destinations[f.Name] = *values[f.Name]
	})
	if enabled != "true" && enabled != "false" {
		return Config{}, ValidationErrors{{"push_enabled", "must be true or false"}}
	}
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
	if c.Push.Enabled {
		for _, field := range []struct{ name, addr string }{{"push_bind", c.Push.Bind}, {"push_public_addr", c.Push.PublicAddr}} {
			host, port, splitErr := net.SplitHostPort(field.addr)
			n, parseErr := strconv.Atoi(port)
			if splitErr != nil || parseErr != nil || n < 1 || n > 65535 || strings.ContainsAny(host, " /?#@\r\n\t") || len(host) > 253 || (field.name == "push_public_addr" && (host == "" || net.ParseIP(host).IsUnspecified())) {
				errors = append(errors, FieldError{field.name, "must be a valid host:port address"})
			}
		}
		if c.Push.MaxConnections < 1 || c.Push.MaxConnections > 1000000 {
			errors = append(errors, FieldError{"push_max_connections", "must be between 1 and 1000000"})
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
