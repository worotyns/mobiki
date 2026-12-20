package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
)

func isTooLargeError(err error) bool {
	if err == nil {
		return false
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "request body too large")
}

func decodeJSON(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return io.EOF
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return err
	}
	return nil
}

func (s *Server) requireAuthorJSON(w http.ResponseWriter, r *http.Request) (*auth.Author, bool) {
	author := s.currentAuthor(r)
	if author == nil {
		writeJSONError(w, http.StatusUnauthorized, s.translate("errors.api_unauthorized"), "unauthorized")
		return nil, false
	}
	return author, true
}

func (s *Server) handleJSONDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	if isTooLargeError(err) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, s.translate("errors.request_body_too_large"), "request_too_large")
		return
	}
	writeJSONError(w, http.StatusBadRequest, s.translate("errors.invalid_json"), "invalid_json")
}

const (
	// maxUploadMultipartParts bounds the number of multipart parts the streaming
	// upload parser will walk through before giving up. A normal upload has one
	// file part; this prevents part-flooding CPU/disk work on a large request.
	maxUploadMultipartParts   = 32
	invalidDisplayNameMessage = "Enter your first and last name (at least two words, letters only, no digits or #, max 80 characters)"
)

type registerBeginRequest struct {
	DisplayName string `json:"display_name"`
}

func (s *Server) handleRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	var req registerBeginRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	creation, ceremonyID, err := s.auth.BeginRegistration(req.DisplayName)
	if err != nil {
		status := http.StatusBadRequest
		code := "registration_failed"
		message := s.translate("errors.api_start_registration_failed")
		if errors.Is(err, auth.ErrInvalidDisplayName) {
			code = "invalid_display_name"
			message = s.translate("errors.invalid_display_name")
		} else {
			s.logger.Error("web: begin registration failed", "error", err)
			status = http.StatusInternalServerError
			message = s.translate("errors.api_internal_error")
		}
		writeJSONError(w, status, message, code)
		return
	}
	s.setCeremonyCookie(w, ceremonyID)
	writeJSON(w, http.StatusOK, creation)
}

func (s *Server) handleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	ceremonyID := s.ceremonyIDFromRequest(r)
	s.clearCeremonyCookie(w)
	if ceremonyID == "" {
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_ceremony_invalid"), "invalid_ceremony")
		return
	}
	author, _, token, err := s.auth.FinishRegistration(ceremonyID, r)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	s.auth.SetSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"author_id": author.AuthorID,
		"redirect":  safeNext(r.URL.Query().Get("next")),
	})
}

func (s *Server) handleLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	assertion, ceremonyID, err := s.auth.BeginDiscoverableLogin()
	if err != nil {
		s.logger.Error("web: begin login failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}
	s.setCeremonyCookie(w, ceremonyID)
	writeJSON(w, http.StatusOK, assertion)
}

func (s *Server) handleLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	ceremonyID := s.ceremonyIDFromRequest(r)
	s.clearCeremonyCookie(w)
	if ceremonyID == "" {
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_ceremony_invalid"), "invalid_ceremony")
		return
	}
	author, _, token, err := s.auth.FinishDiscoverableLogin(ceremonyID, r)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	s.auth.SetSessionCookie(w, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"author_id": author.AuthorID,
		"redirect":  safeNext(r.URL.Query().Get("next")),
	})
}

func (s *Server) handleAddPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	creation, ceremonyID, err := s.auth.BeginAddPasskey(author.AuthorID)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	s.setCeremonyCookie(w, ceremonyID)
	writeJSON(w, http.StatusOK, creation)
}

