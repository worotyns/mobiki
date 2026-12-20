package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
)

func TestAsyncUploadJobLifecycleStatusAndServing(t *testing.T) {
	var launched []string
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 4096
		c.uploadThreshold = 32 // tiny PNG (68 bytes) goes async
		c.workerLauncher = func(jobID string) error {
			launched = append(launched, jobID)
			return nil
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	sess, cookie := env.sessionFor("author-aaaaaa")
	otherSess, otherCookie := env.sessionFor("author-bbbbbb")

	png := tinyPNG(t)
	rec := env.uploadAsset(sess, cookie, "pixel image.png", png)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async upload = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("202 Cache-Control = %q", got)
	}
	out := decodeJSONBody(t, rec)
	jobID, _ := out["id"].(string)
	if !strings.HasPrefix(jobID, "job-") || out["status"] != "pending" || out["status_url"] != "/api/assets/uploads/"+jobID {
		t.Fatalf("202 response = %v", out)
	}
	if len(launched) != 1 || launched[0] != jobID {
		t.Fatalf("launched = %v", launched)
	}
	// Staging is private (0600 file, 0700 dir) and still present before the worker runs.
	stagingPath := filepath.Join(env.dir, "upload-jobs", "staging", jobID+".part")
	if fi, err := os.Stat(stagingPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("staging file mode = %v err=%v", fi.Mode().Perm(), err)
	}
	if fi, err := os.Stat(filepath.Join(env.dir, "upload-jobs", "staging")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("staging dir mode = %v err=%v", fi.Mode().Perm(), err)
	}

	// Status: owner sees pending; anonymous -> 401; other author -> 404.
	statusURL := "/api/assets/uploads/" + jobID
	rec = env.get(statusURL, cookie)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
	status := decodeJSONBody(t, rec)
	if status["id"] != jobID || status["status"] != "pending" {
		t.Fatalf("pending status = %v", status)
	}
	if _, hasAsset := status["asset"]; hasAsset {
		t.Fatalf("pending status included asset: %v", status)
	}
	if rec := env.get(statusURL); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", rec.Code)
	}
	rec = env.doRequest(http.MethodGet, statusURL, nil, "", []*http.Cookie{otherCookie}, map[string]string{"X-CSRF-Token": otherSess.CSRFToken}, "")
	if rec.Code != http.StatusNotFound || decodeJSONBody(t, rec)["code"] != "not_found" {
		t.Fatalf("other owner status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := env.get("/api/assets/uploads/not-a-job", cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("invalid job status = %d, want 404", rec.Code)
	}
	if rec := env.get("/api/assets/uploads/"+jobID+"/extra", cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("extra path status = %d, want 404", rec.Code)
	}

	// Worker processes pending jobs. Status becomes ready with the asset object.
	count, err := env.srv.UploadJobs().ProcessPending(context.Background())
	if err != nil || count != 1 {
		t.Fatalf("ProcessPending = %d, %v", count, err)
	}
	rec = env.get(statusURL, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("ready status = %d body=%s", rec.Code, rec.Body.String())
	}
	status = decodeJSONBody(t, rec)
	if status["status"] != "ready" {
		t.Fatalf("status = %v", status)
	}
	asset, _ := status["asset"].(map[string]any)
	assetID, _ := asset["id"].(string)
	if !strings.HasPrefix(assetID, "asset-") || asset["url"] != "/assets/"+assetID ||
		asset["kind"] != "image" || asset["content_type"] != "image/png" || asset["size"] != float64(len(png)) {
		t.Fatalf("ready asset = %v", asset)
	}
	if _, err := os.Lstat(stagingPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging not cleaned: %v", err)
	}

	// Proxied asset read + HEAD use the same safe headers.
	rec = env.get("/assets/" + assetID)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), png) {
		t.Fatalf("GET asset = %d body len=%d", rec.Code, rec.Body.Len())
	}
	for header, want := range map[string]string{
		"Content-Type":           "image/png",
		"Content-Disposition":    `inline; filename="pixel image.png"`,
		"Cache-Control":          "public, max-age=31536000, immutable",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
	rec = env.doRequest(http.MethodHead, "/assets/"+assetID, nil, "", nil, nil, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != fmt.Sprintf("%d", len(png)) {
		t.Fatalf("HEAD asset = %d len=%d headers=%v", rec.Code, rec.Body.Len(), rec.Header())
	}

	// Repeating processing is idempotent.
	if count, err := env.srv.UploadJobs().ProcessPending(context.Background()); err != nil || count != 0 {
		t.Fatalf("second ProcessPending = %d, %v", count, err)
	}
}

func readJobsDir(t *testing.T, dir string) []assets.UploadJob {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "upload-jobs"))
	if err != nil {
		t.Fatalf("read upload-jobs: %v", err)
	}
	var jobs []assets.UploadJob
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "upload-jobs", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var job assets.UploadJob
		if err := json.Unmarshal(data, &job); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	return jobs
}

