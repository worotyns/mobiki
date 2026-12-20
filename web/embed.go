package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/i18n"
	"github.com/worotyns/mobiki/internal/index"
	"github.com/worotyns/mobiki/internal/seo"
)

//go:embed templates static
var embeddedFS embed.FS

type pageData struct {
	SiteName    string
	Lang        string
	Favicon     string
	FaviconType string
	CSRF        string
	I18nJSON    template.JS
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
	// Open Graph / Twitter card metadata. Populated only for content pages and
	// the home/landing page; system screens leave these empty so the layout
	// omits the OG/Twitter tags entirely.
	OGTitle            string
	OGDescription      string
	OGType             string
	OGURL              string
	OGImage            string
	OGSiteName         string
	TwitterCard        string
	TwitterTitle       string
	TwitterDescription string
	TwitterImage       string
	Year               int
	Data               any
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
	if meta.Description == seo.Tagline {
		meta.Description = s.translate("home.tagline")
	}
	applySEOMeta(&data, meta)
	isHome := path == "" || path == "home"
	s.applyOGMeta(&data, path, isHome)
	return data
}

// applyOGMeta derives Open Graph and Twitter card fields from the already
// resolved SEO metadata (MetaTitle/MetaDescription/CanonicalURL). It must only
// be called for content and home/landing pages.
func (s *Server) applyOGMeta(data *pageData, path string, isHome bool) {
	ogURL := data.CanonicalURL
	if ogURL == "" {
		base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
		clean := strings.Trim(strings.TrimSpace(path), "/")
		if clean == "" || isHome {
			ogURL = base + "/"
		} else {
			ogURL = base + "/" + clean
		}
	}
	ogType := "article"
	if isHome {
		ogType = "website"
	}
	imageURL := s.ogImageURL(path, isHome)
	data.OGTitle = data.MetaTitle
	data.OGDescription = data.MetaDescription
	data.OGType = ogType
	data.OGURL = ogURL
	data.OGImage = imageURL
	data.OGSiteName = s.cfg.SiteName
	data.TwitterCard = "summary_large_image"
	data.TwitterTitle = data.OGTitle
	data.TwitterDescription = data.OGDescription
	data.TwitterImage = imageURL
}

// ogImageURL resolves the absolute og:image URL. Empty/"auto" selects the
// dynamic /og/{page-path}.svg endpoint (/og/home.svg for home/landing). A
// configured local path is made absolute with base_url; an external http(s)
// URL is used verbatim. Invalid values fall back to the dynamic endpoint.
func (s *Server) ogImageURL(path string, isHome bool) string {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.BaseURL), "/")
	override := strings.TrimSpace(s.cfg.OGImage)
	if override != "" && !strings.EqualFold(override, config.OGImageAuto) && config.ValidateOGImage(override) == nil {
		lower := strings.ToLower(override)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return override
		}
		return base + override
	}
	clean := strings.Trim(strings.TrimSpace(path), "/")
	if isHome || clean == "" || clean == "home" {
		return base + "/og/home.svg"
	}
	return base + "/og/" + clean + ".svg"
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
	if meta.Description == seo.Tagline {
		meta.Description = s.translate("home.tagline")
	}
	applySEOMeta(&data, meta)
	s.applyOGMeta(&data, "", true)
	return data
}

func (s *Server) withSystemSEO(data pageData, description string, noIndex bool) pageData {
	meta := seo.SystemMeta(s.seoSettings(), s.cfg.SiteName, data.Title, description, noIndex)
	applySEOMeta(&data, meta)
	return data
}

func templateFuncs() template.FuncMap {
	bundle, err := i18n.New()
	if err != nil {
		bundle = nil
	}
	return templateFuncsFor(bundle, i18n.DefaultLang)
}

