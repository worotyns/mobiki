package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/wiki"
)

type toolDescriptor struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"inputSchema"`
}

const (
	descGetPage = "Read a published wiki page as Markdown with its metadata, revision and URL. Use it before editing to study the page's voice, tone, terminology, language, heading structure, formatting, links and level of detail, and use it to learn local wiki conventions when creating or linking pages."
	descSearch  = "Search published wiki pages with ranked full-text matches. Use it to discover related pages, match the wiki's local style and conventions, and avoid duplicating existing content before writing or editing."
	descIndex   = "List the wiki index: sections and published pages with path, title, revision and updated_at. Use it to understand the wiki's structure and conventions, find related pages and avoid duplication."
	descCreate  = "Create and publish a new wiki page as the token's author. Value over volume: be concise and high-signal; no padding, repetition, inflated length or generic filler (do not pad). Check existing pages with search_page, index and get_page first and avoid duplicate content and duplication. Match the local wiki style, voice, terminology and language; prefer concrete facts over volume; do not invent facts—flag missing information instead of fabricating it; use wiki links where helpful. Returns the published revision, URL and stable block IDs."
	descEdit    = "Replace the full Markdown content of an existing published wiki page and publish a new revision as the token's author. Read before edit: call get_page first and preserve the author's style, voice, tone, terminology, language, heading structure, formatting, links and level of detail. Make only minimal, smallest necessary changes and do not rewrite or restyle unrelated content. Pass expected_revision from get_page to avoid overwriting concurrent changes; conflicts are reported instead of overwritten silently. Do not add padding, repetition or fabricated facts, and write in the page's language."
)

func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func stringArrayProp(description string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items":       map[string]any{"type": "string"},
	}
}

func allTools() []toolDescriptor {
	return []toolDescriptor{
		{
			Name:        "get_page",
			Description: descGetPage,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": stringProp("Normalized page path, for example docs/getting-started."),
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "search_page",
			Description: descSearch,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": stringProp("Search query; all tokens must match."),
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum number of results (1-100, default 10).",
						"minimum":     1,
						"maximum":     100,
						"default":     10,
					},
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "index",
			Description: descIndex,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prefix": stringProp("Optional section prefix, for example docs or docs/guides; omit for the whole wiki."),
				},
				"additionalProperties": false,
			},
		},
		{
			Name:        "create_page",
			Description: descCreate,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    stringProp("New page path using lowercase letters, digits, hyphens, underscores and slashes, for example docs/new-page."),
					"title":   stringProp("Page title (required, at most 200 characters)."),
					"content": stringProp("Optional supported Mobiki Markdown content. Keep it concise and high-signal; omit block ID markers—stable block IDs are assigned automatically."),
					"tags":    stringArrayProp("Optional list of tags (at most 20, each at most 50 characters)."),
				},
				"required":             []string{"path", "title"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "edit_page",
			Description: descEdit,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    stringProp("Existing page path to edit."),
					"content": stringProp("Full new Markdown content for the page. Call get_page first and preserve the author's style; use the supported Mobiki Markdown subset."),
					"title":   stringProp("Optional new title; omit to keep the current title."),
					"tags":    stringArrayProp("Optional replacement tags; omit to keep the current tags."),
					"expected_revision": map[string]any{
						"type":        "integer",
						"description": "Optional revision from get_page. If provided and it no longer matches the current page revision, the edit fails with a conflict instead of overwriting.",
						"minimum":     1,
					},
				},
				"required":             []string{"path", "content"},
				"additionalProperties": false,
			},
		},
	}
}

func toolRequiredScope(name string) (string, bool) {
	switch name {
	case "get_page", "search_page", "index":
		return auth.ScopeSearch, true
	case "create_page", "edit_page":
		return auth.ScopeEdit, true
	default:
		return "", false
	}
}

func allowedTools(identity *auth.MCPTokenIdentity) []toolDescriptor {
	all := allTools()
	out := make([]toolDescriptor, 0, len(all))
	for _, tool := range all {
		scope, ok := toolRequiredScope(tool.Name)
		if !ok {
			continue
		}
		if identity != nil && identity.HasScope(scope) {
			out = append(out, tool)
		}
	}
	return out
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content           []toolContent `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError,omitempty"`
}

