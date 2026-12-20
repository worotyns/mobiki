package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
)

type createMCPTokenRequest struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

func (s *Server) handleAPIMCPTokensList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	tokens, err := s.auth.ListMCPTokens(author.AuthorID)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	if tokens == nil {
		tokens = []auth.MCPTokenMetadata{}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) handleAPIMCPTokenCreate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	var req createMCPTokenRequest
	if err := decodeJSON(r, &req); err != nil {
		s.handleJSONDecodeError(w, r, err)
		return
	}
	meta, plaintext, err := s.auth.CreateMCPToken(author.AuthorID, req.Name, req.Scopes)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidMCPScopes):
			writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_mcp_scopes"), "invalid_scopes")
		case errors.Is(err, auth.ErrInvalidMCPTokenName):
			writeJSONError(w, http.StatusBadRequest, s.translate("errors.api_mcp_name"), "invalid_token_name")
		case errors.Is(err, auth.ErrInvalidAuthorID):
			writeJSONError(w, http.StatusBadRequest, s.translate("errors.invalid_author_id"), "invalid_author_id")
		case errors.Is(err, auth.ErrNotFound):
			writeJSONError(w, http.StatusNotFound, s.translate("errors.api_author_not_found"), "not_found")
		default:
			s.logger.Error("web: create MCP token failed", "author_id", author.AuthorID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		}
		return
	}
	snippet := s.mcpConfigSnippet(plaintext)
	s.logger.Info("web: mcp token created", "author_id", author.AuthorID, "token_id", meta.ID)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":          plaintext,
		"id":             meta.ID,
		"name":           meta.Name,
		"prefix":         meta.Prefix,
		"scopes":         meta.Scopes,
		"created_at":     meta.CreatedAt,
		"config_snippet": snippet,
	})
}

func (s *Server) handleAPIMCPTokenRevoke(w http.ResponseWriter, r *http.Request, tokenID string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if !s.allow(w, r, http.MethodPost) {
		return
	}
	author, ok := s.requireAuthorJSON(w, r)
	if !ok {
		return
	}
	if err := s.auth.RevokeMCPToken(author.AuthorID, tokenID); err != nil {
		switch {
		case errors.Is(err, auth.ErrMCPTokenNotFound), errors.Is(err, auth.ErrNotFound):
			writeJSONError(w, http.StatusNotFound, s.translate("errors.api_mcp_token_not_found"), "not_found")
		case errors.Is(err, auth.ErrInvalidAuthorID):
			writeJSONError(w, http.StatusBadRequest, s.translate("errors.invalid_author_id"), "invalid_author_id")
		default:
			s.logger.Error("web: revoke MCP token failed", "author_id", author.AuthorID, "error", err)
			writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
		}
		return
	}
	s.logger.Info("web: mcp token revoked", "author_id", author.AuthorID, "token_id", tokenID)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": tokenID})
}

func (s *Server) mcpConfigSnippet(token string) string {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	if base == "" {
		base = "http://localhost:8080"
	}
	server := map[string]any{
		"type": "http",
		"url":  base + "/mcp",
		"headers": map[string]string{
			"Authorization": "Bearer " + token,
		},
	}
	cfg := map[string]any{
		"mcpServers": map[string]any{
			"mobiki": server,
		},
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

type authorMCPState struct {
	Error    string
	Name     string
	Scopes   []string
	OneTime  string
	OneTimeN string
}

type mcpTokenView struct {
	ID          string
	Name        string
	Prefix      string
	Scopes      []string
	CreatedAt   time.Time
	LastUsedAt  time.Time
	HasLastUsed bool
}

type mcpOneTimeView struct {
	Token  string
	Config string
	Name   string
	Scopes []string
}

func tokensToView(tokens []auth.MCPTokenMetadata) []mcpTokenView {
	out := make([]mcpTokenView, 0, len(tokens))
	for _, tok := range tokens {
		view := mcpTokenView{
			ID:        tok.ID,
			Name:      tok.Name,
			Prefix:    tok.Prefix,
			Scopes:    append([]string{}, tok.Scopes...),
			CreatedAt: tok.CreatedAt,
		}
		if tok.LastUsedAt != nil {
			view.LastUsedAt = *tok.LastUsedAt
			view.HasLastUsed = true
		}
		out = append(out, view)
	}
	return out
}