func templateFuncsFor(bundle *i18n.Bundle, lang string) template.FuncMap {
	if bundle == nil {
		var err error
		bundle, err = i18n.New()
		if err != nil {
			bundle = nil
		}
	}
	if lang == "" {
		lang = i18n.DefaultLang
	}
	return template.FuncMap{
		"t": func(key string, args ...any) template.HTML {
			if len(args) == 0 {
				return template.HTML(bundle.T(lang, key))
			}
			escaped := make([]any, len(args))
			for i, arg := range args {
				escaped[i] = escapeMessageArg(arg)
			}
			return template.HTML(bundle.T(lang, key, escaped...))
		},
		"ta": func(key string, args ...any) string {
			return bundle.T(lang, key, args...)
		},
		"pagesCount": func(n int) string {
			return bundle.Plural(lang, "common.pages", n)
		},
		"resultsCount": func(n int) string {
			return bundle.Plural(lang, "common.results", n)
		},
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
		"assetURL": assetURL,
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
		"initials":    initials,
		"initialsFor": initialsFor,
	}
}

// escapeMessageArg keeps numeric values intact for %d/%v formatting while
// HTML-escaping textual interpolation arguments. The template output itself is
// trusted (catalog YAML), so the overall message can be rendered without
// double-escaping punctuation such as '+' or apostrophes.
func escapeMessageArg(arg any) any {
	switch v := arg.(type) {
	case int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return v
	case string:
		return html.EscapeString(v)
	default:
		return html.EscapeString(fmt.Sprint(v))
	}
}

// initials is an alias for initialsFor.
func initials(name string) string {
	return initialsFor(name)
}

// initialsFor returns up to two uppercase initials for the first two words of
// a display name. Unicode letters are supported and trailing "#N" uniqueness
// suffixes are ignored. Empty names fall back to "?".
func initialsFor(name string) string {
	fields := strings.Fields(name)
	var out []rune
	for _, field := range fields {
		if strings.HasPrefix(field, "#") {
			continue
		}
		r, _ := utf8.DecodeRuneInString(field)
		if r == utf8.RuneError || !unicode.IsLetter(r) {
			continue
		}
		out = append(out, unicode.ToUpper(r))
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

func loadTemplates() (map[string]*template.Template, error) {
	bundle, err := i18n.New()
	if err != nil {
		return nil, err
	}
	return loadTemplatesFor(bundle, i18n.DefaultLang)
}

func loadTemplatesFor(bundle *i18n.Bundle, lang string) (map[string]*template.Template, error) {
	layout, err := template.New("base").Funcs(templateFuncsFor(bundle, lang)).ParseFS(embeddedFS, "templates/layout.html", "templates/partials.html")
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
		if entry.IsDir() || name == "layout.html" || name == "partials.html" || !strings.HasSuffix(name, ".html") {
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
	if data.Lang == "" {
		data.Lang = s.lang
	}
	if len(data.I18nJSON) == 0 {
		data.I18nJSON = s.i18nJSON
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
		data.MetaDescription = s.translate("home.tagline")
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
	// Dynamic HTML can contain CSRF tokens, edit-lock tokens and draft
	// content; never let browsers or shared caches store it.
	w.Header().Set("Cache-Control", "no-store")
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
	s.renderErrorWithLink(w, r, status, heading, message, "/", s.translate("errors.back_to_home"))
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
		s.translate("errors.page_data_heading"),
		s.translate("errors.page_data_message"),
		"/", s.translate("errors.back_to_home"))
}

func readEmbedded(name string) ([]byte, error) {
	return fs.ReadFile(embeddedFS, name)
}

var assetVersionCache sync.Map // map[string]string

// assetURL appends a short content hash to an embedded static asset path.
// The hash changes automatically whenever the asset content changes, so HTML
// always references the exact build without manual version bumps. Query
// strings are ignored by the static handler and still resolve to the file.
func assetURL(path string) string {
	if !strings.HasPrefix(path, "/static/") {
		return path
	}
	if cached, ok := assetVersionCache.Load(path); ok {
		return path + "?v=" + cached.(string)
	}
	data, err := readEmbedded(strings.TrimPrefix(path, "/"))
	if err != nil {
		return path
	}
	sum := sha256.Sum256(data)
	version := hex.EncodeToString(sum[:6])
	assetVersionCache.Store(path, version)
	return path + "?v=" + version
}
