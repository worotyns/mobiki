package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/diff"
	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/index"
	"github.com/worotyns/mobiki/internal/wiki"
)

type pageListItem struct {
	Path       string
	Title      string
	Excerpt    string
	UpdatedAt  time.Time
	AuthorID   string
	AuthorName string
}

type sectionCard struct {
	Path            string
	Title           string
	Description     string
	PageCount       int
	DirectPageCount int
	LastUpdated     time.Time
}

type breadcrumbItem struct {
	Label   string
	URL     string
	Current bool
}

type landingView struct {
	Sections []sectionCard
	Recent   []pageListItem
}

type wikiPageView struct {
	Page          *wiki.PageView
	Path          string
	UpdatedByName string
	CanEdit       bool
	LoginURL      string
	Breadcrumbs   []breadcrumbItem
	Children      []pageListItem
	ChildSections []sectionCard
}

type sectionPageView struct {
	Path          string
	Title         string
	Description   string
	TotalPages    int
	Breadcrumbs   []breadcrumbItem
	Children      []pageListItem
	ChildSections []sectionCard
	EditURL       string
	LoginURL      string
}

type globalIndexSection struct {
	Path        string
	Title       string
	Description string
	PageCount   int
	Pages       []pageListItem
}

type globalIndexView struct {
	Sections    []globalIndexSection
	TotalPages  int
	Breadcrumbs []breadcrumbItem
}

type notFoundView struct {
	Path     string
	EditURL  string
	LoginURL string
}

type lockedView struct {
	Path          string
	Lock          wiki.LockInfo
	LockAuthor    string
	LockAuthorURL string
	PageURL       string
	HistoryURL    string
}

type createPageView struct {
	Path  string
	Title string
	Error string
}

type newPageView struct {
	Path  string
	Title string
	Error string
}

type historyRevisionItem struct {
	Number           int
	PreviousRevision int
	UpdatedAt        time.Time
	AuthorID         string
	Author           string
	Title            string
	IsCurrent        bool
}

type historyView struct {
	Path            string
	Title           string
	Revisions       []historyRevisionItem
	CurrentRevision int
	CanRestore      bool
	LoggedIn        bool
	Lock            *wiki.LockInfo
	LockAuthor      string
	EditURL         string
	PageURL         string
}

type revisionView struct {
	Path             string
	Revision         int
	PreviousRevision int
	CurrentRevision  int
	Title            string
	UpdatedAt        time.Time
	AuthorID         string
	Author           string
	HTML             template.HTML
	IsCurrent        bool
}

type diffRevisionItem struct {
	Number    int
	UpdatedAt time.Time
	AuthorID  string
	Author    string
	Title     string
}

type diffPageView struct {
	Path       string
	From       diffRevisionItem
	To         diffRevisionItem
	FromURL    string
	ToURL      string
	PageURL    string
	HistoryURL string
	Diff       diff.Result
}

type recentView struct {
	Pages []pageListItem
}

type onThisDayItem struct {
	Path        string
	Title       string
	Revision    int
	UpdatedAt   time.Time
	AuthorID    string
	AuthorName  string
	PageURL     string
	RevisionURL string
	Tags        []string
}

type onThisDayYearGroup struct {
	Year    int
	Entries []onThisDayItem
}

type onThisDayView struct {
	Today    string
	TodayISO string
	Groups   []onThisDayYearGroup
}

type searchView struct {
	Query    string
	Searched bool
	Results  []index.SearchResult
}

type authorProfileView struct {
	Profile     *auth.Author
	DisplayName string
	Stats       index.AuthorStats
	Pages       []pageListItem
	IsSelf      bool
	NameChanged bool
	ChangeError string
	ChangeInput string
	// MCP access (self only).
	MCPTokens        []mcpTokenView
	MCPError         string
	MCPName          string
	MCPSearchChecked bool
	MCPEditChecked   bool
	MCPOneTime       *mcpOneTimeView
	MCPRevoked       bool
}

type loginView struct {
	Mode string
	Next string
}

type logoutView struct {
	SignedIn bool
}

type editorConfigJSON struct {
	PageID              string          `json:"pageId"`
	Path                string          `json:"path"`
	Token               string          `json:"token"`
	DraftVersion        int             `json:"draftVersion"`
	ExpectedRevision    int             `json:"expectedRevision"`
	Title               string          `json:"title"`
	Tags                []string        `json:"tags"`
	Content             string          `json:"content"`
	BlockIDs            []string        `json:"blockIds"`
	IsNew               bool            `json:"isNew"`
	CSRFToken           string          `json:"csrfToken"`
	AutosaveDebounceMs  int             `json:"autosaveDebounceMs"`
	HeartbeatIntervalMs int             `json:"heartbeatIntervalMs"`
	Endpoints           editorEndpoints `json:"endpoints"`
}

type editorEndpoints struct {
	Draft     string `json:"draft"`
	Publish   string `json:"publish"`
	Heartbeat string `json:"heartbeat"`
	Assets    string `json:"assets"`
}

type editorView struct {
	Path    string
	Title   string
	Tags    []string
	IsNew   bool
	Config  template.JS
	PageURL string
}

func (s *Server) buildPageItem(rec *index.PageRecord) pageListItem {
	return pageListItem{
		Path:       rec.Path,
		Title:      rec.Title,
		Excerpt:    rec.Excerpt,
		UpdatedAt:  rec.UpdatedAt,
		AuthorID:   rec.UpdatedBy,
		AuthorName: s.authorName(rec.UpdatedBy),
	}
}

func (s *Server) buildPageList(records []*index.PageRecord) []pageListItem {
	items := make([]pageListItem, 0, len(records))
	for _, rec := range records {
		if rec == nil {
			continue
		}
		items = append(items, s.buildPageItem(rec))
	}
	return items
}

