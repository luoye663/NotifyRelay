package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/yourname/notifyrelay/internal/app"
	"github.com/yourname/notifyrelay/internal/buildinfo"
	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/config"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/observability"
)

var errNotImplemented = errors.New("not implemented in current phase")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := execute(ctx, os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer, lookup config.LookupEnv) error {
	if len(args) == 0 {
		return errors.New("usage: notifyd <serve|version|doctor|migrate|backup>")
	}
	switch args[0] {
	case "serve":
		return runServe(ctx, args[1:], stderr, lookup)
	case "version":
		if len(args) != 1 {
			return errors.New("usage: notifyd version")
		}
		info := buildinfo.Current()
		_, err := fmt.Fprintf(stdout, "notifyd %s\ncommit: %s\nbuild time: %s\n", info.Version, info.Commit, info.BuildTime)
		return err
	case "doctor":
		return placeholder(args, "doctor")
	case "migrate":
		return placeholderSubcommand(args, "migrate", "status", "up")
	case "backup":
		return placeholderSubcommand(args, "backup", "create", "verify")
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func runServe(ctx context.Context, args []string, stderr io.Writer, lookup config.LookupEnv) error {
	cfg, err := config.Load(args, lookup, stderr)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("data_dir: create directory: %w", err)
	}
	listener, err := net.Listen("tcp", cfg.Bind)
	if err != nil {
		return fmt.Errorf("bind: listen on %s: %w", cfg.Bind, err)
	}
	logger := observability.NewLogger(stderr, cfg.LogLevel)
	application := app.New(logger, clock.System{}, ids.NewULIDGenerator())
	return application.Serve(ctx, listener)
}

func placeholder(args []string, command string) error {
	if len(args) < 1 || args[0] != command {
		return fmt.Errorf("usage: notifyd %s", command)
	}
	return fmt.Errorf("%s: %w", command, errNotImplemented)
}

func placeholderSubcommand(args []string, command string, allowed ...string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: notifyd %s <%s>", command, joinOr(allowed))
	}
	for _, subcommand := range allowed {
		if args[1] == subcommand {
			return fmt.Errorf("%s %s: %w", command, subcommand, errNotImplemented)
		}
	}
	return fmt.Errorf("usage: notifyd %s <%s>", command, joinOr(allowed))
}

func joinOr(values []string) string {
	result := ""
	for index, value := range values {
		if index != 0 {
			result += "|"
		}
		result += value
	}
	return result
}
