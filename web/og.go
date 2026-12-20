package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/og"
	"github.com/worotyns/mobiki/internal/seo"
	"github.com/worotyns/mobiki/internal/wiki"
)

const (
	ogContentType  = "image/svg+xml; charset=utf-8"
	ogCacheControl = "public, max-age=300"
)

// parseOGPath extracts the page path from /og/{page-path}.svg. A missing
// prefix, missing/empty path or non-.svg suffix is rejected.
func parseOGPath(urlPath string) (string, bool) {
	const prefix = "/og/"
	if !strings.HasPrefix(urlPath, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(urlPath, prefix)
	if rest == "" || !strings.HasSuffix(rest, ".svg") {
		return "", false
	}
	raw := strings.TrimSuffix(rest, ".svg")
	if raw == "" {
		return "", false
	}
	return raw, true
}

// handleOG serves deterministic SVG Open Graph cards. It only supports
// GET/HEAD (enforced by the router). /og/home.svg is the home/landing card;
// any other path must name an existing published page.
func (s *Server) handleOG(w http.ResponseWriter, r *http.Request) {
	raw, ok := parseOGPath(r.URL.Path)
	if !ok {
		writeOGError(w, r, http.StatusNotFound)
		return
	}
	norm, err := fsutil.NormalizePagePath(raw)
	if err != nil {
		writeOGError(w, r, http.StatusNotFound)
		return
	}

	var svg []byte
	if norm == "home" {
		_, err := s.wiki.GetPage("home")
		switch {
		case err == nil, errors.Is(err, wiki.ErrNotFound):
			// Either an explicit home page or the landing page: both are the
			// site home card (site name + tagline).
			svg = og.RenderHome(s.cfg.SiteName, seo.Tagline)
		case errors.Is(err, wiki.ErrCorrupt):
			s.logger.Error("web: corrupt home page for og image", "path", r.URL.Path, "error", err)
			writeOGError(w, r, http.StatusInternalServerError)
			return
		default:
			s.logger.Error("web: home page load failed for og image", "path", r.URL.Path, "error", err)
			writeOGError(w, r, http.StatusInternalServerError)
			return
		}
	} else {
		view, err := s.wiki.GetPage(norm)
		switch {
		case err == nil:
			title := ""
			var tags []string
			if view.Snapshot != nil {
				title = view.Snapshot.Meta.Title
				tags = view.Snapshot.Meta.Tags
			}
			pagePath := norm
			if view.Record != nil && view.Record.Path != "" {
				pagePath = view.Record.Path
			}
			svg = og.Render(title, s.cfg.SiteName, pagePath, tags)
		case errors.Is(err, wiki.ErrNotFound):
			writeOGError(w, r, http.StatusNotFound)
			return
		case errors.Is(err, wiki.ErrInvalidPath), errors.Is(err, wiki.ErrInvalidInput):
			writeOGError(w, r, http.StatusNotFound)
			return
		case errors.Is(err, wiki.ErrCorrupt):
			s.logger.Error("web: corrupt page for og image", "path", r.URL.Path, "error", err)
			writeOGError(w, r, http.StatusInternalServerError)
			return
		default:
			s.logger.Error("web: page load failed for og image", "path", r.URL.Path, "error", err)
			writeOGError(w, r, http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", ogContentType)
	w.Header().Set("Cache-Control", ogCacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(svg)
}

func writeOGError(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(http.StatusText(status) + "\n"))
}
