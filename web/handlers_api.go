package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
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
		writeJSONError(w, http.StatusUnauthorized, "Authentication required", "unauthorized")
		return nil, false
	}
	return author, true
}

func (s *Server) handleJSONDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	if isTooLargeError(err) {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "Request body too large", "request_too_large")
		return
	}
	writeJSONError(w, http.StatusBadRequest, "Invalid JSON request", "invalid_json")
}

const invalidDisplayNameMessage = "Enter your first and last name (at least two words, letters only, no digits or #, max 80 characters)"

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
		message := "Could not start passkey registration"
		if errors.Is(err, auth.ErrInvalidDisplayName) {
			code = "invalid_display_name"
			message = invalidDisplayNameMessage
		} else {
			s.logger.Error("web: begin registration failed", "error", err)
			status = http.StatusInternalServerError
			message = "Internal server error"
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
		writeJSONError(w, http.StatusBadRequest, "Invalid or expired ceremony", "invalid_ceremony")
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
		writeJSONError(w, http.StatusInternalServerError, "Internal server error", "internal_error")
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
		writeJSONError(w, http.StatusBadRequest, "Invalid or expired ceremony", "invalid_ceremony")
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
		writeJSONError(w, http.StatusBadRequest, "Invalid or expired ceremony", "invalid_ceremony")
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
		writeJSONError(w, http.StatusBadRequest, invalidDisplayNameMessage, "invalid_display_name")
	case errors.Is(err, auth.ErrInvalidAuthorID):
		writeJSONError(w, http.StatusBadRequest, "Invalid author ID", "invalid_author_id")
	case errors.Is(err, auth.ErrCeremonyInvalid),
		errors.Is(err, auth.ErrCeremonyPurpose),
		errors.Is(err, auth.ErrCeremonyAuthorMismatch):
		writeJSONError(w, http.StatusBadRequest, "Invalid or expired ceremony", "invalid_ceremony")
	case errors.Is(err, auth.ErrAuthenticationFailed):
		writeJSONError(w, http.StatusUnauthorized, "Authentication failed", "authentication_failed")
	case errors.Is(err, auth.ErrRegistrationFailed):
		writeJSONError(w, http.StatusBadRequest, "Passkey registration failed", "registration_failed")
	case errors.Is(err, auth.ErrAuthorExists):
		writeJSONError(w, http.StatusConflict, "Author already exists", "author_exists")
	case errors.Is(err, auth.ErrCredentialExists):
		writeJSONError(w, http.StatusConflict, "Passkey already exists", "credential_exists")
	case errors.Is(err, auth.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "Author not found", "not_found")
	case errors.Is(err, auth.ErrCorrupt):
		s.logger.Error("web: auth data corrupt", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "Internal server error", "internal_error")
	default:
		s.logger.Error("web: auth operation failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "Internal server error", "internal_error")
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
	if _, ok := s.requireAuthorJSON(w, r); !ok {
		return
	}
	var req heartbeatRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	expires, err := s.wiki.Heartbeat(req.PageID, req.Token)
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
		writeJSONError(w, http.StatusRequestEntityTooLarge, "File too large", "too_large")
		return
	}
	if errors.Is(err, http.ErrMissingFile) {
		writeJSONError(w, http.StatusBadRequest, "Missing file field", "missing_file")
		return
	}
	writeJSONError(w, http.StatusBadRequest, "Invalid multipart upload", "invalid_upload")
}

func (s *Server) writeAssetUploadSaveError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, assets.ErrTooLarge), isTooLargeError(err):
		writeJSONError(w, http.StatusRequestEntityTooLarge, "File too large", "too_large")
	case errors.Is(err, assets.ErrUnsupported):
		writeJSONError(w, http.StatusUnsupportedMediaType, "Unsupported file type", "unsupported_media_type")
	case errors.Is(err, assets.ErrInvalidID):
		writeJSONError(w, http.StatusBadRequest, "Invalid upload", "invalid_upload")
	case errors.Is(err, assets.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "Not found", "not_found")
	default:
		s.logger.Error("web: save asset failed", "error", err)
		writeJSONError(w, http.StatusInternalServerError, "Internal server error", "internal_error")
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

	// If the CSRF middleware already parsed the multipart form (form-field
	// token rather than the header), reuse its file handle. Otherwise stream
	// the multipart part directly into the asset store so large videos never
	// pass through an in-memory multipart buffer or a second temporary copy.
	if r.MultipartForm != nil {
		file, header, err := r.FormFile("file")
		if err != nil {
			s.writeAssetUploadRequestError(w, err)
			return
		}
		defer file.Close()
		defer r.MultipartForm.RemoveAll()
		meta, err := s.assets.Save(file, header.Filename, author.AuthorID)
		if err != nil {
			s.writeAssetUploadSaveError(w, r, err)
			return
		}
		s.writeAssetUploaded(w, meta)
		return
	}

	mr, err := r.MultipartReader()
	if err != nil {
		s.writeAssetUploadRequestError(w, err)
		return
	}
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
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		meta, saveErr := s.assets.Save(part, part.FileName(), author.AuthorID)
		_ = part.Close()
		if saveErr != nil {
			s.writeAssetUploadSaveError(w, r, saveErr)
			return
		}
		s.writeAssetUploaded(w, meta)
		return
	}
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
		writeJSONError(w, http.StatusInternalServerError, "Internal server error", "internal_error")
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
		http.Error(w, "Asset not found", http.StatusNotFound)
		return
	}
	meta, f, err := s.assets.OpenContent(id)
	if err != nil {
		switch {
		case errors.Is(err, assets.ErrNotFound), errors.Is(err, assets.ErrInvalidID):
			http.Error(w, "Asset not found", http.StatusNotFound)
		default:
			s.logger.Error("web: open asset failed", "asset_id", id, "error", err)
			http.Error(w, "Asset unavailable", http.StatusInternalServerError)
		}
		return
	}
	defer f.Close()
	disposition := "attachment"
	if meta.Kind == "images" || meta.Kind == "audio" || meta.Kind == "video" {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", meta.ContentType)
	h.Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Content-Disposition", formatContentDisposition(disposition, meta.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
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
		http.Error(w, "Not found", http.StatusNotFound)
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