func (s *Server) handleAddPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	ceremonyID := s.ceremonyIDFromRequest(r)
	s.clearCeremonyCookie(w)
	if ceremonyID == "" {
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_ceremony_invalid"), "invalid_ceremony")
		return
	}
	if err := s.auth.FinishAddPasskey(author.AuthorID, ceremonyID, r); err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidDisplayName):
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.invalid_display_name"), "invalid_display_name")
	case errors.Is(err, auth.ErrInvalidAuthorID):
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.invalid_author_id"), "invalid_author_id")
	case errors.Is(err, auth.ErrCeremonyInvalid),
		errors.Is(err, auth.ErrCeremonyPurpose),
		errors.Is(err, auth.ErrCeremonyAuthorMismatch):
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_ceremony_invalid"), "invalid_ceremony")
	case errors.Is(err, auth.ErrAuthenticationFailed):
		s.logger.Warn("web: authentication failed", "method", r.Method, "path", r.URL.Path)
		writeJSONError(w, http.StatusUnauthorized, s.translate("errors.api_auth_failed"), "authentication_failed")
	case errors.Is(err, auth.ErrRegistrationFailed):
		s.logger.Warn("web: passkey registration failed", "method", r.Method, "path", r.URL.Path)
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_registration_failed"), "registration_failed")
	case errors.Is(err, auth.ErrAuthorExists):
		writeJSONError(w, http.StatusConflict, s.translate("errors.api_author_exists"), "author_exists")
	case errors.Is(err, auth.ErrCredentialExists):
		writeJSONError(w, http.StatusConflict, s.translate("errors.api_credential_exists"), "credential_exists")
	case errors.Is(err, auth.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, s.translate("errors.api_author_not_found"), "not_found")
	case errors.Is(err, auth.ErrCorrupt):
		s.logger.Error("web: auth data corrupt", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
	default:
		s.logger.Error("web: auth operation failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
	}
}

type heartbeatRequest struct {
	PageID string `json:"page_id"`
	Token  string `json:"token"`
}

func (s *Server) handleAPIHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	var req heartbeatRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	expires, err := s.wiki.HeartbeatForAuthor(author.AuthorID, req.PageID, req.Token)
	if err != nil {
		s.writeWikiError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expires_at": expires.UTC()})
}

type draftRequest struct {
	PageID           string   `json:"page_id"`
	Token            string   `json:"token"`
	BaseDraftVersion int      `json:"base_draft_version"`
	Title            string   `json:"title"`
	Tags             []string `json:"tags"`
	Content          string   `json:"content"`
	BlockIDs         []string `json:"block_ids"`
}

func (s *Server) handleAPIDraft(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	var req draftRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	draft, expires, err := s.wiki.SaveDraft(author.AuthorID, req.PageID, req.Token, req.BaseDraftVersion, req.Title, req.Tags, req.Content, req.BlockIDs)
	if err != nil {
		s.writeWikiError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"draft_version": draft.DraftVersion,
		"expires_at":    expires.UTC(),
		"updated_at":    draft.UpdatedAt.UTC(),
	})
}

type publishRequest struct {
	PageID           string   `json:"page_id"`
	Token            string   `json:"token"`
	ExpectedRevision int      `json:"expected_revision"`
	DraftVersion     int      `json:"draft_version"`
	Title            string   `json:"title"`
	Tags             []string `json:"tags"`
	Content          string   `json:"content"`
	BlockIDs         []string `json:"block_ids"`
}

func (s *Server) handleAPIPublish(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	var req publishRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	res, err := s.wiki.Publish(author.AuthorID, req.PageID, req.Token, req.ExpectedRevision, req.DraftVersion, req.Title, req.Tags, req.Content, req.BlockIDs)
	if err != nil {
		s.writeWikiError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"revision": res.Revision,
		"url":      res.URL,
		"redirect": "/" + res.Path,
	})
}

func assetKindName(kind string) string {
	switch kind {
	case "images":
		return "image"
	case "attachments":
		return "attachment"
	default:
		return kind
	}
}

func (s *Server) writeAssetUploadRequestError(w http.ResponseWriter, err error) {
	if isTooLargeError(err) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, s.translate("errors.api_too_large"), "too_large")
		return
	}
	if errors.Is(err, http.ErrMissingFile) {
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_missing_file"), "missing_file")
		return
	}
	writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_invalid_upload"), "invalid_upload")
}

func (s *Server) writeAssetUploadSaveError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, assets.ErrTooLarge), isTooLargeError(err):
		writeJSONError(w, http.StatusRequestEntityTooLarge, s.translate("errors.api_too_large"), "too_large")
	case errors.Is(err, assets.ErrUnsupported):
		writeJSONError(w, http.StatusUnsupportedMediaType, s.translate("errors.api_unsupported_media"), "unsupported_media_type")
	case errors.Is(err, assets.ErrInvalidID):
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_invalid_upload_short"), "invalid_upload")
	case errors.Is(err, assets.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, s.translate("errors.api_not_found"), "not_found")
	default:
		s.logger.Error("web: save asset failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
	}
}

func (s *Server) writeAssetUploaded(w http.ResponseWriter, meta *assets.AssetMeta) {
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":           meta.AssetID,
		"url":          "/assets/" + meta.AssetID,
		"kind":         assetKindName(meta.Kind),
		"content_type": meta.ContentType,
		"size":         meta.Size,
	})
}

