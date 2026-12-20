// Package mcp implements Mobiki's Streamable HTTP MCP (Model Context Model)
// endpoint: JSON-RPC 2.0 over HTTP POST /mcp authenticated by per-author
// bearer tokens.
package mcp

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/wiki"
)

// Instructions is returned in every initialize result. It is independent of
// the token identity and scopes and contains no secrets. The same guidance is
// also embedded in tool descriptions because some clients do not forward
// initialize.instructions to the model.
const Instructions = `Mobiki is a knowledge wiki. Follow these rules whenever you read or write pages:

- Value over volume: every sentence must add value. Write concise, high-signal pages and edits; no padding, repetition, inflated length, or generic filler (do not pad). Prefer short focused pages and split or link related pages instead of duplicating content.
- Read before edit: before editing an existing page, call get_page first and study its voice, tone, terminology, language, heading structure, formatting, links and level of detail. Preserve the author's style and make only minimal, smallest changes needed; do not rewrite or restyle unrelated content.
- For new pages, inspect related pages with search_page, index and get_page to match local conventions and language, avoid duplication, and use wiki links where helpful. Do not invent facts or fabricate details; if information is missing, keep the page concise and flag the gap instead of making it up.
- Reply and write in the language of the page or the user. Keep the existing page author's language unless the user explicitly asks for a translation.
- Preserve the wiki's supported Markdown subset and structure; do not use raw HTML or scripts.
- When editing, pass expected_revision from get_page to avoid overwriting concurrent changes. If the revision is stale or a conflict is returned, re-read the page and merge carefully instead of forcing a blind overwrite.
- Use only the tools allowed by this token's scopes; authors, tokens and configuration cannot be modified through MCP tools.`

// Service implements the MCP JSON-RPC server over wiki and auth services.
type Service struct {
	wiki    *wiki.Service
	auth    *auth.Service
	baseURL string
	now     func() time.Time
	logger  *slog.Logger
}

// Option customizes a Service.
type Option func(*Service)

// WithClock injects the clock used for display names and timestamps.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithLogger injects the logger used for server-side diagnostics. Tokens are
// never logged.
func WithLogger(l *slog.Logger) Option {
	return func(s *Service) {
		if l != nil {
			s.logger = l
		}
	}
}

// New constructs an MCP service.
func New(wikiSvc *wiki.Service, authSvc *auth.Service, baseURL string, opts ...Option) (*Service, error) {
	if wikiSvc == nil {
		return nil, errors.New("mcp: wiki service is required")
	}
	if authSvc == nil {
		return nil, errors.New("mcp: auth service is required")
	}
	s := &Service{
		wiki:    wikiSvc,
		auth:    authSvc,
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		now:     time.Now,
		logger:  slog.Default(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	return s, nil
}

func (s *Service) pageURL(path string) string {
	path = strings.TrimPrefix(path, "/")
	if s.baseURL == "" {
		return "/" + path
	}
	return s.baseURL + "/" + path
}

func (s *Service) authorName(authorID string) string {
	if strings.TrimSpace(authorID) == "" {
		return "Unknown"
	}
	author, err := s.auth.GetAuthor(authorID)
	if err == nil && author != nil {
		return auth.VisibleDisplayName(author, s.now())
	}
	return authorID
}

func toolErrorMessage(err error) string {
	if err == nil {
		return "Operation failed"
	}
	var locked *wiki.LockedError
	switch {
	case errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked):
		return "Page is locked by another editor; wait for the lock to expire or ask that author to release it"
	case errors.Is(err, wiki.ErrPageExists):
		return "Page already exists at this path; use edit_page to update an existing page"
	case errors.Is(err, wiki.ErrPathConflict):
		return "Page path conflicts with an existing page"
	case errors.Is(err, wiki.ErrRevisionConflict):
		return fmt.Sprintf("Revision conflict: %v", err)
	case errors.Is(err, wiki.ErrLockExpired):
		return "Edit lock expired"
	case errors.Is(err, wiki.ErrInvalidToken), errors.Is(err, wiki.ErrForbidden):
		return "Not allowed to modify this page"
	case errors.Is(err, wiki.ErrInvalidPath):
		return fmt.Sprintf("Invalid page path: %v", err)
	case errors.Is(err, wiki.ErrInvalidInput):
		return fmt.Sprintf("Invalid input: %v", err)
	case errors.Is(err, wiki.ErrInvalidDocument):
		return fmt.Sprintf("Invalid document: %v", err)
	case errors.Is(err, wiki.ErrNotFound):
		return "Page not found"
	case errors.Is(err, wiki.ErrCorrupt):
		return "Page data is corrupt or unreadable"
	case errors.Is(err, wiki.ErrConflict):
		return fmt.Sprintf("Conflict: %v", err)
	default:
		return "Operation failed"
	}
}
