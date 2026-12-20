package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/config"
)

func TestWorkerAssetsOnceProcessesPendingJob(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.MaxAssetBytes = 1 << 20
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := config.InitDataDir(dataDir); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"data_dir":"`+dataDir+`","max_asset_bytes":1048576}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := openAssetStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := assets.NewJobManager(dataDir, store)
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	jobID, err := assets.GenerateJobID()
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := manager.NewStagingFile(jobID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(png); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.CreateJob(assets.UploadJob{
		ID:       jobID,
		OwnerID:  "author-aaaaaa",
		Filename: "pixel.png",
		Size:     int64(len(png)),
	}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"worker", "assets", "--once", "-config", cfgPath, "-data", dataDir}); err != nil {
		t.Fatalf("worker assets --once: %v", err)
	}
	job, err := manager.LoadJob(jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != assets.JobStatusReady || job.Asset == nil || job.Asset.AssetID == "" {
		t.Fatalf("job after CLI worker = %+v", job)
	}
	if _, err := store.LoadMeta(job.Asset.AssetID); err != nil {
		t.Fatalf("asset not readable after CLI worker: %v", err)
	}
	stagingPath, _ := manager.StagingPath(jobID)
	if _, err := os.Lstat(stagingPath); !os.IsNotExist(err) {
		t.Fatalf("staging not cleaned: %v", err)
	}
}

func TestWorkerCLIErrors(t *testing.T) {
	if err := run([]string{"worker"}); err == nil {
		t.Fatal("expected error for missing worker subcommand")
	}
	if err := run([]string{"worker", "unknown"}); err == nil {
		t.Fatal("expected error for unknown worker")
	}
	if err := run([]string{"worker", "assets", "extra"}); err == nil {
		t.Fatal("expected error for extra worker argument")
	}
}