func (s *Server) handleAPIUploadAsset(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	jobID, err := assets.GenerateJobID()
	if err != nil {
		s.logger.Error("web: generate upload job id failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}

	// If the CSRF middleware already parsed the multipart form (form-field
	// token rather than the header), reuse its file handle. Otherwise stream
	// the multipart part directly to private staging on disk so large videos
	// never pass through an in-memory multipart buffer or a second temporary
	// copy.
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
		file, header, err := r.FormFile("file")
		if err != nil {
			s.writeAssetUploadRequestError(w, err)
			return
		}
		defer file.Close()
		s.handleStagedAssetUpload(w, r, author, jobID, header.Filename, file)
		return
	}

	mr, err := r.MultipartReader()
	if err != nil {
		s.writeAssetUploadRequestError(w, err)
		return
	}
	parts := 0
	for {
		part, err := mr.NextPart()
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.writeAssetUploadRequestError(w, http.ErrMissingFile)
				return
			}
			s.writeAssetUploadRequestError(w, err)
			return
		}
		parts++
		if parts > maxUploadMultipartParts {
			_ = part.Close()
			writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_invalid_upload"), "invalid_upload")
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		s.handleStagedAssetUpload(w, r, author, jobID, part.FileName(), part)
		_ = part.Close()
		return
	}
}

