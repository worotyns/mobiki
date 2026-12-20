package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/config"
)

func openAssetStore(cfg config.Config) (*assets.Store, error) {
	opts := []assets.Option{assets.WithMaxVideoBytes(cfg.MaxVideoBytes)}
	if cfg.AssetStorage.Backend == config.AssetStorageS3 {
		s3 := cfg.AssetStorage.S3
		backend, err := assets.NewS3Backend(context.Background(), assets.S3Config{
			Endpoint:  s3.Endpoint,
			Bucket:    s3.Bucket,
			Region:    s3.Region,
			Prefix:    s3.Prefix,
			PathStyle: s3.EffectivePathStyle(),
		})
		if err != nil {
			return nil, err
		}
		opts = append(opts, assets.WithBackend(backend))
	}
	return assets.NewStore(cfg.DataDir, cfg.MaxAssetBytes, opts...)
}

// newUploadWorkerLauncher returns a launcher that starts a detached worker
// subprocess for asynchronous upload jobs. The child inherits the parent
// environment (including S3 secrets) and runs `mobiki worker assets --once`.
func newUploadWorkerLauncher(configPath, dataDir string) func(string) error {
	exe, exeErr := os.Executable()
	return func(string) error {
		if exeErr != nil {
			return fmt.Errorf("resolve executable: %w", exeErr)
		}
		cmd := exec.Command(exe, "worker", "assets", "--once", "-config", configPath, "-data", dataDir)
		cmd.Stdin = nil
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() {
			_ = cmd.Wait()
		}()
		return nil
	}
}

func runWorker(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: mobiki worker assets [--once] [-config path] [-data dir]")
	}
	switch args[0] {
	case "assets":
		return runWorkerAssets(args[1:])
	default:
		return fmt.Errorf("unknown worker %q (usage: mobiki worker assets [--once] [-config path] [-data dir])", args[0])
	}
}

func runWorkerAssets(args []string) error {
	fs := flag.NewFlagSet("mobiki worker assets", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var (
		configPath = fs.String("config", "config.json", "path to JSON configuration file (defaults are used if missing)")
		dataFlag   = fs.String("data", "", "override data_dir from config")
		once       = fs.Bool("once", false, "process currently pending upload jobs and exit")
	)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: mobiki worker assets [flags]\n\nProcesses asynchronous asset upload jobs from <data_dir>/upload-jobs.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (usage: mobiki worker assets [flags])", fs.Arg(0))
	}
	cfg, err := config.LoadOrDefault(*configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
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
	store, err := openAssetStore(cfg)
	if err != nil {
		return fmt.Errorf("initialize asset store: %w", err)
	}
	manager, err := assets.NewJobManager(cfg.DataDir, store)
	if err != nil {
		return fmt.Errorf("initialize upload jobs: %w", err)
	}
	if *once {
		count, err := manager.ProcessPending(context.Background())
		if err != nil {
			return fmt.Errorf("process upload jobs: %w", err)
		}
		logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
		logger.Info("upload worker finished", "processed", count, "once", true)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	for {
		count, err := manager.ProcessPending(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return fmt.Errorf("process upload jobs: %w", err)
		}
		if count > 0 {
			logger.Info("upload worker processed jobs", "count", count)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}