func TestAsyncUploadJobErrorSpawnFailureAnd413Cleanup(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 1024
		c.maxVideoBytes = 2048
		c.uploadThreshold = 1
		c.workerLauncher = func(string) error { return nil }
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Unsupported file goes through a job and ends in a safe error status.
	html := []byte("<html><body><script>alert(1)</script></body></html>")
	rec := env.uploadAsset(sess, cookie, "evil.html", html)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async invalid upload = %d body=%s", rec.Code, rec.Body.String())
	}
	jobID := decodeJSONBody(t, rec)["id"].(string)
	if count, err := env.srv.UploadJobs().ProcessPending(context.Background()); err != nil || count != 1 {
		t.Fatalf("ProcessPending = %d, %v", count, err)
	}
	rec = env.get("/api/assets/uploads/"+jobID, cookie)
	status := decodeJSONBody(t, rec)
	if status["status"] != "error" || status["error"] != "Unsupported file type" || status["code"] != "unsupported_media_type" {
		t.Fatalf("error status = %v", status)
	}
	if _, hasAsset := status["asset"]; hasAsset {
		t.Fatalf("error status included asset: %v", status)
	}
	stagingDir := filepath.Join(env.dir, "upload-jobs", "staging")
	if entries, _ := os.ReadDir(stagingDir); len(entries) != 0 {
		t.Fatalf("staging left after job error: %v", entries)
	}

	// Oversized body during streaming -> 413 and no job/staging leftovers.
	big := bytes.Repeat([]byte("a"), 4096)
	rec = env.uploadAsset(sess, cookie, "huge.txt", big)
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "too_large" {
		t.Fatalf("oversized async = %d body=%s", rec.Code, rec.Body.String())
	}
	if entries, _ := os.ReadDir(stagingDir); len(entries) != 0 {
		t.Fatalf("staging left after 413: %v", entries)
	}

	// Worker launch failure -> 500, job recorded as safe error, staging cleaned.
	var jobsBefore int
	launchErrEnv := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 4096
		c.uploadThreshold = 1
		c.workerLauncher = func(string) error { return errors.New("spawn failed") }
	})
	launchErrEnv.addAuthor("author-aaaaaa", "Alice Smith")
	sess2, cookie2 := launchErrEnv.sessionFor("author-aaaaaa")
	jobsBefore = len(readJobsDir(t, launchErrEnv.dir))
	rec = launchErrEnv.uploadAsset(sess2, cookie2, "pixel.png", tinyPNG(t))
	if rec.Code != http.StatusInternalServerError || decodeJSONBody(t, rec)["code"] != "internal_error" {
		t.Fatalf("spawn failure upload = %d body=%s", rec.Code, rec.Body.String())
	}
	jobs := readJobsDir(t, launchErrEnv.dir)
	if len(jobs) != jobsBefore+1 {
		t.Fatalf("jobs after spawn failure = %d, want %d", len(jobs), jobsBefore+1)
	}
	foundSpawnError := false
	for _, job := range jobs {
		if job.Status == assets.JobStatusError && job.ErrorCode == "worker_failed" {
			foundSpawnError = true
		}
	}
	if !foundSpawnError {
		t.Fatalf("spawn failure job not recorded: %+v", jobs)
	}
	if entries, _ := os.ReadDir(filepath.Join(launchErrEnv.dir, "upload-jobs", "staging")); len(entries) != 0 {
		t.Fatalf("staging left after spawn failure: %v", entries)
	}
}

func TestAsyncUploadPendingJobSurvivesRestartRecovery(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 4096
		c.uploadThreshold = 1
		c.workerLauncher = func(string) error { return nil }
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")
	rec := env.uploadAsset(sess, cookie, "pixel.png", tinyPNG(t))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("upload = %d body=%s", rec.Code, rec.Body.String())
	}
	jobID := decodeJSONBody(t, rec)["id"].(string)

	// A fresh job manager on the same data dir (as started by the server or
	// worker after a restart) recovers pending jobs without losing staging.
	restarted, err := assets.NewJobManager(env.dir, env.assets)
	if err != nil {
		t.Fatalf("restart NewJobManager: %v", err)
	}
	if pending, err := restarted.HasPending(); err != nil || !pending {
		t.Fatalf("pending after restart = %v, %v", pending, err)
	}
	if count, err := restarted.ProcessPending(context.Background()); err != nil || count != 1 {
		t.Fatalf("ProcessPending after restart = %d, %v", count, err)
	}
	status := decodeJSONBody(t, env.get("/api/assets/uploads/"+jobID, cookie))
	if status["status"] != "ready" {
		t.Fatalf("status after restart recovery = %v", status)
	}
}

