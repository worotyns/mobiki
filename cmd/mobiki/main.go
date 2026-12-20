// Command mobiki runs the Mobiki wiki server as a single process.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
	"github.com/worotyns/mobiki/web"
)

// version is injected at build time via -ldflags "-X main.version=...".
// Release builds pass the git tag; local builds keep "dev".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mobiki:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "seed":
			return runSeed(args[1:])
		case "worker":
			return runWorker(args[1:])
		}
	}
	fs := flag.NewFlagSet("mobiki", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var (
		configPath  = fs.String("config", "config.json", "path to JSON configuration file (defaults are used if missing)")
		addrFlag    = fs.String("addr", "", "override listen_addr from config")
		dataFlag    = fs.String("data", "", "override data_dir from config")
		showVersion = fs.Bool("version", false, "print version and exit")
	)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: mobiki [flags]\n       mobiki seed [flags]\n       mobiki worker assets [--once] [flags]\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *showVersion {
		fmt.Println("mobiki", version)
		return nil
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.LoadOrDefault(*configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if *addrFlag != "" {
		cfg.ListenAddr = *addrFlag
	}
	if *dataFlag != "" {
		cfg.DataDir = *dataFlag
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}

	if err := config.InitDataDir(cfg.DataDir); err != nil {
		return fmt.Errorf("initialize data dir: %w", err)
	}

	pages, err := storage.NewPageStore(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("initialize page store: %w", err)
	}
	drafts, err := storage.NewDraftStore(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("initialize draft store: %w", err)
	}
	assetStore, err := openAssetStore(cfg)
	if err != nil {
		return fmt.Errorf("initialize asset store: %w", err)
	}

	authSvc, err := auth.NewService(auth.Config{
		DataDir:         cfg.DataDir,
		SiteName:        cfg.SiteName,
		BaseURL:         cfg.BaseURL,
		SessionTTL:      cfg.SessionTTLDuration,
		CookieSecure:    cfg.SecureCookies(),
		InsecureCookies: cfg.IsHTTPS() && !cfg.SecureCookies(),
	})
	if err != nil {
		return fmt.Errorf("initialize auth service: %w", err)
	}

	wikiSvc, err := wiki.New(cfg, pages, drafts, assetStore, wiki.WithLogger(logger))
	if err != nil {
		return fmt.Errorf("initialize wiki service: %w", err)
	}
	if err := wikiSvc.Load(); err != nil {
		return fmt.Errorf("load wiki data: %w", err)
	}
	broken := wikiSvc.BrokenPages()
	for path, msg := range broken {
		logger.Error("corrupt page data detected at startup", "path", path, "error", msg)
	}

	workerLauncher := newUploadWorkerLauncher(*configPath, cfg.DataDir)
	webSrv, err := web.New(cfg, wikiSvc, authSvc, assetStore,
		web.WithLogger(logger),
		web.WithWorkerLauncher(workerLauncher),
	)
	if err != nil {
		return fmt.Errorf("initialize web server: %w", err)
	}
	// Resume pending upload jobs left behind by a restart/crash in a worker
	// subprocess rather than blocking server startup.
	if pending, err := webSrv.UploadJobs().HasPending(); err == nil && pending {
		if err := workerLauncher(""); err != nil {
			logger.Warn("could not launch upload worker for pending jobs", "error", err)
		}
	}

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           webSrv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	ln, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpSrv.Serve(ln)
	}()

	logger.Info("mobiki starting",
		"version", version,
		"site_name", cfg.SiteName,
		"base_url", cfg.BaseURL,
		"listen_addr", ln.Addr().String(),
		"data_dir", cfg.DataDir,
		"pages", len(wikiSvc.AllPages()),
		"broken_pages", len(broken),
	)

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			_ = httpSrv.Close()
			return fmt.Errorf("shutdown: %w", err)
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}
}
