package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/pprof"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/app"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
	"github.com/luoye663/NotifyRelay/internal/update"
)

func main() {
	update.TrialWatchdog()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := execute(ctx, os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv); err != nil {
		if err == update.ErrRestart {
			os.Exit(update.RestartCode)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func execute(ctx context.Context, args []string, stdout, stderr io.Writer, lookup config.LookupEnv) error {
	if len(args) == 0 {
		return errors.New("usage: notifyd <serve|agent|healthcheck|version|doctor|migrate|backup>")
	}
	switch args[0] {
	case "agent":
		return runAgent(ctx, args[1:], stderr, lookup)
	case "serve":
		return runServe(ctx, args[1:], stderr, lookup)
	case "version":
		if len(args) != 1 {
			return errors.New("usage: notifyd version")
		}
		info := buildinfo.Current()
		_, err := fmt.Fprintf(stdout, "notifyd %s\ncommit: %s\nbuild time: %s\nGo: %s\nSQLite: %s\nSQLite driver: %s\n", info.Version, info.Commit, info.BuildTime, info.GoVersion, info.SQLite, info.SQLiteDriver)
		return err
	case "healthcheck":
		return runHealthcheck(ctx, args[1:], stderr)
	case "doctor":
		return runDoctor(ctx, args[1:], stdout, stderr)
	case "migrate":
		return runMigrate(ctx, args[1:], stdout, stderr)
	case "backup":
		return runBackup(ctx, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func runHealthcheck(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	url := fs.String("url", "http://127.0.0.1:8080/healthz", "")
	timeout := fs.Duration("timeout", 2*time.Second, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *timeout <= 0 {
		return errors.New("usage: notifyd healthcheck [--url URL] [--timeout DURATION]")
	}
	requestCtx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, *url, nil)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: unexpected HTTP status %d", response.StatusCode)
	}
	return nil
}

func runBackup(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "create" && args[0] != "verify") {
		return errors.New("usage: notifyd backup <create|verify>")
	}
	if args[0] == "verify" {
		fs := flag.NewFlagSet("backup verify", flag.ContinueOnError)
		fs.SetOutput(stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: notifyd backup verify PATH")
		}
		if err := maintenance.Verify(ctx, fs.Arg(0)); err != nil {
			return fmt.Errorf("backup verify: %w", err)
		}
		_, err := fmt.Fprintln(stdout, "backup verified: integrity_check=ok\nmaster.key is not included; back it up separately and securely")
		return err
	}
	fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", config.DefaultDataDir, "")
	output := fs.String("output", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *output == "" {
		return errors.New("usage: notifyd backup create --output PATH [--data-dir DIR]")
	}
	database, err := storage.Open(ctx, *dataDir)
	if err != nil {
		return fmt.Errorf("backup create: %w", err)
	}
	defer database.Close()
	if err := maintenance.CreateFile(ctx, database, *output); err != nil {
		return fmt.Errorf("backup create: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "backup created: %s\nintegrity_check=ok\nmaster.key is not included; back it up separately and securely\n", *output)
	return err
}

func runServe(ctx context.Context, args []string, stderr io.Writer, lookup config.LookupEnv) error {
	cfg, err := config.Load(args, lookup, stderr)
	if err != nil {
		return err
	}
	if update.NeedsLauncher() {
		return update.Launch(ctx, cfg.DataDir, append([]string{"serve"}, args...))
	}
	stopProfile, err := startHarnessCPUProfile(lookup)
	if err != nil {
		return err
	}
	defer stopProfile()
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("data_dir: create directory: %w", err)
	}
	logger := observability.NewLogger(stderr, cfg.LogLevel)
	masterKey, err := secrets.LoadMasterKey(cfg.DataDir, cfg.MasterKey)
	if err != nil {
		return fmt.Errorf("master key: %w", err)
	}
	secretManager, err := secrets.NewManager(masterKey)
	if err != nil {
		return fmt.Errorf("secret manager: %w", err)
	}
	database, err := storage.Open(ctx, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	listener, err := net.Listen("tcp", cfg.Bind)
	if err != nil {
		return errors.Join(fmt.Errorf("bind: listen on %s: %w", cfg.Bind, err), database.Close())
	}
	templateLocation, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		return errors.Join(fmt.Errorf("timezone: %w", err), listener.Close(), database.Close())
	}
	var socket string
	if lookup != nil {
		socket, _ = lookup("APP_AGENT_SOCKET")
	}
	application, err := app.New(logger, clock.System{}, ids.NewULIDGenerator(), database, secretManager, templateLocation, cfg.AllowPrivateWebhookTargets, httpapi.Config{
		BindLoopback: cfg.BindIsLoopback(), SetupToken: cfg.SetupToken, MetricsToken: cfg.MetricsToken,
	}, app.Options{AgentSocket: socket, Push: push.Options(cfg.Push)})
	if err != nil {
		return errors.Join(fmt.Errorf("initialize application: %w", err), listener.Close(), database.Close())
	}
	serveErr := application.Serve(ctx, listener)
	if closeErr := database.Close(); closeErr != nil {
		return errors.Join(serveErr, closeErr)
	}
	return serveErr
}

func startHarnessCPUProfile(lookup config.LookupEnv) (func(), error) {
	if lookup == nil {
		return func() {}, nil
	}
	harness, _ := lookup("NOTIFYRELAY_HARNESS")
	path, _ := lookup("NOTIFYRELAY_CPU_PROFILE")
	if harness != "1" || path == "" {
		return func() {}, nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cpu profile: %w", err)
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("cpu profile: %w", err)
	}
	return func() {
		pprof.StopCPUProfile()
		_ = file.Close()
	}, nil
}

func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", config.DefaultDataDir, "")
	full := fs.Bool("full", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: notifyd doctor [--full] [--data-dir DIR]")
	}
	report, err := storage.Doctor(ctx, *dataDir, *full)
	if err != nil {
		return fmt.Errorf("doctor: %w", err)
	}
	checkName := "quick_check"
	if *full {
		checkName = "integrity_check"
	}
	_, err = fmt.Fprintf(stdout, "data_dir: %s\npermissions: %04o\nfree_disk_bytes: %d\nsqlite_version: %s\njournal_mode: %s\nforeign_keys: %d\nsynchronous: %d\n%s: %s\n",
		report.DataDir, report.Permissions, report.FreeDiskBytes, report.Checks.SQLiteVersion,
		report.Checks.JournalMode, report.Checks.ForeignKeys, report.Checks.Synchronous,
		checkName, report.Checks.Integrity)
	return err
}

func runMigrate(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "status" && args[0] != "up") {
		return errors.New("usage: notifyd migrate <status|up> [--data-dir DIR]")
	}
	subcommand := args[0]
	fs := flag.NewFlagSet("migrate "+subcommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data-dir", config.DefaultDataDir, "")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: notifyd migrate <status|up> [--data-dir DIR]")
	}
	database, err := storage.Connect(ctx, *dataDir)
	if err != nil {
		return fmt.Errorf("migrate %s: %w", subcommand, err)
	}
	defer database.Close()
	if subcommand == "up" {
		if err := storage.Migrate(ctx, database.Write); err != nil {
			return fmt.Errorf("migrate up: %w", err)
		}
	}
	status, err := storage.Status(ctx, database.Read)
	if err != nil {
		return fmt.Errorf("migrate %s: %w", subcommand, err)
	}
	for _, item := range status {
		state := "pending"
		if item.Applied {
			state = "applied"
		}
		if _, err := fmt.Fprintf(stdout, "%04d_%s: %s\n", item.Version, item.Name, state); err != nil {
			return err
		}
	}
	return nil
}

func runAgent(ctx context.Context, args []string, stderr io.Writer, lookup config.LookupEnv) error {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	cfg, err := config.Load(args, func(name string) (string, bool) {
		value, found := lookup(name)
		if name == "APP_DATA_DIR" && !found {
			return "./agent-data", true
		}
		return value, found
	}, stderr)
	if err != nil {
		return err
	}
	if update.NeedsLauncher() {
		return update.Launch(ctx, cfg.DataDir, append([]string{"agent"}, args...))
	}
	master, _ := lookup("AGENT_MASTER")
	code, _ := lookup("AGENT_JOIN_CODE")
	return agent.Run(ctx, agent.Options{Master: master, Dir: cfg.DataDir, Code: code, Push: push.Options(cfg.Push)}, observability.NewLogger(stderr, cfg.LogLevel))
}