func lastPathSegment(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func (s *Server) configuredSection(path string) (config.SectionConfig, bool) {
	for _, sec := range s.cfg.Sections {
		if sec.Path == path {
			if strings.TrimSpace(sec.Title) == "" {
				sec.Title = config.PrettifySegment(sec.Path)
			}
			return sec, true
		}
	}
	return config.SectionConfig{}, false
}

// sectionCardTitle resolves the visible label for a section card or global
// index group. Configured top-level titles take precedence; otherwise the
// title of a page stored exactly at the section path is used, falling back to
// a prettified last path segment.
func (s *Server) sectionCardTitle(path string) string {
	if sec, ok := s.configuredSection(path); ok && strings.TrimSpace(sec.Title) != "" {
		return sec.Title
	}
	if rec, ok := s.wiki.GetByPath(path); ok && strings.TrimSpace(rec.Title) != "" {
		return rec.Title
	}
	return config.PrettifySegment(lastPathSegment(path))
}

func (s *Server) sectionDescription(path string) string {
	if sec, ok := s.configuredSection(path); ok {
		return sec.Description
	}
	return ""
}

// breadcrumbLabel resolves a breadcrumb label for an ancestor prefix: a page
// stored at that prefix wins, then a configured top-level section title, then
// a prettified path segment.
func (s *Server) breadcrumbLabel(prefix string) string {
	if rec, ok := s.wiki.GetByPath(prefix); ok && strings.TrimSpace(rec.Title) != "" {
		return rec.Title
	}
	if !strings.Contains(prefix, "/") {
		if sec, ok := s.configuredSection(prefix); ok && strings.TrimSpace(sec.Title) != "" {
			return sec.Title
		}
	}
	return config.PrettifySegment(lastPathSegment(prefix))
}

func (s *Server) buildBreadcrumbs(path, currentLabel string) []breadcrumbItem {
	path = strings.Trim(path, "/")
	if path == "" {
		return []breadcrumbItem{{Label: s.translate("partials.breadcrumbs_home"), Current: true}}
	}
	segments := strings.Split(path, "/")
	items := make([]breadcrumbItem, 0, len(segments)+1)
	items = append(items, breadcrumbItem{Label: s.translate("partials.breadcrumbs_home"), URL: "/"})
	for i := range segments {
		prefix := strings.Join(segments[:i+1], "/")
		isLast := i == len(segments)-1
		label := ""
		if isLast && strings.TrimSpace(currentLabel) != "" {
			label = strings.TrimSpace(currentLabel)
		} else {
			label = s.breadcrumbLabel(prefix)
		}
		item := breadcrumbItem{Label: label, URL: "/" + prefix}
		if isLast {
			item.URL = ""
			item.Current = true
		}
		items = append(items, item)
	}
	return items
}

func (s *Server) buildSectionCards(summaries []index.SectionSummary) []sectionCard {
	byPath := make(map[string]sectionCard, len(summaries))
	for _, sum := range summaries {
		if sum.Path == "" || sum.Path == "home" {
			continue
		}
		byPath[sum.Path] = sectionCard{
			Path:            sum.Path,
			Title:           s.sectionCardTitle(sum.Path),
			Description:     s.sectionDescription(sum.Path),
			PageCount:       sum.TotalPages,
			DirectPageCount: sum.DirectPageCount,
			LastUpdated:     sum.LastUpdated,
		}
	}
	out := make([]sectionCard, 0, len(byPath))
	used := make(map[string]bool, len(byPath))
	for _, sec := range s.cfg.Sections {
		if card, ok := byPath[sec.Path]; ok && !used[sec.Path] {
			out = append(out, card)
			used[sec.Path] = true
		}
	}
	rest := make([]sectionCard, 0, len(byPath)-len(out))
	for path, card := range byPath {
		if !used[path] {
			rest = append(rest, card)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })
	return append(out, rest...)
}

func (s *Server) buildSectionListing(path string) ([]pageListItem, []sectionCard, int) {
	children := s.buildPageList(s.wiki.DirectChildren(path))
	directPaths := make(map[string]bool, len(children))
	for _, child := range children {
		directPaths[child.Path] = true
	}
	rawSections := s.wiki.ChildSections(path)
	total := 0
	for _, sum := range rawSections {
		total += sum.TotalPages
	}
	cards := s.buildSectionCards(rawSections)
	sections := make([]sectionCard, 0, len(cards))
	for _, card := range cards {
		if directPaths[card.Path] {
			continue
		}
		sections = append(sections, card)
	}
	return children, sections, total
}

func (s *Server) sectionPageTitle(path string) string {
	if !strings.Contains(path, "/") {
		if sec, ok := s.configuredSection(path); ok && strings.TrimSpace(sec.Title) != "" {
			return sec.Title
		}
	}
	if rec, ok := s.wiki.GetByPath(path); ok && strings.TrimSpace(rec.Title) != "" {
		return rec.Title
	}
	return config.PrettifySegment(lastPathSegment(path))
}

func (s *Server) globalIndexSections() ([]globalIndexSection, int) {
	records := s.wiki.AllPages()
	groups := make(map[string]*globalIndexSection)
	total := 0
	for _, rec := range records {
		if rec == nil {
			continue
		}
		top := rec.Path
		if i := strings.Index(top, "/"); i >= 0 {
			top = top[:i]
		}
		group := groups[top]
		if group == nil {
			group = &globalIndexSection{Path: top}
			groups[top] = group
		}
		group.Pages = append(group.Pages, s.buildPageItem(rec))
		total++
	}
	for path, group := range groups {
		group.Title = s.sectionCardTitle(path)
		group.Description = s.sectionDescription(path)
		group.PageCount = len(group.Pages)
		sort.Slice(group.Pages, func(i, j int) bool {
			if group.Pages[i].Path != group.Pages[j].Path {
				return group.Pages[i].Path < group.Pages[j].Path
			}
			return group.Pages[i].Title < group.Pages[j].Title
		})
	}
	out := make([]globalIndexSection, 0, len(groups))
	used := make(map[string]bool, len(groups))
	for _, sec := range s.cfg.Sections {
		if group, ok := groups[sec.Path]; ok && !used[sec.Path] {
			out = append(out, *group)
			used[sec.Path] = true
		}
	}
	rest := make([]globalIndexSection, 0, len(groups)-len(out))
	for path, group := range groups {
		if !used[path] {
			rest = append(rest, *group)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })
	out = append(out, rest...)
	return out, total
}

func (s *Server) renderPageView(w http.ResponseWriter, r *http.Request, view *wiki.PageView, path string) {
	canEdit := s.currentAuthor(r) != nil
	loginURL := "/login?next=" + url.QueryEscape("/"+path+"/edit")
	children, childSections, _ := s.buildSectionListing(path)
	data := pageData{
		Title: view.Snapshot.Meta.Title,
		Path:  path,
		Data: wikiPageView{
			Page:          view,
			Path:          path,
			UpdatedByName: s.authorName(view.Snapshot.Meta.UpdatedBy),
			CanEdit:       canEdit,
			LoginURL:      loginURL,
			Breadcrumbs:   s.buildBreadcrumbs(path, view.Snapshot.Meta.Title),
			Children:      children,
			ChildSections: childSections,
		},
	}
	data = s.withContentSEO(data, path, view.Snapshot.Meta.Title, view.Snapshot.Meta.Tags, view.Snapshot.Content)
	s.render(w, r, http.StatusOK, "page.html", data)
}

func (s *Server) renderNotFound(w http.ResponseWriter, r *http.Request, path string) {
	editURL := "/" + path + "/edit"
	loginURL := "/login?next=" + url.QueryEscape(editURL)
	data := pageData{
		Title: s.translate("notfound.heading"),
		Path:  path,
		Data: notFoundView{
			Path:     path,
			EditURL:  editURL,
			LoginURL: loginURL,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.notfound_desc", s.cfg.SiteName), true)
	s.render(w, r, http.StatusNotFound, "notfound.html", data)
}

func (s *Server) renderLocked(w http.ResponseWriter, r *http.Request, path string, lock wiki.LockInfo) {
	data := pageData{
		Title: s.translate("meta.locked_title"),
		Path:  path,
		Data: lockedView{
			Path:          path,
			Lock:          lock,
			LockAuthor:    s.authorName(lock.AuthorID),
			LockAuthorURL: "/author/" + url.PathEscape(lock.AuthorID),
			PageURL:       "/" + path,
			HistoryURL:    "/" + path + "/history",
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.locked_desc", s.cfg.SiteName), true)
	s.render(w, r, http.StatusLocked, "locked.html", data)
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	recent := s.wiki.Recent(10)
	sections := s.buildSectionCards(s.wiki.ChildSections(""))
	data := pageData{
		Data: landingView{
			Sections: sections,
			Recent:   s.buildPageList(recent),
		},
	}
	data = s.withLandingSEO(data, recent)
	s.render(w, r, http.StatusOK, "home.html", data)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	sections, total := s.globalIndexSections()
	data := pageData{
		Title: s.translate("index.heading"),
		Path:  "index",
		Data: globalIndexView{
			Sections:    sections,
			TotalPages:  total,
			Breadcrumbs: s.buildBreadcrumbs("index", s.translate("index.heading")),
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.index_desc", s.cfg.SiteName), false)
	s.render(w, r, http.StatusOK, "index.html", data)
}

func (s *Server) renderSectionIndex(w http.ResponseWriter, r *http.Request, path string) {
	children, sections, total := s.buildSectionListing(path)
	title := s.sectionPageTitle(path)
	description := s.sectionDescription(path)
	editURL := "/" + path + "/edit"
	loginURL := "/login?next=" + url.QueryEscape(editURL)
	data := pageData{
		Title: title,
		Path:  path,
		Data: sectionPageView{
			Path:          path,
			Title:         title,
			Description:   description,
			TotalPages:    total,
			Breadcrumbs:   s.buildBreadcrumbs(path, title),
			Children:      children,
			ChildSections: sections,
			EditURL:       editURL,
			LoginURL:      loginURL,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.section_desc", title, s.cfg.SiteName), false)
	s.render(w, r, http.StatusOK, "section.html", data)
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request, rawPath string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	view, err := s.wiki.GetPage(norm)
	if err == nil {
		s.renderPageView(w, r, view, norm)
		return
	}
	switch {
	case errors.Is(err, wiki.ErrNotFound):
		if s.wiki.HasDescendants(norm) {
			s.renderSectionIndex(w, r, norm)
			return
		}
		s.renderNotFound(w, r, norm)
	case errors.Is(err, wiki.ErrCorrupt):
		s.renderCorruptPage(w, r, err)
	case errors.Is(err, wiki.ErrInvalidPath), errors.Is(err, wiki.ErrInvalidInput):
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
	default:
		s.logger.Error("web: page load failed", "path", norm, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
	}
}

func (s *Server) handleEdit(w http.ResponseWriter, r *http.Request, rawPath string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.Path), http.StatusFound)
		return
	}
	session, err := s.wiki.OpenEditor(norm, author.AuthorID)
	if err == nil {
		s.renderEditor(w, r, session)
		return
	}
	var locked *wiki.LockedError
	if errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked) {
		var info wiki.LockInfo
		if errors.As(err, &locked) {
			info = locked.Lock
		} else if l, ok := s.wiki.LockStatusByPath(norm); ok {
			info = l
		}
		s.renderLocked(w, r, norm, info)
		return
	}
	switch {
	case errors.Is(err, wiki.ErrNotFound):
		data := pageData{
			Title: s.translate("create.heading"),
			Path:  norm,
			Data: createPageView{
				Path:  norm,
				Title: "",
			},
		}
		data = s.withSystemSEO(data, s.translate("meta.create_desc", s.cfg.SiteName), true)
		s.render(w, r, http.StatusOK, "create.html", data)
	case errors.Is(err, wiki.ErrCorrupt):
		s.renderCorruptPage(w, r, err)
	case errors.Is(err, wiki.ErrInvalidPath):
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
	case errors.Is(err, wiki.ErrInvalidInput):
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_request_heading"), s.translate("errors.invalid_edit_session"))
	default:
		s.logger.Error("web: open editor failed", "path", norm, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
	}
}

func (s *Server) renderEditor(w http.ResponseWriter, r *http.Request, session *wiki.EditorSession) {
	csrf := ""
	if sess := s.currentSession(r); sess != nil {
		csrf = sess.CSRFToken
	}
	tags := session.Tags
	if tags == nil {
		tags = []string{}
	}
	blockIDs := session.BlockIDs
	if blockIDs == nil {
		blockIDs = []string{}
	}
	cfg := editorConfigJSON{
		PageID:              session.PageID,
		Path:                session.Path,
		Token:               session.LockToken,
		DraftVersion:        session.DraftVersion,
		ExpectedRevision:    session.BaseRevision,
		Title:               session.Title,
		Tags:                tags,
		Content:             session.Content,
		BlockIDs:            blockIDs,
		IsNew:               session.IsNew,
		CSRFToken:           csrf,
		AutosaveDebounceMs:  int(config.DefaultAutosave / time.Millisecond),
		HeartbeatIntervalMs: int(config.DefaultHeartbeat / time.Millisecond),
		Endpoints: editorEndpoints{
			Draft:     "/api/draft",
			Publish:   "/api/publish",
			Heartbeat: "/api/heartbeat",
			Assets:    "/api/assets",
		},
	}
	encoded, err := encodeHTMLJSON(cfg)
	if err != nil {
		s.logger.Error("web: encode editor config failed", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		return
	}
	data := pageData{
		Title: s.translate("meta.editor_title", session.Path),
		Path:  session.Path,
		CSRF:  csrf,
		Data: editorView{
			Path:    session.Path,
			Title:   session.Title,
			Tags:    tags,
			IsNew:   session.IsNew,
			Config:  encoded,
			PageURL: "/" + session.Path,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.editor_desc", session.Path, s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "editor.html", data)
}

func (s *Server) parseForm(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		if isTooLargeError(err) {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSONError(w, http.StatusRequestEntityTooLarge, s.translate("errors.request_body_too_large"), "request_too_large")
			} else {
				s.renderError(w, r, http.StatusRequestEntityTooLarge, s.translate("errors.request_too_large_heading"), s.translate("errors.form_too_large_message"))
			}
			return false
		}
	}
	return true
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request, rawPath string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/"+norm+"/edit"), http.StatusSeeOther)
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	title := r.PostForm.Get("title")
	_, err = s.wiki.StartNewPage(norm, author.AuthorID, title)
	if err == nil {
		http.Redirect(w, r, "/"+norm+"/edit", http.StatusSeeOther)
		return
	}
	status := http.StatusBadRequest
	message := s.translate("errors.create_failed")
	var locked *wiki.LockedError
	switch {
	case errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked):
		status = http.StatusLocked
		message = s.translate("errors.create_locked")
	case errors.Is(err, wiki.ErrPageExists):
		status = http.StatusConflict
		message = s.translate("errors.create_exists")
	case errors.Is(err, wiki.ErrPathConflict):
		status = http.StatusConflict
		message = s.translate("errors.create_path_conflict")
	case errors.Is(err, wiki.ErrConflict):
		status = http.StatusConflict
		message = s.translate("errors.create_conflict")
	case errors.Is(err, wiki.ErrInvalidInput):
		status = http.StatusBadRequest
		message = s.translate("errors.create_invalid_title")
	case errors.Is(err, wiki.ErrInvalidPath):
		status = http.StatusBadRequest
		message = s.translate("errors.create_invalid_path")
	case errors.Is(err, wiki.ErrCorrupt):
		s.renderCorruptPage(w, r, err)
		return
	default:
		s.logger.Error("web: start new page failed", "path", norm, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		return
	}
	data := pageData{
		Title: s.translate("create.heading"),
		Path:  norm,
		Data: createPageView{
			Path:  norm,
			Title: title,
			Error: message,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.create_desc", s.cfg.SiteName), true)
	s.render(w, r, status, "create.html", data)
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request, rawPath string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	infos, err := s.wiki.History(norm)
	if err != nil {
		switch {
		case errors.Is(err, wiki.ErrNotFound):
			s.renderNotFound(w, r, norm)
		case errors.Is(err, wiki.ErrCorrupt):
			s.renderCorruptPage(w, r, err)
		case errors.Is(err, wiki.ErrInvalidPath):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		default:
			s.logger.Error("web: history load failed", "path", norm, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	author := s.currentAuthor(r)
	current := 0
	if len(infos) > 0 {
		current = infos[0].Revision
	}
	items := make([]historyRevisionItem, 0, len(infos))
	for i, info := range infos {
		prev := 0
		if i+1 < len(infos) {
			prev = infos[i+1].Revision
		}
		items = append(items, historyRevisionItem{
			Number:           info.Revision,
			PreviousRevision: prev,
			UpdatedAt:        info.Meta.UpdatedAt,
			AuthorID:         info.Meta.UpdatedBy,
			Author:           s.authorName(info.Meta.UpdatedBy),
			Title:            info.Meta.Title,
			IsCurrent:        info.Revision == current,
		})
	}
	view := historyView{
		Path:            norm,
		Title:           infos[0].Meta.Title,
		Revisions:       items,
		CurrentRevision: current,
		LoggedIn:        author != nil,
		EditURL:         "/" + norm + "/edit",
		PageURL:         "/" + norm,
	}
	if lock, ok := s.wiki.LockStatusByPath(norm); ok {
		lockCopy := lock
		view.Lock = &lockCopy
		view.LockAuthor = s.authorName(lock.AuthorID)
	}
	view.CanRestore = author != nil && view.Lock == nil
	data := pageData{
		Title: s.translate("meta.history_title", view.Title),
		Path:  norm,
		Data:  view,
	}
	data = s.withSystemSEO(data, s.translate("meta.history_desc", view.Title, s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "history.html", data)
}

func splitActionPath(raw, marker string) (string, string, bool) {
	idx := strings.LastIndex(raw, marker)
	if idx <= 0 {
		return "", "", false
	}
	prefix := strings.TrimPrefix(raw[:idx], "/")
	rest := raw[idx+len(marker):]
	return prefix, rest, true
}

func (s *Server) handleRevision(w http.ResponseWriter, r *http.Request, rawPath, rawRev string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	rev, err := strconv.Atoi(rawRev)
	if err != nil || rev < 1 {
		s.renderErrorWithLink(w, r, http.StatusBadRequest, s.translate("errors.invalid_revision_heading"), s.translate("errors.invalid_revision_number"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		return
	}
	view, err := s.wiki.GetRevision(norm, rev)
	if err != nil {
		switch {
		case errors.Is(err, wiki.ErrNotFound), errors.Is(err, wiki.ErrRevisionNotFound):
			s.renderErrorWithLink(w, r, http.StatusNotFound, s.translate("errors.revision_not_found_heading"), s.translate("errors.revision_not_found_message"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		case errors.Is(err, wiki.ErrCorrupt):
			s.renderCorruptPage(w, r, err)
		case errors.Is(err, wiki.ErrInvalidPath):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		default:
			s.logger.Error("web: revision load failed", "path", norm, "revision", rev, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	prev := 0
	if hist, herr := s.wiki.History(norm); herr == nil {
		for _, info := range hist {
			if info.Revision < rev && info.Revision > prev {
				prev = info.Revision
			}
		}
	}
	data := pageData{
		Title: s.translate("meta.revision_title", view.Snapshot.Meta.Title, rev),
		Path:  norm,
		Data: revisionView{
			Path:             norm,
			Revision:         rev,
			PreviousRevision: prev,
			CurrentRevision:  view.CurrentRevision,
			Title:            view.Snapshot.Meta.Title,
			UpdatedAt:        view.Snapshot.Meta.UpdatedAt,
			AuthorID:         view.Snapshot.Meta.UpdatedBy,
			Author:           s.authorName(view.Snapshot.Meta.UpdatedBy),
			HTML:             view.HTML,
			IsCurrent:        rev == view.CurrentRevision,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.revision_desc", rev, view.Snapshot.Meta.Title, s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "revision.html", data)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request, rawPath, rawFrom, rawTo string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	from, errFrom := strconv.Atoi(rawFrom)
	to, errTo := strconv.Atoi(rawTo)
	if errFrom != nil || errTo != nil || from < 1 || to < 1 {
		s.renderErrorWithLink(w, r, http.StatusBadRequest, s.translate("errors.invalid_revision_heading"),
			s.translate("errors.invalid_revision_numbers"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		return
	}
	view, err := s.wiki.Diff(norm, from, to)
	if err != nil {
		switch {
		case errors.Is(err, wiki.ErrNotFound), errors.Is(err, wiki.ErrRevisionNotFound):
			s.renderErrorWithLink(w, r, http.StatusNotFound, s.translate("errors.revision_not_found_heading"),
				s.translate("errors.revision_not_found_message"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		case errors.Is(err, wiki.ErrCorrupt):
			s.renderCorruptPage(w, r, err)
		case errors.Is(err, wiki.ErrInvalidPath), errors.Is(err, wiki.ErrInvalidInput):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		default:
			s.logger.Error("web: diff load failed", "path", norm, "from", from, "to", to, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	item := func(rev wiki.DiffRevision) diffRevisionItem {
		return diffRevisionItem{
			Number:    rev.Revision,
			UpdatedAt: rev.Meta.UpdatedAt,
			AuthorID:  rev.Meta.UpdatedBy,
			Author:    s.authorName(rev.Meta.UpdatedBy),
			Title:     rev.Meta.Title,
		}
	}
	data := pageData{
		Title: s.translate("meta.diff_title", norm, view.From.Revision, view.To.Revision),
		Path:  norm,
		Data: diffPageView{
			Path:       norm,
			From:       item(view.From),
			To:         item(view.To),
			FromURL:    "/" + norm + "/revisions/" + strconv.Itoa(view.From.Revision),
			ToURL:      "/" + norm + "/revisions/" + strconv.Itoa(view.To.Revision),
			PageURL:    "/" + norm,
			HistoryURL: "/" + norm + "/history",
			Diff:       view.Diff,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.diff_desc", norm, view.From.Revision, view.To.Revision, s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "diff.html", data)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request, rawPath, rawRev string) {
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_page_path_heading"), s.translate("errors.invalid_page_path_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
		return
	}
	rev, err := strconv.Atoi(rawRev)
	if err != nil || rev < 1 {
		s.renderErrorWithLink(w, r, http.StatusBadRequest, s.translate("errors.invalid_revision_heading"), s.translate("errors.invalid_revision_number"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	expectedRaw := r.PostForm.Get("expected_revision")
	expected, err := strconv.Atoi(expectedRaw)
	if err != nil || expected < 0 {
		s.renderErrorWithLink(w, r, http.StatusBadRequest, s.translate("errors.invalid_request_heading"), s.translate("errors.expected_revision_missing"), "/"+norm+"/history", s.translate("errors.back_to_history"))
		return
	}
	res, err := s.wiki.Restore(norm, rev, author.AuthorID, expected)
	if err == nil {
		http.Redirect(w, r, "/"+res.Path, http.StatusSeeOther)
		return
	}
	var locked *wiki.LockedError
	if errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked) {
		var info wiki.LockInfo
		if errors.As(err, &locked) {
			info = locked.Lock
		} else if l, ok := s.wiki.LockStatusByPath(norm); ok {
			info = l
		}
		s.renderLocked(w, r, norm, info)
		return
	}
	switch {
	case errors.Is(err, wiki.ErrRevisionConflict), errors.Is(err, wiki.ErrConflict):
		s.renderErrorWithLink(w, r, http.StatusConflict, s.translate("errors.restore_conflict_heading"),
			s.translate("errors.restore_conflict_message"),
			"/"+norm+"/history", s.translate("errors.back_to_history"))
	case errors.Is(err, wiki.ErrNotFound), errors.Is(err, wiki.ErrRevisionNotFound):
		s.renderErrorWithLink(w, r, http.StatusNotFound, s.translate("errors.revision_not_found_heading"), s.translate("errors.revision_not_found_message"), "/"+norm+"/history", s.translate("errors.back_to_history"))
	case errors.Is(err, wiki.ErrCorrupt):
		s.renderCorruptPage(w, r, err)
	case errors.Is(err, wiki.ErrInvalidInput), errors.Is(err, wiki.ErrInvalidPath):
		s.renderErrorWithLink(w, r, http.StatusBadRequest, s.translate("errors.invalid_request_heading"), s.translate("errors.restore_invalid"), "/"+norm+"/history", s.translate("errors.back_to_history"))
	default:
		s.logger.Error("web: restore failed", "path", norm, "revision", rev, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
	}
}

func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	data := pageData{
		Title: s.translate("recent.heading"),
		Data:  recentView{Pages: s.buildPageList(s.wiki.Recent(50))},
	}
	data = s.withSystemSEO(data, s.translate("meta.recent_desc", s.cfg.SiteName), false)
	s.render(w, r, http.StatusOK, "recent.html", data)
}

func (s *Server) handleOnThisDay(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	entries, err := s.wiki.OnThisDay(now)
	if err != nil {
		s.logger.Error("web: on this day load failed", "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		return
	}
	view := onThisDayView{
		Today:    s.formatDayMonth(now),
		TodayISO: now.Format("2006-01-02"),
		Groups:   make([]onThisDayYearGroup, 0),
	}
	for _, entry := range entries {
		item := onThisDayItem{
			Path:        entry.Path,
			Title:       entry.Title,
			Revision:    entry.Revision,
			UpdatedAt:   entry.UpdatedAt,
			AuthorID:    entry.UpdatedBy,
			AuthorName:  s.authorName(entry.UpdatedBy),
			PageURL:     "/" + entry.Path,
			RevisionURL: "/" + entry.Path + "/revisions/" + strconv.Itoa(entry.Revision),
			Tags:        entry.Tags,
		}
		if n := len(view.Groups); n > 0 && view.Groups[n-1].Year == entry.Year {
			view.Groups[n-1].Entries = append(view.Groups[n-1].Entries, item)
		} else {
			view.Groups = append(view.Groups, onThisDayYearGroup{Year: entry.Year, Entries: []onThisDayItem{item}})
		}
	}
	data := pageData{
		Title: s.translate("on_this_day.heading"),
		Path:  "on-this-day",
		Data:  view,
	}
	data = s.withSystemSEO(data, s.translate("meta.on_this_day_desc", s.cfg.SiteName), false)
	s.render(w, r, http.StatusOK, "on_this_day.html", data)
}

func (s *Server) handleContributions(w http.ResponseWriter, r *http.Request) {
	data := pageData{
		Title: s.translate("contributions.heading"),
		Path:  "contributions",
	}
	data = s.withSystemSEO(data, s.translate("meta.contributions_desc"), false)
	s.render(w, r, http.StatusOK, "contributions.html", data)
}

func (s *Server) handleRandom(w http.ResponseWriter, r *http.Request) {
	rec := s.wiki.RandomPage()
	if rec == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/"+rec.Path, http.StatusFound)
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	view := searchView{Query: q}
	if q != "" {
		view.Searched = true
		view.Results = s.wiki.Search(q, 50)
	}
	data := pageData{
		Title: s.translate("search.heading"),
		Data:  view,
	}
	data = s.withSystemSEO(data, s.translate("meta.search_desc", s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "search.html", data)
}

func (s *Server) handleAuthor(w http.ResponseWriter, r *http.Request, authorID string) {
	s.renderAuthorProfile(w, r, authorID, http.StatusOK, "", "")
}

func (s *Server) renderAuthorProfile(w http.ResponseWriter, r *http.Request, authorID string, status int, changeError, changeInput string) {
	s.renderAuthorProfileWithMCP(w, r, authorID, status, changeError, changeInput, nil)
}

func (s *Server) renderAuthorProfileWithMCP(w http.ResponseWriter, r *http.Request, authorID string, status int, changeError, changeInput string, mcpState *authorMCPState) {
	if err := fsutil.ValidateAuthorID(authorID); err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		return
	}
	profile, err := s.auth.GetAuthor(authorID)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotFound):
			s.renderError(w, r, http.StatusNotFound, s.translate("errors.author_not_found_heading"), s.translate("errors.author_not_found_message"))
		case errors.Is(err, auth.ErrInvalidAuthorID):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		default:
			s.logger.Error("web: load author failed", "author_id", authorID, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	pages := make([]pageListItem, 0)
	for _, rec := range s.wiki.AllPages() {
		if rec.CreatedBy == authorID || rec.UpdatedBy == authorID {
			pages = append(pages, pageListItem{
				Path:       rec.Path,
				Title:      rec.Title,
				Excerpt:    rec.Excerpt,
				UpdatedAt:  rec.UpdatedAt,
				AuthorID:   rec.UpdatedBy,
				AuthorName: s.authorName(rec.UpdatedBy),
			})
		}
	}
	sort.Slice(pages, func(i, j int) bool {
		if !pages[i].UpdatedAt.Equal(pages[j].UpdatedAt) {
			return pages[i].UpdatedAt.After(pages[j].UpdatedAt)
		}
		return pages[i].Path < pages[j].Path
	})
	if len(pages) > 50 {
		pages = pages[:50]
	}
	current := s.currentAuthor(r)
	isSelf := current != nil && current.AuthorID == authorID
	visibleName := auth.VisibleDisplayName(profile, s.now())
	view := authorProfileView{
		Profile:     profile,
		DisplayName: visibleName,
		Stats:       s.wiki.AuthorStats(authorID),
		Pages:       pages,
		IsSelf:      isSelf,
		NameChanged: isSelf && changeError == "" && r.URL.Query().Get("name_changed") == "1",
		ChangeError: changeError,
		ChangeInput: changeInput,
		MCPRevoked:  isSelf && r.URL.Query().Get("mcp_revoked") == "1",
	}
	csrf := ""
	if sess := s.currentSession(r); sess != nil {
		csrf = sess.CSRFToken
	}
	if isSelf {
		tokens, err := s.auth.ListMCPTokens(authorID)
		if err != nil {
			s.logger.Error("web: list MCP tokens failed", "author_id", authorID, "error", err)
		} else {
			view.MCPTokens = tokensToView(tokens)
		}
		view.MCPSearchChecked = true
	}
	if mcpState != nil && isSelf {
		view.MCPError = mcpState.Error
		view.MCPName = mcpState.Name
		view.MCPSearchChecked = false
		view.MCPEditChecked = false
		for _, scope := range mcpState.Scopes {
			switch scope {
			case auth.ScopeSearch:
				view.MCPSearchChecked = true
			case auth.ScopeEdit:
				view.MCPEditChecked = true
			}
		}
		if mcpState.OneTime != "" {
			view.MCPOneTime = &mcpOneTimeView{
				Token:  mcpState.OneTime,
				Config: s.mcpConfigSnippet(mcpState.OneTime),
				Name:   mcpState.OneTimeN,
				Scopes: append([]string{}, mcpState.Scopes...),
			}
		}
	}
	data := pageData{
		Title: visibleName,
		CSRF:  csrf,
		Data:  view,
	}
	if isSelf {
		w.Header().Set("Cache-Control", "no-store")
	}
	data = s.withSystemSEO(data, s.translate("meta.author_desc", visibleName, s.cfg.SiteName), false)
	s.render(w, r, status, "author.html", data)
}

func (s *Server) handleGenerateMCPTokenForm(w http.ResponseWriter, r *http.Request, authorID string) {
	if err := fsutil.ValidateAuthorID(authorID); err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil || author.AuthorID != authorID {
		s.renderError(w, r, http.StatusForbidden, s.translate("errors.forbidden_heading"), s.translate("errors.mcp_own_tokens"))
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	name := r.PostForm.Get("mcp_token_name")
	if name == "" {
		name = r.PostForm.Get("name")
	}
	scopes := r.PostForm["scopes"]
	meta, plaintext, err := s.auth.CreateMCPToken(author.AuthorID, name, scopes)
	if err != nil {
		state := &authorMCPState{Name: name, Scopes: append([]string{}, scopes...)}
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, auth.ErrInvalidMCPScopes):
			state.Error = s.translate("errors.mcp_invalid_scopes")
		case errors.Is(err, auth.ErrInvalidMCPTokenName):
			state.Error = s.translate("errors.mcp_invalid_name")
		case errors.Is(err, auth.ErrInvalidAuthorID):
			status = http.StatusBadRequest
			state.Error = s.translate("errors.invalid_author_short")
		case errors.Is(err, auth.ErrNotFound):
			status = http.StatusNotFound
			state.Error = s.translate("errors.author_not_found_short")
		default:
			s.logger.Error("web: generate MCP token form failed", "author_id", authorID, "error", err)
			status = http.StatusInternalServerError
			state.Error = s.translate("errors.mcp_generate_failed")
		}
		s.renderAuthorProfileWithMCP(w, r, authorID, status, "", "", state)
		return
	}
	s.logger.Info("web: mcp token created", "author_id", author.AuthorID, "token_id", meta.ID)
	state := &authorMCPState{
		Name:     meta.Name,
		Scopes:   append([]string{}, meta.Scopes...),
		OneTime:  plaintext,
		OneTimeN: meta.Name,
	}
	s.renderAuthorProfileWithMCP(w, r, authorID, http.StatusOK, "", "", state)
}

func (s *Server) handleRevokeMCPTokenForm(w http.ResponseWriter, r *http.Request, authorID, tokenID string) {
	if err := fsutil.ValidateAuthorID(authorID); err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil || author.AuthorID != authorID {
		s.renderError(w, r, http.StatusForbidden, s.translate("errors.forbidden_heading"), s.translate("errors.mcp_own_tokens"))
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	if err := s.auth.RevokeMCPToken(author.AuthorID, tokenID); err != nil {
		switch {
		case errors.Is(err, auth.ErrMCPTokenNotFound), errors.Is(err, auth.ErrNotFound):
			s.renderError(w, r, http.StatusNotFound, s.translate("errors.token_not_found_heading"), s.translate("errors.token_not_found_message"))
		case errors.Is(err, auth.ErrInvalidAuthorID):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		default:
			s.logger.Error("web: revoke MCP token form failed", "author_id", authorID, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	s.logger.Info("web: mcp token revoked", "author_id", author.AuthorID, "token_id", tokenID)
	http.Redirect(w, r, "/author/"+url.PathEscape(authorID)+"?mcp_revoked=1", http.StatusSeeOther)
}

// handleChangeDisplayName accepts the own-profile display name form. The
// target author ID must match the authenticated session; request bodies never
// select the author. On success it redirects back to the profile; validation
// errors re-render the profile with 400 and the message.
func (s *Server) handleChangeDisplayName(w http.ResponseWriter, r *http.Request, authorID string) {
	if err := fsutil.ValidateAuthorID(authorID); err != nil {
		s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		return
	}
	author := s.currentAuthor(r)
	if author == nil || author.AuthorID != authorID {
		s.renderError(w, r, http.StatusForbidden, s.translate("errors.forbidden_heading"), s.translate("errors.change_display_name_own"))
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	rawName := r.PostForm.Get("display_name")
	if _, err := s.auth.ChangeDisplayName(author.AuthorID, rawName); err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidDisplayName):
			s.renderAuthorProfile(w, r, authorID, http.StatusBadRequest, s.translate("errors.invalid_display_name"), rawName)
		case errors.Is(err, auth.ErrDisplayNameUnchanged):
			s.renderAuthorProfile(w, r, authorID, http.StatusBadRequest,
				s.translate("errors.display_name_unchanged"), rawName)
		case errors.Is(err, auth.ErrNotFound):
			s.renderError(w, r, http.StatusNotFound, s.translate("errors.author_not_found_heading"), s.translate("errors.author_not_found_message"))
		case errors.Is(err, auth.ErrInvalidAuthorID):
			s.renderError(w, r, http.StatusBadRequest, s.translate("errors.invalid_author_heading"), s.translate("errors.invalid_author_message"))
		default:
			s.logger.Error("web: change display name failed", "author_id", authorID, "error", err)
			s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		}
		return
	}
	http.Redirect(w, r, "/author/"+url.PathEscape(authorID)+"?name_changed=1", http.StatusSeeOther)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request, mode string) {
	next := safeNext(r.URL.Query().Get("next"))
	if s.currentAuthor(r) != nil {
		http.Redirect(w, r, next, http.StatusFound)
		return
	}
	title := s.translate("auth.sign_in")
	if mode == "register" {
		title = s.translate("auth.create_author")
	}
	description := s.translate("meta.login_desc", s.cfg.SiteName)
	if mode == "register" {
		description = s.translate("meta.register_desc", s.cfg.SiteName)
	}
	data := pageData{
		Title: title,
		Data:  loginView{Mode: mode, Next: next},
	}
	data = s.withSystemSEO(data, description, true)
	s.render(w, r, http.StatusOK, "login.html", data)
}

func (s *Server) handleLogoutScreen(w http.ResponseWriter, r *http.Request) {
	data := pageData{
		Title: s.translate("logout.heading"),
		Data:  logoutView{SignedIn: s.currentAuthor(r) != nil},
	}
	data = s.withSystemSEO(data, s.translate("meta.logout_desc", s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "logout.html", data)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if sess := s.currentSession(r); sess != nil {
		if token, ok := auth.SessionCookie(r); ok {
			s.auth.DestroySession(token)
		}
	}
	s.auth.ClearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleNewPageForm(w http.ResponseWriter, r *http.Request) {
	if s.currentAuthor(r) == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/create"), http.StatusFound)
		return
	}
	data := pageData{
		Title: s.translate("create.heading"),
		Data: newPageView{
			Path:  strings.TrimSpace(r.URL.Query().Get("path")),
			Title: "",
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.create_desc", s.cfg.SiteName), true)
	s.render(w, r, http.StatusOK, "new.html", data)
}

func (s *Server) handleNewPage(w http.ResponseWriter, r *http.Request) {
	author := s.currentAuthor(r)
	if author == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/create"), http.StatusSeeOther)
		return
	}
	if !s.parseForm(w, r) {
		return
	}
	rawPath := strings.TrimSpace(r.PostForm.Get("path"))
	title := r.PostForm.Get("title")
	norm, err := fsutil.NormalizePagePath(rawPath)
	if err != nil {
		data := pageData{
			Title: s.translate("create.heading"),
			Data: newPageView{
				Path:  rawPath,
				Title: title,
				Error: s.translate("errors.new_invalid_path"),
			},
		}
		data = s.withSystemSEO(data, s.translate("meta.create_desc", s.cfg.SiteName), true)
		s.render(w, r, http.StatusBadRequest, "new.html", data)
		return
	}
	_, err = s.wiki.StartNewPage(norm, author.AuthorID, title)
	if err == nil {
		http.Redirect(w, r, "/"+norm+"/edit", http.StatusSeeOther)
		return
	}
	status := http.StatusBadRequest
	message := s.translate("errors.create_failed")
	var locked *wiki.LockedError
	switch {
	case errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked):
		status = http.StatusLocked
		message = s.translate("errors.create_locked")
	case errors.Is(err, wiki.ErrPageExists):
		status = http.StatusConflict
		message = s.translate("errors.create_exists")
	case errors.Is(err, wiki.ErrPathConflict):
		status = http.StatusConflict
		message = s.translate("errors.create_path_conflict")
	case errors.Is(err, wiki.ErrConflict):
		status = http.StatusConflict
		message = s.translate("errors.create_conflict")
	case errors.Is(err, wiki.ErrInvalidInput):
		status = http.StatusBadRequest
		message = s.translate("errors.create_invalid_title")
	case errors.Is(err, wiki.ErrInvalidPath):
		status = http.StatusBadRequest
		message = s.translate("errors.create_invalid_path")
	case errors.Is(err, wiki.ErrCorrupt):
		s.renderCorruptPage(w, r, err)
		return
	default:
		s.logger.Error("web: start new page failed", "path", norm, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
		return
	}
	data := pageData{
		Title: s.translate("create.heading"),
		Data: newPageView{
			Path:  rawPath,
			Title: title,
			Error: message,
		},
	}
	data = s.withSystemSEO(data, s.translate("meta.create_desc", s.cfg.SiteName), true)
	s.render(w, r, status, "new.html", data)
}

// formatDayMonth renders e.g. "3 February" with localized month names.
func (s *Server) formatDayMonth(t time.Time) string {
	month := s.translate(fmt.Sprintf("date.month.%d", int(t.Month())))
	return fmt.Sprintf("%d %s", t.Day(), month)
}

// handleManifest serves the PWA manifest with localized description/lang.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	data, err := readEmbedded("static/manifest.webmanifest")
	if err != nil {
		http.Error(w, s.translate("errors.api_not_found"), http.StatusNotFound)
		return
	}
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		s.logger.Error("web: invalid embedded manifest", "error", err)
		http.Error(w, s.translate("errors.api_internal_error"), http.StatusInternalServerError)
		return
	}
	manifest["description"] = s.translate("manifest.description")
	manifest["lang"] = s.lang
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		s.logger.Error("web: encode manifest failed", "error", err)
		http.Error(w, s.translate("errors.api_internal_error"), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(out, '\n'))
}
