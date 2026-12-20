package assets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func stageTestUpload(t *testing.T, m *JobManager, jobID string, data []byte) {
	t.Helper()
	f, _, err := m.NewStagingFile(jobID)
	if err != nil {
		t.Fatalf("NewStagingFile: %v", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		t.Fatalf("write staging: %v", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUploadJobLifecycleAndIdempotency(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	m, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("NewJobManager: %v", err)
	}
	// Private job layout permissions.
	for _, dir := range []string{filepath.Join(dataDir, "upload-jobs"), filepath.Join(dataDir, "upload-jobs", "staging")} {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %v, want 0700", dir, fi.Mode().Perm())
		}
	}

	jobID, err := GenerateJobID()
	if err != nil {
		t.Fatal(err)
	}
	stageTestUpload(t, m, jobID, pngBytes)
	stagingPath, _ := m.StagingPath(jobID)
	if fi, err := os.Stat(stagingPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("staging file mode = %v, err=%v", fi.Mode().Perm(), err)
	}
	job, err := m.CreateJob(UploadJob{ID: jobID, OwnerID: "author-1", Filename: "../../cat.png", Size: int64(len(pngBytes))})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if job.Status != JobStatusPending || job.OwnerID != "author-1" || job.Filename != "cat.png" || job.StagingID != jobID {
		t.Fatalf("job = %+v", job)
	}
	jobPath := filepath.Join(dataDir, "upload-jobs", jobID+".json")
	if fi, err := os.Stat(jobPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("job file mode = %v, err=%v", fi.Mode().Perm(), err)
	}
	if _, err := m.LoadJobForOwner(jobID, "author-1"); err != nil {
		t.Fatalf("LoadJobForOwner: %v", err)
	}
	if _, err := m.LoadJobForOwner(jobID, "author-other"); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("non-owner load = %v, want ErrJobNotFound", err)
	}
	if pending, err := m.HasPending(); err != nil || !pending {
		t.Fatalf("HasPending = %v, %v", pending, err)
	}

	count, err := m.ProcessPending(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("ProcessPending = %d, %v", count, err)
	}
	ready, err := m.LoadJob(jobID)
	if err != nil {
		t.Fatal(err)
	}
	if ready.Status != JobStatusReady || ready.Asset == nil || ready.Asset.AssetID == "" || ready.Asset.Filename != "cat.png" {
		t.Fatalf("ready job = %+v", ready)
	}
	if _, err := os.Lstat(stagingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging not cleaned after ready: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "upload-jobs", jobID+".claim")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("claim file left behind: %v", err)
	}
	meta, rc, err := store.OpenContent(ready.Asset.AssetID)
	if err != nil {
		t.Fatalf("OpenContent: %v", err)
	}
	data, readErr := io.ReadAll(rc)
	_ = rc.Close()
	if readErr != nil || meta.AssetID != ready.Asset.AssetID || !bytes.Equal(data, pngBytes) {
		t.Fatalf("stored content mismatch")
	}
	// Idempotent re-run does not create a second asset or job.
	count, err = m.ProcessPending(context.Background())
	if err != nil || count != 0 {
		t.Fatalf("second ProcessPending = %d, %v", count, err)
	}
	if err := m.ProcessJob(context.Background(), jobID); err != nil {
		t.Fatalf("ProcessJob on ready job: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "assets", "images"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("asset dir entries = %d, want 1", len(entries))
	}
	if pending, err := m.HasPending(); err != nil || pending {
		t.Fatalf("HasPending after processing = %v, %v", pending, err)
	}
}

func TestUploadJobErrorsAndStagingCleanup(t *testing.T) {
	store, dataDir := newTestStore(t, 64)
	m, err := NewJobManager(dataDir, store)
	if err != nil {
		t.Fatal(err)
	}
	// Unsupported type -> safe job error, no asset, staging removed.
	jobID, _ := GenerateJobID()
	stageTestUpload(t, m, jobID, []byte("<html><body><script>alert(1)</script></body></html>"))
	if _, err := m.CreateJob(UploadJob{ID: jobID, OwnerID: "author-1", Filename: "evil.html", Size: 49}); err != nil {
		t.Fatal(err)
	}
	// Too large text -> error.
	bigID, _ := GenerateJobID()
	stageTestUpload(t, m, bigID, bytes.Repeat([]byte("a"), 100))
	if _, err := m.CreateJob(UploadJob{ID: bigID, OwnerID: "author-1", Filename: "big.txt", Size: 100}); err != nil {
		t.Fatal(err)
	}
	count, err := m.ProcessPending(context.Background())
	if err != nil || count != 2 {
		t.Fatalf("ProcessPending = %d, %v", count, err)
	}
	for _, tc := range []struct {
		id   string
		code string
		msg  string
	}{
		{jobID, "unsupported_media_type", "Unsupported file type"},
		{bigID, "too_large", "File too large"},
	} {
		job, err := m.LoadJob(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status != JobStatusError || job.ErrorCode != tc.code || job.Error != tc.msg || job.Asset != nil {
			t.Fatalf("job %s = %+v", tc.id, job)
		}
		sp, _ := m.StagingPath(tc.id)
		if _, err := os.Lstat(sp); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("staging left after error: %v", err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dataDir, "assets", "attachments"))
	if len(entries) != 0 {
		t.Fatalf("rejected jobs created assets: %v", entries)
	}

	// Missing staging is recorded as a safe error on recovery.
	missingID, _ := GenerateJobID()
	f, _, err := m.NewStagingFile(missingID)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := m.CreateJob(UploadJob{ID: missingID, OwnerID: "author-1", Filename: "x.png"}); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveStaging(missingID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProcessPending(context.Background()); err != nil {
		t.Fatalf("ProcessPending missing staging: %v", err)
	}
	job, err := m.LoadJob(missingID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != JobStatusError || job.ErrorCode != "staging_missing" {
		t.Fatalf("missing staging job = %+v", job)
	}
}

func TestUploadJobClaimPreventsDoubleProcessing(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	m, err := NewJobManager(dataDir, store)
	if err != nil {
		t.Fatal(err)
	}
	jobID, _ := GenerateJobID()
	stageTestUpload(t, m, jobID, pngBytes)
	if _, err := m.CreateJob(UploadJob{ID: jobID, OwnerID: "author-1", Filename: "cat.png", Size: int64(len(pngBytes))}); err != nil {
		t.Fatal(err)
	}
	// A foreign claim blocks processing.
	claimed, err := m.claimJob(jobID)
	if err != nil || !claimed {
		t.Fatalf("claimJob = %v, %v", claimed, err)
	}
	if err := m.ProcessJob(context.Background(), jobID); err != nil {
		t.Fatalf("ProcessJob with claim held: %v", err)
	}
	job, _ := m.LoadJob(jobID)
	if job.Status != JobStatusPending {
		t.Fatalf("job processed despite foreign claim: %+v", job)
	}
	m.releaseClaim(jobID)

	// Concurrent ProcessJob calls result in exactly one asset.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- m.ProcessJob(context.Background(), jobID)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ProcessJob: %v", err)
		}
	}
	job, _ = m.LoadJob(jobID)
	if job.Status != JobStatusReady || job.Asset == nil {
		t.Fatalf("job after concurrent processing = %+v", job)
	}
	entries, _ := os.ReadDir(filepath.Join(dataDir, "assets", "images"))
	if len(entries) != 1 {
		t.Fatalf("concurrent processing created %d assets, want 1", len(entries))
	}
}

func TestUploadJobRecoveryAfterCrash(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	m, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	jobID, _ := GenerateJobID()
	stageTestUpload(t, m, jobID, pngBytes)
	if _, err := m.CreateJob(UploadJob{ID: jobID, OwnerID: "author-1", Filename: "cat.png", Size: int64(len(pngBytes))}); err != nil {
		t.Fatal(err)
	}
	// Simulate a worker crash after marking the job processing: status
	// processing + dead claim PID.
	job, _ := m.LoadJob(jobID)
	job.Status = JobStatusProcessing
	if err := m.saveJob(job); err != nil {
		t.Fatal(err)
	}
	claimPath := m.claimPath(jobID)
	if err := os.WriteFile(claimPath, []byte("99999999\n2026-02-03T04:05:06Z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Restarting (new manager) recovers the interrupted job back to pending.
	m2, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := m2.LoadJob(jobID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Status != JobStatusPending {
		t.Fatalf("recovered status = %q, want pending", recovered.Status)
	}
	if _, err := os.Lstat(claimPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale claim not removed: %v", err)
	}
	count, err := m2.ProcessPending(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("ProcessPending after recovery = %d, %v", count, err)
	}
	ready, _ := m2.LoadJob(jobID)
	if ready.Status != JobStatusReady {
		t.Fatalf("job after recovery processing = %+v", ready)
	}

	// Processing status without a claim is also recovered; missing staging
	// becomes a safe error instead of an infinite pending loop.
	missingID, _ := GenerateJobID()
	f, _, err := m2.NewStagingFile(missingID)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := m2.CreateJob(UploadJob{ID: missingID, OwnerID: "author-1", Filename: "x.png"}); err != nil {
		t.Fatal(err)
	}
	jobMissing, _ := m2.LoadJob(missingID)
	jobMissing.Status = JobStatusProcessing
	if err := m2.saveJob(jobMissing); err != nil {
		t.Fatal(err)
	}
	_ = m2.RemoveStaging(missingID)
	m3, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	failed, _ := m3.LoadJob(missingID)
	if failed.Status != JobStatusError || failed.ErrorCode != "staging_missing" {
		t.Fatalf("missing-staging recovery = %+v", failed)
	}

	// A live claim (our own PID) is left untouched by Recover.
	liveID, _ := GenerateJobID()
	stageTestUpload(t, m3, liveID, pngBytes)
	if _, err := m3.CreateJob(UploadJob{ID: liveID, OwnerID: "author-1", Filename: "cat.png", Size: int64(len(pngBytes))}); err != nil {
		t.Fatal(err)
	}
	jobLive, _ := m3.LoadJob(liveID)
	jobLive.Status = JobStatusProcessing
	if err := m3.saveJob(jobLive); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m3.claimPath(liveID), []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m3.Recover(); err != nil {
		t.Fatal(err)
	}
	stillProcessing, _ := m3.LoadJob(liveID)
	if stillProcessing.Status != JobStatusProcessing {
		t.Fatalf("live claim was reset: %+v", stillProcessing)
	}
	m3.releaseClaim(liveID)
}

func TestUploadJobCleanupExpiredAndOrphans(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	base := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	current := base
	m, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return current }))
	if err != nil {
		t.Fatal(err)
	}
	jobID, _ := GenerateJobID()
	stageTestUpload(t, m, jobID, pngBytes)
	if _, err := m.CreateJob(UploadJob{ID: jobID, OwnerID: "author-1", Filename: "cat.png", Size: int64(len(pngBytes))}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProcessPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	ready, _ := m.LoadJob(jobID)
	if ready.Status != JobStatusReady {
		t.Fatalf("status = %q", ready.Status)
	}
	// Orphan staging file with a syntactically valid id but no job.
	orphanID, _ := GenerateJobID()
	orphanPath := filepath.Join(dataDir, "upload-jobs", "staging", orphanID+".part")
	if err := os.WriteFile(orphanPath, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Before retention, the ready job stays visible and the orphan is cleaned.
	current = base.Add(time.Hour)
	m2, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return current }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(orphanPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan staging not cleaned: %v", err)
	}
	if _, err := m2.LoadJob(jobID); err != nil {
		t.Fatalf("ready job removed too early: %v", err)
	}
	// After retention, the ready job is removed -> status API returns 404.
	current = base.Add(DefaultUploadJobRetention + 2*time.Hour)
	m3, err := NewJobManager(dataDir, store, WithJobClock(func() time.Time { return current }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m3.LoadJob(jobID); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("expired ready job = %v, want ErrJobNotFound", err)
	}
}

func TestUploadJobRejectsSymlinkedJobAndStagingFiles(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	m, err := NewJobManager(dataDir, store)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	outsideJob := filepath.Join(outside, "outside.json")
	valid := []byte(`{"schema_version":1,"id":"job-aaaaaaaaaaaa","status":"ready","owner_id":"author-1","filename":"x.png","size":1}`)
	if err := os.WriteFile(outsideJob, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	jobID := "job-aaaaaaaaaaaa"
	if err := os.Symlink(outsideJob, filepath.Join(dataDir, "upload-jobs", jobID+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.LoadJob(jobID); err == nil {
		t.Fatal("LoadJob followed a symlinked job file")
	}
	if _, err := m.LoadJobForOwner(jobID, "author-1"); err == nil {
		t.Fatal("LoadJobForOwner followed a symlinked job file")
	}

	// Symlinked staging file is rejected by path validation and cannot be
	// opened or removed through the manager.
	outsideStaging := filepath.Join(outside, "staging.part")
	if err := os.WriteFile(outsideStaging, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	stageID := "job-bbbbbbbbbbbb"
	if err := os.Symlink(outsideStaging, filepath.Join(dataDir, "upload-jobs", "staging", stageID+".part")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StagingPath(stageID); err == nil {
		t.Fatal("StagingPath accepted a symlinked staging file")
	}
	if _, _, err := m.NewStagingFile(stageID); err == nil {
		t.Fatal("NewStagingFile accepted a symlinked staging file")
	}
	if _, err := os.Stat(outsideStaging); err != nil {
		t.Fatalf("outside staging file was touched: %v", err)
	}

	// Non-regular job file (directory) is rejected as corrupt, not read.
	dirID := "job-cccccccccccc"
	if err := os.Mkdir(filepath.Join(dataDir, "upload-jobs", dirID+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.LoadJob(dirID); !errors.Is(err, ErrJobCorrupt) {
		t.Fatalf("LoadJob directory = %v, want ErrJobCorrupt", err)
	}
}

func TestNewJobManagerRejectsSymlinkedRoots(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	if err := os.RemoveAll(filepath.Join(dataDir, "upload-jobs")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dataDir, "upload-jobs")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewJobManager(dataDir, store); err == nil {
		t.Fatal("NewJobManager accepted a symlinked upload-jobs directory")
	}
}
