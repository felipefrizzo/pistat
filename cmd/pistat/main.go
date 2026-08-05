// Command pistat serves live system metrics for a single host.
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/felipefrizzo/pistat/internal/collector"
	"github.com/felipefrizzo/pistat/internal/config"
	"github.com/felipefrizzo/pistat/internal/process"
	"github.com/felipefrizzo/pistat/internal/sampler"
	"github.com/felipefrizzo/pistat/internal/server"
	"github.com/felipefrizzo/pistat/internal/store"
	"github.com/felipefrizzo/pistat/web"
)

// version is set at link time by the release build.
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "pistat: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	options, err := parseFlags()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: options.logLevel}))

	if options.showVersion {
		fmt.Printf("pistat %s\n", version)
		return nil
	}

	cfg, err := loadConfig(options, log)
	if err != nil {
		return err
	}

	collectors, unsupported, err := collector.Build(options.root, cfg.Collectors)
	if err != nil {
		return fmt.Errorf("build collectors: %w", err)
	}
	if len(collectors) == 0 {
		return fmt.Errorf("no collectors are supported on this host")
	}
	if len(unsupported) > 0 {
		log.Info("collectors unavailable on this host", "collectors", unsupported)
	}

	series := collector.AllSeries(collectors)
	ring := store.New(series, store.DefaultConfig())
	hub := server.NewHub()
	procs := process.New(options.root, 5*time.Second)

	log.Info("starting",
		"version", version,
		"listen", cfg.Listen,
		"tls", cfg.TLSEnabled(),
		"collectors", collectorNames(collectors),
		"series", len(series))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go sampler.New(collectors, ring, hub, options.interval, log).Run(ctx)
	go procs.Run(ctx)

	httpServer := server.New(server.Options{
		Addr:      cfg.Listen,
		Token:     cfg.Token,
		TLSCert:   cfg.TLSCert,
		TLSKey:    cfg.TLSKey,
		Ring:      ring,
		Hub:       hub,
		Processes: procs,
		UI:        web.FS(),
		Log:       log,
	})

	if err := httpServer.ListenAndServe(ctx); err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	log.Info("stopped")
	return nil
}

// loadConfig resolves configuration with flags outranking the environment,
// which outranks the file, which outranks the defaults.
func loadConfig(options options, log *slog.Logger) (config.Config, error) {
	cfg, err := config.Load(options.configPath)
	if err != nil {
		return cfg, err
	}

	cfg.ApplyEnv(os.Getenv)
	options.applyTo(&cfg)

	generated, err := cfg.EnsureToken()
	if err != nil {
		return cfg, err
	}

	if generated {
		if err := cfg.Save(options.configPath); err != nil {
			return cfg, fmt.Errorf("persist generated token: %w", err)
		}

		// Printed once, and only once: after this the operator reads it back
		// from the log or from the configuration file.
		log.Info("generated a new access token",
			"token", cfg.Token,
			"config", options.configPath)
	}

	if !cfg.TLSEnabled() {
		log.Warn("serving over plain HTTP — the session cookie crosses the network in the clear",
			"hint", "set tls_cert and tls_key, or put pistat behind a TLS-terminating proxy")
	}

	return cfg, nil
}

func collectorNames(collectors []collector.Collector) []string {
	names := make([]string, len(collectors))
	for i, c := range collectors {
		names[i] = c.Name()
	}
	return names
}

// options are the command-line flags. Only flags the operator actually passed
// override the configuration file, which is why they are tracked separately.
type options struct {
	configPath  string
	listen      string
	tlsCert     string
	tlsKey      string
	interval    time.Duration
	root        fs.FS
	logLevel    slog.Level
	showVersion bool

	set map[string]bool
}

func parseFlags() (options, error) {
	var (
		opts     options
		rootPath string
		verbose  bool
	)

	flags := flag.NewFlagSet("pistat", flag.ExitOnError)
	flags.StringVar(&opts.configPath, "config", config.DefaultPath, "path to the configuration file")
	flags.StringVar(&opts.listen, "listen", "", "address to bind, as host:port")
	flags.StringVar(&opts.tlsCert, "tls-cert", "", "path to a TLS certificate")
	flags.StringVar(&opts.tlsKey, "tls-key", "", "path to a TLS private key")
	flags.DurationVar(&opts.interval, "interval", time.Second, "sampling interval")
	flags.StringVar(&rootPath, "root", "/", "filesystem root to read /proc and /sys from, for testing against captured fixtures")
	flags.BoolVar(&verbose, "verbose", false, "log at debug level")
	flags.BoolVar(&opts.showVersion, "version", false, "print the version and exit")

	if err := flags.Parse(os.Args[1:]); err != nil {
		return opts, err
	}

	opts.set = make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { opts.set[f.Name] = true })

	opts.configPath = config.ResolvePath(opts.configPath, opts.set["config"])

	opts.logLevel = slog.LevelInfo
	if verbose {
		opts.logLevel = slog.LevelDebug
	}

	info, err := os.Stat(rootPath)
	if err != nil {
		return opts, fmt.Errorf("root %s: %w", rootPath, err)
	}
	if !info.IsDir() {
		return opts, fmt.Errorf("root %s is not a directory", rootPath)
	}
	opts.root = os.DirFS(rootPath)

	return opts, nil
}

func (o options) applyTo(cfg *config.Config) {
	if o.set["listen"] {
		cfg.Listen = o.listen
	}
	if o.set["tls-cert"] {
		cfg.TLSCert = o.tlsCert
	}
	if o.set["tls-key"] {
		cfg.TLSKey = o.tlsKey
	}
}
