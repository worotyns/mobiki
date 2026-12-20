package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/seed"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

func runSeed(args []string) error {
	fs := flag.NewFlagSet("mobiki seed", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var (
		configPath = fs.String("config", "config.json", "path to JSON configuration file (defaults are used if missing)")
		dataFlag   = fs.String("data", "", "override data_dir from config")
		langFlag   = fs.String("lang", seed.LangPL, "seed language: pl, en, or all")
		dryRun     = fs.Bool("dry-run", false, "report what would be created without writing anything")
	)
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "Usage: mobiki seed [flags]")
		fmt.Fprintln(out)
		fmt.Fprintf(out, "Publish built-in starter pages (%s) as the system author %s (%s).\n",
			strings.Join(seed.SupportedLanguages(), ", "), seed.SystemAuthorID, seed.SystemAuthorName)
		fmt.Fprintln(out, "Run this while the Mobiki server is stopped: edit locks live in memory and")
		fmt.Fprintln(out, "seed writes directly to the same data_dir as the server.")
		fmt.Fprintln(out, "Existing pages and user drafts are skipped and never overwritten; rerunning is safe.")
		fmt.Fprintln(out, "The system author has no passkeys and cannot sign in.")
		fmt.Fprintln(out)
		fmt.Fprintln(out, "Flags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (usage: mobiki seed [flags])", fs.Arg(0))
	}
	langs, err := seed.ExpandLanguages(*langFlag)
	if err != nil {
		return fmt.Errorf("seed: %w", err)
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

	var svc *wiki.Service
	if !*dryRun {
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
		assetStore, err := assets.NewStore(cfg.DataDir, cfg.MaxAssetBytes, assets.WithMaxVideoBytes(cfg.MaxVideoBytes))
		if err != nil {
			return fmt.Errorf("initialize asset store: %w", err)
		}
		svc, err = wiki.New(cfg, pages, drafts, assetStore)
		if err != nil {
			return fmt.Errorf("initialize wiki service: %w", err)
		}
		if err := svc.Load(); err != nil {
			return fmt.Errorf("load wiki data: %w", err)
		}
		for path, msg := range svc.BrokenPages() {
			fmt.Fprintf(os.Stderr, "mobiki seed: warning: corrupt page %q: %s\n", path, msg)
		}
	}

	ctx := context.Background()
	for _, lang := range langs {
		report, err := seed.Apply(ctx, svc, seed.Options{
			DataDir: cfg.DataDir,
			Lang:    lang,
			DryRun:  *dryRun,
		})
		if err != nil {
			return fmt.Errorf("seed %s: %w", lang, err)
		}
		printSeedReport(os.Stdout, report)
	}
	return nil
}

func printSeedReport(w io.Writer, report *seed.Report) {
	fmt.Fprintf(w, "seed %s (author %s: %s)\n", report.Lang, report.AuthorID, report.AuthorStatus)
	for _, res := range report.Results {
		switch res.Status {
		case seed.StatusCreated:
			fmt.Fprintf(w, "  created  %s - %s (revision %d, page %s)\n", res.Path, res.Title, res.Revision, res.PageID)
		case seed.StatusSkipped:
			fmt.Fprintf(w, "  skipped  %s - %s (%s)\n", res.Path, res.Title, res.Reason)
		case seed.StatusWouldCreate:
			fmt.Fprintf(w, "  create?  %s - %s (dry run)\n", res.Path, res.Title)
		default:
			fmt.Fprintf(w, "  %s  %s - %s\n", res.Status, res.Path, res.Title)
		}
	}
	if report.DryRun {
		fmt.Fprintf(w, "summary: %d would be created, %d skipped (dry run; no changes written)\n", report.WouldCreate(), report.Skipped())
		return
	}
	fmt.Fprintf(w, "summary: %d created, %d skipped\n", report.Created(), report.Skipped())
}