func jsonText(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func successResult(v any) toolResult {
	text, err := jsonText(v)
	if err != nil {
		return toolResult{
			Content: []toolContent{{Type: "text", Text: "Failed to encode tool result"}},
			IsError: true,
		}
	}
	return toolResult{
		Content:           []toolContent{{Type: "text", Text: text}},
		StructuredContent: v,
	}
}

func errorResult(message string) toolResult {
	return toolResult{
		Content: []toolContent{{Type: "text", Text: message}},
		IsError: true,
	}
}

type pageResult struct {
	PageID    string    `json:"page_id"`
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Revision  int       `json:"revision"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	CreatedBy string    `json:"created_by"`
	UpdatedBy string    `json:"updated_by"`
	Author    string    `json:"author"`
	Tags      []string  `json:"tags"`
	BlockIDs  []string  `json:"block_ids"`
	URL       string    `json:"url"`
}

type pageContentResult struct {
	pageResult
	Content string `json:"content"`
}

func (s *Service) pageResultFromPath(path string) (*pageResult, error) {
	view, err := s.wiki.GetPage(path)
	if err != nil {
		return nil, err
	}
	meta := view.Snapshot.Meta
	tags := append([]string{}, meta.Tags...)
	blockIDs := make([]string, 0, len(meta.Blocks))
	for _, block := range meta.Blocks {
		blockIDs = append(blockIDs, block.ID)
	}
	return &pageResult{
		PageID:    meta.PageID,
		Path:      view.Snapshot.Path,
		Title:     meta.Title,
		Revision:  view.Snapshot.Revision,
		CreatedAt: meta.CreatedAt,
		UpdatedAt: meta.UpdatedAt,
		CreatedBy: meta.CreatedBy,
		UpdatedBy: meta.UpdatedBy,
		Author:    s.authorName(meta.UpdatedBy),
		Tags:      tags,
		BlockIDs:  blockIDs,
		URL:       s.pageURL(path),
	}, nil
}

type getPageArgs struct {
	Path string `json:"path"`
}

func (s *Service) toolGetPage(authorID string, args getPageArgs) toolResult {
	if strings.TrimSpace(args.Path) == "" {
		return errorResult("path is required")
	}
	view, err := s.wiki.GetPage(args.Path)
	if err != nil {
		if errors.Is(err, wiki.ErrNotFound) {
			return errorResult(fmt.Sprintf("Page not found: %s", args.Path))
		}
		s.logger.Warn("mcp: get_page failed", "path", args.Path, "error", err)
		return errorResult(toolErrorMessage(err))
	}
	meta := view.Snapshot.Meta
	tags := append([]string{}, meta.Tags...)
	blockIDs := make([]string, 0, len(meta.Blocks))
	for _, block := range meta.Blocks {
		blockIDs = append(blockIDs, block.ID)
	}
	res := pageContentResult{
		pageResult: pageResult{
			PageID:    meta.PageID,
			Path:      view.Snapshot.Path,
			Title:     meta.Title,
			Revision:  view.Snapshot.Revision,
			CreatedAt: meta.CreatedAt,
			UpdatedAt: meta.UpdatedAt,
			CreatedBy: meta.CreatedBy,
			UpdatedBy: meta.UpdatedBy,
			Author:    s.authorName(meta.UpdatedBy),
			Tags:      tags,
			BlockIDs:  blockIDs,
			URL:       s.pageURL(view.Snapshot.Path),
		},
		Content: view.Snapshot.Content,
	}
	return successResult(res)
}

type searchPageArgs struct {
	Query string `json:"query"`
	Limit *int   `json:"limit"`
}

type searchPageHit struct {
	Path     string `json:"path"`
	Title    string `json:"title"`
	Excerpt  string `json:"excerpt"`
	Revision int    `json:"revision"`
	Score    int    `json:"score"`
	URL      string `json:"url"`
}

type searchPageResult struct {
	Query   string          `json:"query"`
	Limit   int             `json:"limit"`
	Count   int             `json:"count"`
	Results []searchPageHit `json:"results"`
}

func (s *Service) toolSearchPage(args searchPageArgs) toolResult {
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return errorResult("query is required")
	}
	limit := 10
	if args.Limit != nil {
		limit = *args.Limit
		if limit < 1 || limit > 100 {
			return errorResult("limit must be between 1 and 100")
		}
	}
	hits := s.wiki.Search(query, limit)
	results := make([]searchPageHit, 0, len(hits))
	for _, hit := range hits {
		revision := 0
		if rec, ok := s.wiki.GetByPath(hit.Path); ok && rec != nil {
			revision = rec.Revision
		}
		results = append(results, searchPageHit{
			Path:     hit.Path,
			Title:    hit.Title,
			Excerpt:  hit.Excerpt,
			Revision: revision,
			Score:    hit.Score,
			URL:      s.pageURL(hit.Path),
		})
	}
	return successResult(searchPageResult{
		Query:   query,
		Limit:   limit,
		Count:   len(results),
		Results: results,
	})
}

type indexPathArgs struct {
	Prefix string `json:"prefix"`
}

type indexPageEntry struct {
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Revision  int       `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url"`
}

type indexSectionEntry struct {
	Path            string    `json:"path"`
	DirectPageCount int       `json:"direct_page_count"`
	TotalPages      int       `json:"total_pages"`
	LastUpdated     time.Time `json:"last_updated"`
}

type indexResult struct {
	Prefix   string              `json:"prefix"`
	Sections []indexSectionEntry `json:"sections"`
	Pages    []indexPageEntry    `json:"pages"`
}

func (s *Service) toolIndex(args indexPathArgs) toolResult {
	prefix := strings.TrimSpace(args.Prefix)
	normPrefix := ""
	if prefix != "" {
		norm, err := fsutil.NormalizePagePath(prefix)
		if err != nil {
			return errorResult(fmt.Sprintf("Invalid prefix: %v", err))
		}
		normPrefix = norm
	}
	sections := s.wiki.ChildSections(normPrefix)
	sectionEntries := make([]indexSectionEntry, 0, len(sections))
	for _, section := range sections {
		sectionEntries = append(sectionEntries, indexSectionEntry{
			Path:            section.Path,
			DirectPageCount: section.DirectPageCount,
			TotalPages:      section.TotalPages,
			LastUpdated:     section.LastUpdated,
		})
	}
	all := s.wiki.AllPages()
	pageEntries := make([]indexPageEntry, 0, len(all))
	for _, rec := range all {
		if rec == nil {
			continue
		}
		if normPrefix != "" && rec.Path != normPrefix && !strings.HasPrefix(rec.Path, normPrefix+"/") {
			continue
		}
		pageEntries = append(pageEntries, indexPageEntry{
			Path:      rec.Path,
			Title:     rec.Title,
			Revision:  rec.Revision,
			UpdatedAt: rec.UpdatedAt,
			URL:       s.pageURL(rec.Path),
		})
	}
	return successResult(indexResult{
		Prefix:   normPrefix,
		Sections: sectionEntries,
		Pages:    pageEntries,
	})
}

type createPageArgs struct {
	Path    string   `json:"path"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
}

type editPageArgs struct {
	Path             string    `json:"path"`
	Content          *string   `json:"content"`
	Title            *string   `json:"title"`
	Tags             *[]string `json:"tags"`
	ExpectedRevision *int      `json:"expected_revision"`
}

func (s *Service) abortEditor(pageID, authorID, token string) {
	if err := s.wiki.AbortEditor(pageID, authorID, token); err != nil {
		s.logger.Warn("mcp: failed to clean up editor session", "page_id", pageID, "error", err)
	}
}

func (s *Service) toolCreatePage(authorID string, args createPageArgs) toolResult {
	path := args.Path
	if strings.TrimSpace(path) == "" {
		return errorResult("path is required")
	}
	title := strings.TrimSpace(args.Title)
	if title == "" {
		return errorResult("title is required")
	}
	tags := args.Tags
	if tags == nil {
		tags = []string{}
	}
	session, err := s.wiki.StartNewPage(path, authorID, title)
	if err != nil {
		return errorResult(toolErrorMessage(err))
	}
	draft, _, err := s.wiki.SaveDraft(authorID, session.PageID, session.LockToken, session.DraftVersion, title, tags, args.Content)
	if err != nil {
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(toolErrorMessage(err))
	}
	res, err := s.wiki.Publish(authorID, session.PageID, session.LockToken, 0, draft.DraftVersion, draft.Title, draft.Tags, draft.Content)
	if err != nil {
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(toolErrorMessage(err))
	}
	page, err := s.pageResultFromPath(res.Path)
	if err != nil {
		s.logger.Warn("mcp: created page but could not load summary", "path", res.Path, "error", err)
		return successResult(map[string]any{
			"page_id":  res.PageID,
			"path":     res.Path,
			"revision": res.Revision,
			"url":      s.pageURL(res.Path),
		})
	}
	return successResult(page)
}

func isNotFound(err error) bool {
	return errors.Is(err, wiki.ErrNotFound)
}

func (s *Service) toolEditPage(authorID string, args editPageArgs) toolResult {
	path := args.Path
	if strings.TrimSpace(path) == "" {
		return errorResult("path is required")
	}
	if args.Content == nil {
		return errorResult("content is required; provide the full new Markdown content")
	}
	if args.ExpectedRevision != nil && *args.ExpectedRevision < 1 {
		return errorResult("expected_revision must be >= 1")
	}
	if args.Title != nil && strings.TrimSpace(*args.Title) == "" {
		return errorResult("title must not be empty when provided")
	}
	exists, err := s.wiki.PageExists(path)
	if err != nil {
		return errorResult(toolErrorMessage(err))
	}
	if !exists {
		return errorResult(fmt.Sprintf("Page not found: %s (use create_page to create a new page)", path))
	}
	session, err := s.wiki.OpenEditor(path, authorID)
	if err != nil {
		return errorResult(toolErrorMessage(err))
	}
	if session.IsNew {
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(fmt.Sprintf("Page not found: %s (use create_page to create a new page)", path))
	}
	if args.ExpectedRevision != nil && session.BaseRevision != *args.ExpectedRevision {
		expected := *args.ExpectedRevision
		current := session.BaseRevision
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(fmt.Sprintf("Revision conflict: expected revision %d, current revision is %d; call get_page and retry with the current revision", expected, current))
	}
	title := session.Title
	if args.Title != nil {
		title = *args.Title
	}
	tags := session.Tags
	if args.Tags != nil {
		tags = *args.Tags
	}
	draft, _, err := s.wiki.SaveDraft(authorID, session.PageID, session.LockToken, session.DraftVersion, title, tags, *args.Content)
	if err != nil {
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(toolErrorMessage(err))
	}
	res, err := s.wiki.Publish(authorID, session.PageID, session.LockToken, session.BaseRevision, draft.DraftVersion, draft.Title, draft.Tags, draft.Content)
	if err != nil {
		s.abortEditor(session.PageID, authorID, session.LockToken)
		return errorResult(toolErrorMessage(err))
	}
	page, err := s.pageResultFromPath(res.Path)
	if err != nil {
		s.logger.Warn("mcp: edited page but could not load summary", "path", res.Path, "error", err)
		return successResult(map[string]any{
			"page_id":  res.PageID,
			"path":     res.Path,
			"revision": res.Revision,
			"url":      s.pageURL(res.Path),
		})
	}
	return successResult(page)
}