func (s *Server) stageUploadFile(jobID string, r io.Reader) (int64, error) {
	f, path, err := s.uploadJobs.NewStagingFile(jobID)
	if err != nil {
		return 0, err
	}
	success := false
	defer func() {
		if !success {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()
	limit := s.cfg.MaxAssetBytes
	if s.cfg.MaxVideoBytes > limit {
		limit = s.cfg.MaxVideoBytes
	}
	if limit <= 0 {
		limit = config.DefaultMaxVideoBytes
	}
	written, err := io.Copy(f, io.LimitReader(r, limit+1))
	if err != nil {
		return 0, err
	}
	if written > limit {
		return 0, assets.ErrTooLarge
	}
	if err := f.Sync(); err != nil {
		return 0, fmt.Errorf("assets: sync upload staging file: %w", err)
	}
	if err := f.Close(); err != nil {
		return 0, fmt.Errorf("assets: close upload staging file: %w", err)
	}
	success = true
	return written, nil
}

func (s *Server) handleStagedAssetUpload(w http.ResponseWriter, r *http.Request, author *auth.Author, jobID, filename string, reader io.Reader) {
	size, err := s.stageUploadFile(jobID, reader)
	if err != nil {
		_ = s.uploadJobs.RemoveStaging(jobID)
		if errors.Is(err, assets.ErrTooLarge) || isTooLargeError(err) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, s.translate("errors.api_too_large"), "too_large")
			return
		}
		s.logger.Error("web: stage asset upload failed", "job_id", jobID, "error", err)
		writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_invalid_upload"), "invalid_upload")
		return
	}

	threshold := s.cfg.UploadAsyncThresholdBytes
	if threshold <= 0 {
		threshold = config.DefaultUploadAsyncThresholdBytes
	}
	if s.assets.BackendKind() == "filesystem" && size <= threshold {
		stagingPath, err := s.uploadJobs.StagingPath(jobID)
		if err != nil {
			_ = s.uploadJobs.RemoveStaging(jobID)
			s.logger.Error("web: resolve staging path failed", "job_id", jobID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
			return
		}
		f, err := os.Open(stagingPath)
		if err != nil {
			_ = s.uploadJobs.RemoveStaging(jobID)
			s.logger.Error("web: open staged upload failed", "job_id", jobID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
			return
		}
		meta, saveErr := s.assets.Save(f, filename, author.AuthorID)
		_ = f.Close()
		_ = s.uploadJobs.RemoveStaging(jobID)
		if saveErr != nil {
			s.writeAssetUploadSaveError(w, r, saveErr)
			return
		}
		s.writeAssetUploaded(w, meta)
		return
	}

	job, err := s.uploadJobs.CreateJob(assets.UploadJob{
		ID:       jobID,
		OwnerID:  author.AuthorID,
		Filename: filename,
		Size:     size,
		Backend:  s.assets.BackendKind(),
	})
	if err != nil {
		_ = s.uploadJobs.RemoveStaging(jobID)
		s.logger.Error("web: create upload job failed", "job_id", jobID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}
	if err := s.workerLaunch(job.ID); err != nil {
		_ = s.uploadJobs.MarkJobError(job.ID, "worker_failed", s.translate("errors.api_upload_worker_start_failed"))
		_ = s.uploadJobs.RemoveStaging(job.ID)
		s.logger.Error("web: launch upload worker failed", "job_id", job.ID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, map[string]any{
		"id":         job.ID,
		"status":     assets.JobStatusPending,
		"status_url": "/api/assets/uploads/" + job.ID,
	})
}

func (s *Server) handleAPIUploadStatus(w http.ResponseWriter, r *http.Request, jobID string) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	job, err := s.uploadJobs.LoadJobForOwner(jobID, author.AuthorID)
	if err != nil {
		if errors.Is(err, assets.ErrJobNotFound) || errors.Is(err, assets.ErrJobCorrupt) {
			writeJSONError(w, http.StatusNotFound, s.translate("errors.api_not_found"), "not_found")
			return
		}
		s.logger.Error("web: load upload job failed", "job_id", jobID, "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}
	resp := map[string]any{
		"id":     job.ID,
		"status": job.Status,
	}
	if job.Status == assets.JobStatusReady && job.Asset != nil {
		resp["asset"] = map[string]any{
			"id":           job.Asset.AssetID,
			"url":          "/assets/" + job.Asset.AssetID,
			"kind":         assetKindName(job.Asset.Kind),
			"content_type": job.Asset.ContentType,
			"size":         job.Asset.Size,
		}
	}
	if job.Status == assets.JobStatusError {
		msg := job.Error
		if msg == "" {
			msg = s.translate("errors.api_upload_processing_failed")
		}
		resp["error"] = msg
		if job.ErrorCode != "" {
			resp["code"] = job.ErrorCode
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAPIReindex(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	if _, ok := s.requireAuthorJSON(w, r); !ok {
		return
	}
	if err := s.wiki.RebuildIndexes(); err != nil {
		s.logger.Error("web: reindex failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func escapeContentDispositionFilename(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '\\' || r == '"':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '\r' || r == '\n' || r == 0 || r < 0x20 || r == 0x7f:
			// Skip control characters.
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if strings.TrimSpace(out) == "" {
		out = "download"
	}
	return out
}

func formatContentDisposition(disposition, filename string) string {
	return fmt.Sprintf(`%s; filename="%s"`, disposition, escapeContentDispositionFilename(filename))
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/assets/")
	if id == "" || strings.Contains(id, "/") {
		http.Error(w, s.translate("errors.asset_not_found"), http.StatusNotFound)
		return
	}
	meta, rc, err := s.assets.OpenContent(id)
	if err != nil {
		switch {
		case errors.Is(err, assets.ErrNotFound), errors.Is(err, assets.ErrInvalidID):
			http.Error(w, s.translate("errors.asset_not_found"), http.StatusNotFound)
		case errors.Is(err, assets.ErrBackend):
			s.logger.Error("web: asset backend unavailable", "asset_id", id, "error", err)
			http.Error(w, s.translate("errors.asset_unavailable"), http.StatusBadGateway)
		default:
			s.logger.Error("web: open asset failed", "asset_id", id, "error", err)
			http.Error(w, s.translate("errors.asset_unavailable"), http.StatusInternalServerError)
		}
		return
	}
	defer rc.Close()
	disposition := "attachment"
	if meta.Kind == "images" || meta.Kind == "audio" || meta.Kind == "video" {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", meta.ContentType)
	h.Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Content-Disposition", formatContentDisposition(disposition, meta.Filename))
	h.Set("X-Content-Type-Options", "nosniff")
	// Asset responses never need scripts or subresources; if a user opens one
	// directly, sandbox it instead of inheriting the application CSP.
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, rc)
}

func contentTypeForStatic(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".webmanifest":
		return "application/manifest+json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}

func (s *Server) serveEmbeddedFile(w http.ResponseWriter, r *http.Request, embeddedName, contentType, cacheControl string) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	data, err := readEmbedded(embeddedName)
	if err != nil {
		http.Error(w, s.translate("errors.api_not_found"), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, path.Base(embeddedName), time.Time{}, bytes.NewReader(data))
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/static/")
	if rel == "" || strings.HasSuffix(rel, "/") || strings.ContainsAny(rel, "\\\x00") {
		http.NotFound(w, r)
		return
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			http.NotFound(w, r)
			return
		}
	}
	data, err := readEmbedded("static/" + rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentTypeForStatic(rel))
	// Static filenames are not content-hashed, so allow revalidation instead of
	// marking them immutable. The asset store below uses immutable caching.
	w.Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
	http.ServeContent(w, r, path.Base(rel), time.Time{}, bytes.NewReader(data))
}