func TestAsyncUploadDoesNotBlockHealthz(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 4096
		c.uploadThreshold = 1
		c.workerLauncher = func(string) error { return nil }
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	req := httptest.NewRequest(http.MethodPost, "/api/assets", pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-CSRF-Token", sess.CSRFToken)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		env.handler.ServeHTTP(rec, req)
		close(done)
	}()
	part, err := mw.CreateFormFile("file", "slow.png")
	if err != nil {
		t.Fatal(err)
	}
	png := tinyPNG(t)
	if _, err := part.Write(png); err != nil {
		t.Fatal(err)
	}
	// The upload handler is now blocked waiting for the rest of the multipart body.
	health := make(chan *httptest.ResponseRecorder, 1)
	go func() { health <- env.get("/healthz") }()
	select {
	case h := <-health:
		if h.Code != http.StatusOK {
			t.Fatalf("healthz during upload = %d", h.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("healthz blocked by in-flight upload")
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not finish after body closed")
	}
	if rec.Code != http.StatusAccepted {
		t.Fatalf("slow upload = %d body=%s", rec.Code, rec.Body.String())
	}
}

// fakeS3WebBackend implements assets.Backend for testing the web layer with a
// non-filesystem backend (all uploads become async, reads are proxied).
type fakeS3WebBackend struct {
	mu      sync.Mutex
	objects map[string][]byte
	failGet bool
	leak    string
}

func newFakeS3WebBackend() *fakeS3WebBackend {
	return &fakeS3WebBackend{objects: map[string][]byte{}}
}

func (b *fakeS3WebBackend) Name() string { return "s3" }

func (b *fakeS3WebBackend) ObjectKey(kind, assetID, leaf string) (string, error) {
	if err := validateWebAssetID(assetID); err != nil {
		return "", err
	}
	return "assets/" + kind + "/" + assetID + "/" + leaf, nil
}

func validateWebAssetID(id string) error {
	if !strings.HasPrefix(id, "asset-") || len(id) < len("asset-")+6 || strings.ContainsAny(id, "/\\") {
		return assets.ErrInvalidID
	}
	return nil
}

func (b *fakeS3WebBackend) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("%w: %v", assets.ErrBackend, err)
	}
	if int64(len(data)) != size {
		return fmt.Errorf("%w: size mismatch", assets.ErrBackend)
	}
	b.mu.Lock()
	b.objects[key] = data
	b.mu.Unlock()
	return nil
}

func (b *fakeS3WebBackend) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failGet {
		return nil, fmt.Errorf("%w: backend down %s", assets.ErrBackend, b.leak)
	}
	data, ok := b.objects[key]
	if !ok {
		return nil, fmt.Errorf("%w", os.ErrNotExist)
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), data...))), nil
}

func (b *fakeS3WebBackend) Stat(ctx context.Context, key string) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failGet {
		return 0, fmt.Errorf("%w: backend down", assets.ErrBackend)
	}
	data, ok := b.objects[key]
	if !ok {
		return 0, fmt.Errorf("%w", os.ErrNotExist)
	}
	return int64(len(data)), nil
}

func (b *fakeS3WebBackend) Delete(ctx context.Context, key string) error {
	b.mu.Lock()
	delete(b.objects, key)
	b.mu.Unlock()
	return nil
}

func TestS3BackendWebUploadIsAlwaysAsyncAndReadIsProxied(t *testing.T) {
	backend := newFakeS3WebBackend()
	backend.leak = "never-leak-this-secret"
	env := newTestEnv(t, func(c *envConfig) {
		c.maxAssetBytes = 1 << 20
		c.uploadThreshold = 1 << 20 // even small files are async for S3
		c.assetBackend = backend
		c.workerLauncher = func(string) error { return nil }
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	png := tinyPNG(t)
	rec := env.uploadAsset(sess, cookie, "pixel.png", png)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("S3 upload = %d body=%s", rec.Code, rec.Body.String())
	}
	jobID := decodeJSONBody(t, rec)["id"].(string)
	// No local asset files for the S3 backend.
	if entries, _ := os.ReadDir(filepath.Join(env.dir, "assets", "images")); len(entries) != 0 {
		t.Fatalf("local images dir not empty for S3 backend: %v", entries)
	}
	if count, err := env.srv.UploadJobs().ProcessPending(context.Background()); err != nil || count != 1 {
		t.Fatalf("ProcessPending = %d, %v", count, err)
	}
	status := decodeJSONBody(t, env.get("/api/assets/uploads/"+jobID, cookie))
	if status["status"] != "ready" {
		t.Fatalf("S3 status = %v", status)
	}
	asset := status["asset"].(map[string]any)
	assetID := asset["id"].(string)
	rec = env.get("/assets/" + assetID)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), png) {
		t.Fatalf("GET S3 asset = %d body len=%d", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}

	// Backend outage -> 502 with a generic message (no backend detail/secret).
	backend.mu.Lock()
	backend.failGet = true
	backend.mu.Unlock()
	rec = env.get("/assets/" + assetID)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("S3 outage GET = %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "never-leak-this-secret") || strings.Contains(rec.Body.String(), "backend down") {
		t.Fatalf("S3 outage leaked backend error: %q", rec.Body.String())
	}
	backend.mu.Lock()
	backend.failGet = false
	backend.mu.Unlock()
	if rec := env.get("/assets/asset-zzzzzzzzzzzz"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing S3 asset = %d, want 404", rec.Code)
	}
}
