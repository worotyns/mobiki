package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/index"
	"github.com/worotyns/mobiki/internal/seo"
)

//go:embed templates static
var embeddedFS embed.FS

type pageData struct {
	SiteName    string
	Favicon     string
	FaviconType string
	CSRF        string
	Author      *auth.Author
	Title       string
	Path        string
	// SEO metadata resolved by internal/seo. MetaTitle/MetaDescription are
	// always populated before rendering; MetaKeywords and CanonicalURL are
	// rendered only when non-empty. #26 (Open Graph) should derive og:title,
	// og:description and og:url from MetaTitle, MetaDescription and
	// CanonicalURL rather than re-extracting page content.
	MetaTitle       string
	MetaDescription string
	MetaKeywords    string
	CanonicalURL    string
	NoIndex         bool
	Year            int
	Data            any
}

func (s *Server) seoSettings() seo.Settings {
	return seo.Settings{
		Mode:        s.cfg.SEO.Mode,
		Title:       s.cfg.SEO.Title,
		Description: s.cfg.SEO.Description,
		Keywords:    s.cfg.SEO.Keywords,
	}
}

func applySEOMeta(data *pageData, meta seo.Meta) {
	data.MetaTitle = meta.Title
	data.MetaDescription = meta.Description
	data.MetaKeywords = strings.Join(meta.Keywords, ", ")
	data.CanonicalURL = meta.CanonicalURL
	data.NoIndex = meta.NoIndex
}

func (s *Server) withContentSEO(data pageData, path, title string, tags []string, content string) pageData {
	meta := seo.ContentMeta(s.seoSettings(), s.cfg.SiteName, s.cfg.BaseURL, path, title, tags, content)
	applySEOMeta(&data, meta)
	return data
}

func (s *Server) withLandingSEO(data pageData, recent []*index.PageRecord) pageData {
	titles := make([]string, 0, len(recent))
	tags := make([]string, 0, len(recent))
	for _, rec := range recent {
		if rec == nil {
			continue
		}
		if rec.Title != "" {
			titles = append(titles, rec.Title)
		}
		tags = append(tags, rec.Tags...)
	}
	meta := seo.LandingMeta(s.seoSettings(), s.cfg.SiteName, s.cfg.BaseURL, titles, tags)
	applySEOMeta(&data, meta)
	return data
}

func (s *Server) withSystemSEO(data pageData, description string, noIndex bool) pageData {
	meta := seo.SystemMeta(s.seoSettings(), s.cfg.SiteName, data.Title, description, noIndex)
	applySEOMeta(&data, meta)
	return data
}

func templateFuncs() template.FuncMap {
	return template.FuncMap{
		"formatDate": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.UTC().Format("2006-01-02 15:04 UTC")
		},
		"isoDate": func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.UTC().Format(time.RFC3339)
		},
		"authorURL": func(id string) string {
			return "/author/" + url.PathEscape(id)
		},
		"pageURL": func(path string) string {
			return "/" + strings.TrimPrefix(path, "/")
		},
		"joinTags": func(tags []string) string {
			return strings.Join(tags, ", ")
		},
		"initial": func(name string) string {
			name = strings.TrimSpace(name)
			if name == "" {
				return "?"
			}
			r, _ := utf8.DecodeRuneInString(name)
			return string(unicode.ToUpper(r))
		},
	}
}

func loadTemplates() (map[string]*template.Template, error) {
	layout, err := template.New("base").Funcs(templateFuncs()).ParseFS(embeddedFS, "templates/layout.html")
	if err != nil {
		return nil, fmt.Errorf("parse layout template: %w", err)
	}
	entries, err := fs.ReadDir(embeddedFS, "templates")
	if err != nil {
		return nil, fmt.Errorf("read templates: %w", err)
	}
	out := make(map[string]*template.Template)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == "layout.html" || !strings.HasSuffix(name, ".html") {
			continue
		}
		clone, err := layout.Clone()
		if err != nil {
			return nil, fmt.Errorf("clone layout for %s: %w", name, err)
		}
		if _, err := clone.ParseFS(embeddedFS, "templates/"+name); err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		out[name] = clone
	}
	return out, nil
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, name string, data pageData) {
	if data.SiteName == "" {
		data.SiteName = s.cfg.SiteName
	}
	if data.Year == 0 {
		data.Year = s.now().Year()
	}
	if data.Author == nil {
		data.Author = s.currentAuthor(r)
	}
	if data.CSRF == "" {
		data.CSRF = s.auth.EnsureCSRF(w, r, s.currentSession(r))
	}
	if data.Favicon == "" {
		spec := s.favicon()
		data.Favicon = spec.Href
		data.FaviconType = spec.Type
	}
	if data.MetaTitle == "" {
		if data.Title != "" {
			data.MetaTitle = data.Title + " · " + data.SiteName
		} else {
			data.MetaTitle = data.SiteName
		}
	}
	if data.MetaDescription == "" {
		data.MetaDescription = seo.Tagline
	}
	tmpl := s.templates[name]
	if tmpl == nil {
		s.logger.Error("web: missing template", "template", name)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		s.logger.Error("web: template execution failed", "template", name, "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

type errorView struct {
	Heading   string
	Message   string
	BackURL   string
	LinkLabel string
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, heading, message string) {
	s.renderErrorWithLink(w, r, status, heading, message, "/", "Back to home")
}

func (s *Server) renderErrorWithLink(w http.ResponseWriter, r *http.Request, status int, heading, message, backURL, linkLabel string) {
	data := pageData{
		Title: heading,
		Data: errorView{
			Heading:   heading,
			Message:   message,
			BackURL:   backURL,
			LinkLabel: linkLabel,
		},
	}
	data = s.withSystemSEO(data, message, true)
	s.render(w, r, status, "error.html", data)
}

func (s *Server) renderCorruptPage(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("web: corrupt page data", "path", r.URL.Path, "error", err)
	s.renderErrorWithLink(w, r, http.StatusInternalServerError,
		"Page data error",
		"This page's data could not be loaded.",
		"/", "Back to home")
}

func readEmbedded(name string) ([]byte, error) {
	return fs.ReadFile(embeddedFS, name)
}
