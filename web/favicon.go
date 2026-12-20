package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/worotyns/mobiki/internal/config"
)

const (
	defaultFaviconHref     = "/static/icons/icon-192.png"
	defaultFaviconType     = "image/png"
	defaultFaviconEmbedded = "static/icons/icon-192.png"

	defaultFaviconCacheControl    = "public, max-age=86400"
	configuredFaviconCacheControl = "public, max-age=3600"
)

type faviconSpec struct {
	Href string
	Type string
}

func defaultFaviconSpec() faviconSpec {
	return faviconSpec{Href: defaultFaviconHref, Type: defaultFaviconType}
}

// faviconHref returns the configured self-hosted favicon URL or the default
// icon when none is configured (or the configured value is not a safe local
// path). It does not check that the target actually exists; the Server
// resolves that and falls back to the default as well.
func faviconHref(cfg config.Config) string {
	if cfg.Favicon == "" || config.ValidateFavicon(cfg.Favicon) != nil {
		return defaultFaviconHref
	}
	return cfg.Favicon
}

func faviconTypeForStatic(ext string) (string, bool) {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".gif":
		return "image/gif", true
	case ".webp":
		return "image/webp", true
	case ".ico":
		return "image/x-icon", true
	case ".svg":
		return "image/svg+xml", true
	default:
		return "", false
	}
}

// favicon resolves the effective favicon for the current configuration. A
// missing/unsupported asset or a missing embedded static file falls back to
// the default icon so the layout and /favicon.ico never point at broken or
// non-image resources.
func (s *Server) favicon() faviconSpec {
	href := faviconHref(s.cfg)
	if href == defaultFaviconHref {
		return defaultFaviconSpec()
	}
	if strings.HasPrefix(href, "/assets/") {
		id := strings.TrimPrefix(href, "/assets/")
		meta, err := s.assets.LoadMeta(id)
		if err != nil || meta.Kind != "images" || !strings.HasPrefix(meta.ContentType, "image/") {
			return defaultFaviconSpec()
		}
		return faviconSpec{Href: href, Type: meta.ContentType}
	}
	if strings.HasPrefix(href, "/static/") {
		rel := strings.TrimPrefix(href, "/static/")
		embedded := "static/" + rel
		if !fs.ValidPath(embedded) {
			return defaultFaviconSpec()
		}
		fi, err := fs.Stat(embeddedFS, embedded)
		if err != nil || fi.IsDir() {
			return defaultFaviconSpec()
		}
		typ, ok := faviconTypeForStatic(path.Ext(rel))
		if !ok {
			return defaultFaviconSpec()
		}
		return faviconSpec{Href: href, Type: typ}
	}
	return defaultFaviconSpec()
}

func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	spec := s.favicon()
	if spec.Href == defaultFaviconHref || config.ValidateFavicon(spec.Href) != nil {
		s.serveEmbeddedFile(w, r, defaultFaviconEmbedded, defaultFaviconType, defaultFaviconCacheControl)
		return
	}
	// Only validated self-hosted paths (/assets/asset-<id>, /static/<image>)
	// ever reach this point, so the redirect cannot become an open redirect.
	w.Header().Set("Cache-Control", configuredFaviconCacheControl)
	w.Header().Set("Location", spec.Href)
	w.WriteHeader(http.StatusFound)
}
