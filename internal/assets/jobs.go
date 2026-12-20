package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
)

const (
	// JobSchemaVersion is the persisted upload job schema version.
	JobSchemaVersion = 1
	// DefaultUploadJobRetention is how long completed (ready/error) jobs are
	// kept for status polling before cleanup removes them.
	DefaultUploadJobRetention = 24 * time.Hour
	// staleClaimAge is a hard upper bound after which a claim is considered
	// stale even if its PID still appears alive (for example after PID reuse).
	staleClaimAge = 24 * time.Hour

	JobStatusPending    = "pending"
	JobStatusProcessing = "processing"
	JobStatusReady      = "ready"
	JobStatusError      = "error"
)

var (
	// ErrJobNotFound means an upload job does not exist (or is not visible to
	// the requesting owner).
	ErrJobNotFound = errors.New("upload job not found")
	// ErrJobCorrupt means a persisted upload job cannot be decoded safely.
	ErrJobCorrupt = errors.New("upload job corrupt")

	jobIDRe = regexp.MustCompile(`^job-[a-z0-9]{12,32}$`)
)

// UploadJob is the durable record for an asynchronous asset upload. It lives
// at <data_dir>/upload-jobs/<job-id>.json and is updated atomically.
type UploadJob struct {
	SchemaVersion int        `json:"schema_version"`
	ID            string     `json:"id"`
	Status        string     `json:"status"`
	OwnerID       string     `json:"owner_id"`
	Filename      string     `json:"filename"`
	Size          int64      `json:"size"`
	StagingID     string     `json:"staging_id"`
	Backend       string     `json:"backend"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Error         string     `json:"error,omitempty"`
	ErrorCode     string     `json:"error_code,omitempty"`
	Asset         *AssetMeta `json:"asset,omitempty"`
}

// JobOption customizes a JobManager (primarily for tests).
type JobOption func(*JobManager)

// WithJobClock overrides the clock used for job timestamps and expiry.
func WithJobClock(now func() time.Time) JobOption {
	return func(m *JobManager) {
		if now != nil {
			m.now = now
		}
	}
}

// JobManager owns the durable upload job queue under <data_dir>/upload-jobs.
// Artifact updates use atomic renames and processing claims use O_EXCL claim
// files, so the HTTP server and worker subprocesses can safely share it.
type JobManager struct {
	dataDir    string
	jobsDir    string
	stagingDir string
	store      *Store
	now        func() time.Time
	retention  time.Duration
}

// NewJobManager creates the private job layout (0700 directories) and recovers
// stale claims/orphans left by a previous crash.
func NewJobManager(dataDir string, store *Store, opts ...JobOption) (*JobManager, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("assets: empty data directory")
	}
	if store == nil {
		return nil, errors.New("assets: store is required for upload jobs")
	}
	jobsDir := filepath.Join(dataDir, "upload-jobs")
	stagingDir := filepath.Join(jobsDir, "staging")
	if err := ensurePrivateDir(jobsDir); err != nil {
		return nil, fmt.Errorf("assets: prepare upload jobs dir: %w", err)
	}
	if err := ensurePrivateDir(stagingDir); err != nil {
		return nil, fmt.Errorf("assets: prepare upload staging dir: %w", err)
	}
	m := &JobManager{
		dataDir:    dataDir,
		jobsDir:    jobsDir,
		stagingDir: stagingDir,
		store:      store,
		now:        time.Now,
		retention:  DefaultUploadJobRetention,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if err := m.Recover(); err != nil {
		return nil, err
	}
	return m, nil
}

func ensurePrivateDir(path string) error {
	fi, err := os.Lstat(path)
	if err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("%s is not a safe directory", path)
		}
		return os.Chmod(path, 0o700)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	fi, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s is not a safe directory", path)
	}
	return os.Chmod(path, 0o700)
}

// ValidJobID reports whether id is a syntactically valid upload job id.
func ValidJobID(id string) bool { return jobIDRe.MatchString(id) }

// GenerateJobID returns a fresh random upload job id.
func GenerateJobID() (string, error) {
	return fsutil.GenerateID("job", 12)
}

func (m *JobManager) jobPath(jobID string) (string, error) {
	if !ValidJobID(jobID) {
		return "", fmt.Errorf("%w: invalid job id", ErrJobNotFound)
	}
	p, err := fsutil.SafeJoin(m.jobsDir, jobID+".json")
	if err != nil {
		return "", fmt.Errorf("%w: unsafe job path: %v", ErrJobNotFound, err)
	}
	return p, nil
}

func (m *JobManager) claimPath(jobID string) string {
	return filepath.Join(m.jobsDir, jobID+".claim")
}

func (m *JobManager) safeClaimPath(jobID string) (string, error) {
	if !ValidJobID(jobID) {
		return "", fmt.Errorf("%w: invalid job id", ErrJobNotFound)
	}
	p, err := fsutil.SafeJoin(m.jobsDir, jobID+".claim")
	if err != nil {
		return "", fmt.Errorf("%w: unsafe job claim path: %v", ErrJobNotFound, err)
	}
	return p, nil
}

// StagingPath returns the staging file path for jobID.
func (m *JobManager) StagingPath(jobID string) (string, error) {
	if !ValidJobID(jobID) {
		return "", fmt.Errorf("%w: invalid job id", ErrJobNotFound)
	}
	p, err := fsutil.SafeJoin(m.jobsDir, filepath.Join("staging", jobID+".part"))
	if err != nil {
		return "", fmt.Errorf("%w: unsafe staging path: %v", ErrInvalidID, err)
	}
	return p, nil
}

// NewStagingFile creates an exclusive 0600 staging file for jobID.
func (m *JobManager) NewStagingFile(jobID string) (*os.File, string, error) {
	p, err := m.StagingPath(jobID)
	if err != nil {
		return nil, "", err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("assets: create upload staging file: %w", err)
	}
	return f, p, nil
}

// RemoveStaging removes the staging file for jobID (missing files are ignored).
func (m *JobManager) RemoveStaging(jobID string) error {
	p, err := m.StagingPath(jobID)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// CreateJob persists a new pending job. The staging file must already exist.
func (m *JobManager) CreateJob(job UploadJob) (*UploadJob, error) {
	if !ValidJobID(job.ID) {
		return nil, fmt.Errorf("%w: invalid job id", ErrJobNotFound)
	}
	if strings.TrimSpace(job.OwnerID) == "" {
		return nil, errors.New("assets: upload job owner is required")
	}
	if job.Size < 0 {
		return nil, errors.New("assets: invalid upload job size")
	}
	sp, err := m.StagingPath(job.ID)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(sp)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("assets: upload staging file is missing")
		}
		return nil, fmt.Errorf("assets: stat upload staging file: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("assets: upload staging file is not a regular file")
	}
	jp, err := m.jobPath(job.ID)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(jp); err == nil {
		return nil, fmt.Errorf("assets: upload job %s already exists", job.ID)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	now := m.now().UTC()
	job.SchemaVersion = JobSchemaVersion
	job.Status = JobStatusPending
	job.StagingID = job.ID
	if job.Backend == "" {
		job.Backend = m.store.BackendKind()
	}
	if job.Filename != "" {
		job.Filename = sanitizeFilename(job.Filename)
	}
	job.CreatedAt = now
	job.UpdatedAt = now
	job.Error = ""
	job.ErrorCode = ""
	job.Asset = nil
	if err := fsutil.WriteJSONAtomic(jp, &job, 0o600); err != nil {
		return nil, fmt.Errorf("assets: write upload job: %w", err)
	}
	return &job, nil
}

// LoadJob reads a persisted upload job. Invalid or missing ids return
// ErrJobNotFound.
func (m *JobManager) LoadJob(jobID string) (*UploadJob, error) {
	jp, err := m.jobPath(jobID)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(jp)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
		}
		return nil, fmt.Errorf("assets: stat upload job: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: upload job is not a regular file", ErrJobCorrupt)
	}
	data, err := os.ReadFile(jp)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
		}
		return nil, fmt.Errorf("assets: read upload job: %w", err)
	}
	var job UploadJob
	if err := json.Unmarshal(data, &job); err != nil {
		return nil, fmt.Errorf("%w: decode upload job: %v", ErrJobCorrupt, err)
	}
	if job.ID != jobID || !ValidJobID(job.ID) || job.SchemaVersion != JobSchemaVersion {
		return nil, fmt.Errorf("%w: invalid upload job metadata", ErrJobCorrupt)
	}
	switch job.Status {
	case JobStatusPending, JobStatusProcessing, JobStatusReady, JobStatusError:
	default:
		return nil, fmt.Errorf("%w: invalid upload job status %q", ErrJobCorrupt, job.Status)
	}
	return &job, nil
}

func (m *JobManager) saveJob(job *UploadJob) error {
	jp, err := m.jobPath(job.ID)
	if err != nil {
		return err
	}
	job.SchemaVersion = JobSchemaVersion
	job.UpdatedAt = m.now().UTC()
	if err := fsutil.WriteJSONAtomic(jp, job, 0o600); err != nil {
		return fmt.Errorf("assets: write upload job: %w", err)
	}
	return nil
}

// LoadJobForOwner returns a job only when ownerID owns it. Missing jobs and
// jobs owned by another author intentionally return ErrJobNotFound.
func (m *JobManager) LoadJobForOwner(jobID, ownerID string) (*UploadJob, error) {
	job, err := m.LoadJob(jobID)
	if err != nil {
		return nil, err
	}
	if job.OwnerID != ownerID {
		return nil, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
	}
	return job, nil
}

// HasPending reports whether at least one pending upload job exists.
func (m *JobManager) HasPending() (bool, error) {
	jobs, err := m.listJobs()
	if err != nil {
		return false, err
	}
	for _, job := range jobs {
		if job.Status == JobStatusPending {
			return true, nil
		}
	}
	return false, nil
}

func (m *JobManager) listJobs() ([]*UploadJob, error) {
	entries, err := os.ReadDir(m.jobsDir)
	if err != nil {
		return nil, fmt.Errorf("assets: read upload jobs dir: %w", err)
	}
	var jobs []*UploadJob
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !ValidJobID(id) {
			continue
		}
		job, err := m.LoadJob(id)
		if err != nil {
			if errors.Is(err, ErrJobNotFound) {
				continue
			}
			continue
		}
		jobs = append(jobs, job)
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].ID < jobs[j].ID
		}
		return jobs[i].CreatedAt.Before(jobs[j].CreatedAt)
	})
	return jobs, nil
}

func (m *JobManager) claimJob(jobID string) (bool, error) {
	cp, err := m.safeClaimPath(jobID)
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(cp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("assets: create upload claim: %w", err)
	}
	_, werr := fmt.Fprintf(f, "%d\n%s\n", os.Getpid(), m.now().UTC().Format(time.RFC3339Nano))
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(cp)
		return false, fmt.Errorf("assets: write upload claim: %w", werr)
	}
	if cerr != nil {
		_ = os.Remove(cp)
		return false, fmt.Errorf("assets: close upload claim: %w", cerr)
	}
	return true, nil
}

func (m *JobManager) releaseClaim(jobID string) {
	cp, err := m.safeClaimPath(jobID)
	if err != nil {
		return
	}
	_ = os.Remove(cp)
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}

func (m *JobManager) claimIsStale(jobID string) bool {
	cp, err := m.safeClaimPath(jobID)
	if err != nil {
		return true
	}
	fi, statErr := os.Lstat(cp)
	if statErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return true
	}
	data, err := os.ReadFile(cp)
	if err != nil {
		return true
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	pid := 0
	if len(lines) > 0 {
		pid, _ = strconv.Atoi(strings.TrimSpace(lines[0]))
	}
	if time.Since(fi.ModTime()) > staleClaimAge {
		return true
	}
	if pid <= 0 {
		return true
	}
	return !processAlive(pid)
}

// Recover restores or fails jobs interrupted by a crash, cleans orphan staging
// files and removes expired completed jobs. It is safe to call concurrently
// with live workers because claims held by live processes are left untouched.
func (m *JobManager) Recover() error {
	entries, err := os.ReadDir(m.jobsDir)
	if err != nil {
		return fmt.Errorf("assets: read upload jobs dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".claim") {
			continue
		}
		jobID := strings.TrimSuffix(entry.Name(), ".claim")
		if !ValidJobID(jobID) {
			_ = os.Remove(filepath.Join(m.jobsDir, entry.Name()))
			continue
		}
		if !m.claimIsStale(jobID) {
			continue
		}
		job, err := m.LoadJob(jobID)
		if err == nil && job.Status == JobStatusProcessing {
			if err := m.recoverInterruptedJob(job); err != nil {
				return err
			}
		}
		m.releaseClaim(jobID)
	}

	jobs, err := m.listJobs()
	if err != nil {
		return err
	}
	now := m.now().UTC()
	for _, job := range jobs {
		switch job.Status {
		case JobStatusProcessing:
			cp, cpErr := m.safeClaimPath(job.ID)
			if cpErr != nil {
				return cpErr
			}
			if _, err := os.Lstat(cp); errors.Is(err, fs.ErrNotExist) {
				if err := m.recoverInterruptedJob(job); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		case JobStatusPending:
			sp, _ := m.StagingPath(job.ID)
			if fi, err := os.Lstat(sp); errors.Is(err, fs.ErrNotExist) {
				if err := m.failJob(job, "staging_missing", "Upload data is missing"); err != nil {
					return err
				}
			} else if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
				if err := m.failJob(job, "staging_missing", "Upload data is missing"); err != nil {
					return err
				}
			}
		case JobStatusReady, JobStatusError:
			_ = m.RemoveStaging(job.ID)
			completed := job.UpdatedAt
			if completed.IsZero() {
				completed = job.CreatedAt
			}
			if m.retention > 0 && now.Sub(completed) > m.retention {
				jp, _ := m.jobPath(job.ID)
				_ = os.Remove(jp)
				m.releaseClaim(job.ID)
			}
		}
	}

	stagingEntries, err := os.ReadDir(m.stagingDir)
	if err != nil {
		return fmt.Errorf("assets: read upload staging dir: %w", err)
	}
	for _, entry := range stagingEntries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".part") {
			continue
		}
		jobID := strings.TrimSuffix(name, ".part")
		if !ValidJobID(jobID) {
			_ = os.Remove(filepath.Join(m.stagingDir, name))
			continue
		}
		job, err := m.LoadJob(jobID)
		if err != nil || job.Status == JobStatusReady || job.Status == JobStatusError {
			_ = os.Remove(filepath.Join(m.stagingDir, name))
		}
	}
	return nil
}

func (m *JobManager) recoverInterruptedJob(job *UploadJob) error {
	sp, err := m.StagingPath(job.ID)
	if err != nil {
		return err
	}
	fi, statErr := os.Lstat(sp)
	if statErr == nil && fi.Mode()&os.ModeSymlink == 0 && fi.Mode().IsRegular() {
		job.Status = JobStatusPending
		job.Error = ""
		job.ErrorCode = ""
		return m.saveJob(job)
	}
	return m.failJob(job, "staging_missing", "Upload data is missing")
}

// MarkJobError records a safe terminal error for a job (for example when the
// worker subprocess could not be started).
func (m *JobManager) MarkJobError(jobID, code, message string) error {
	job, err := m.LoadJob(jobID)
	if err != nil {
		return err
	}
	return m.failJob(job, code, message)
}

func (m *JobManager) failJob(job *UploadJob, code, message string) error {
	job.Status = JobStatusError
	job.Error = message
	job.ErrorCode = code
	job.Asset = nil
	return m.saveJob(job)
}

func jobErrorDetails(err error) (code, message string) {
	switch {
	case errors.Is(err, ErrTooLarge):
		return "too_large", "File too large"
	case errors.Is(err, ErrUnsupported):
		return "unsupported_media_type", "Unsupported file type"
	case errors.Is(err, ErrInvalidID):
		return "invalid_upload", "Invalid upload"
	case errors.Is(err, ErrBackend):
		return "storage_error", "Asset storage is temporarily unavailable"
	case errors.Is(err, ErrCorrupt):
		return "upload_failed", "Upload data could not be processed"
	default:
		return "upload_failed", "Upload processing failed"
	}
}

// ProcessJob claims and processes a single job idempotently. It returns nil
// when the job was already claimed elsewhere or already completed.
func (m *JobManager) ProcessJob(ctx context.Context, jobID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !ValidJobID(jobID) {
		return fmt.Errorf("%w: invalid job id", ErrJobNotFound)
	}
	claimed, err := m.claimJob(jobID)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	defer m.releaseClaim(jobID)
	job, err := m.LoadJob(jobID)
	if err != nil {
		return err
	}
	if job.Status == JobStatusReady || job.Status == JobStatusError {
		return nil
	}
	return m.processClaimed(ctx, job)
}

func (m *JobManager) processClaimed(ctx context.Context, job *UploadJob) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job.Status = JobStatusProcessing
	job.Error = ""
	job.ErrorCode = ""
	if err := m.saveJob(job); err != nil {
		return err
	}

	sp, err := m.StagingPath(job.ID)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(sp)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		if err := m.failJob(job, "staging_missing", "Upload data is missing"); err != nil {
			return err
		}
		_ = m.RemoveStaging(job.ID)
		return nil
	}
	meta, importErr := m.store.ImportFile(sp, job.Filename, job.OwnerID)
	if importErr != nil {
		code, message := jobErrorDetails(importErr)
		if err := m.failJob(job, code, message); err != nil {
			return err
		}
		_ = m.RemoveStaging(job.ID)
		return nil
	}
	job.Status = JobStatusReady
	job.Asset = meta
	job.Error = ""
	job.ErrorCode = ""
	saveErr := m.saveJob(job)
	_ = m.RemoveStaging(job.ID)
	return saveErr
}

// ProcessPending processes all currently pending jobs in this process and
// returns how many jobs were attempted. Job-level validation/storage failures
// are recorded as error statuses; the returned error is only for operational
// failures of the queue itself.
func (m *JobManager) ProcessPending(ctx context.Context) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := m.Recover(); err != nil {
		return 0, err
	}
	processed := 0
	for {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		job, ok, err := m.nextClaimedPending()
		if err != nil {
			return processed, err
		}
		if !ok {
			return processed, nil
		}
		if err := m.processClaimed(ctx, job); err != nil {
			m.releaseClaim(job.ID)
			return processed, err
		}
		m.releaseClaim(job.ID)
		processed++
	}
}

func (m *JobManager) nextClaimedPending() (*UploadJob, bool, error) {
	jobs, err := m.listJobs()
	if err != nil {
		return nil, false, err
	}
	for _, candidate := range jobs {
		if candidate.Status != JobStatusPending {
			continue
		}
		claimed, err := m.claimJob(candidate.ID)
		if err != nil {
			return nil, false, err
		}
		if !claimed {
			continue
		}
		job, err := m.LoadJob(candidate.ID)
		if err != nil {
			m.releaseClaim(candidate.ID)
			if errors.Is(err, ErrJobNotFound) {
				continue
			}
			return nil, false, err
		}
		if job.Status != JobStatusPending {
			m.releaseClaim(candidate.ID)
			continue
		}
		return job, true, nil
	}
	return nil, false, nil
}

// SanitizeFilename exposes the upload filename sanitizer for callers that
// persist display metadata before processing.
func SanitizeFilename(name string) string { return sanitizeFilename(name) }
