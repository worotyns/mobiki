package web

import (
	"net/http"
	"strings"
)

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "" {
		p = "/"
	}

	switch p {
	case "/":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleHome(w, r)
		return
	case "/healthz":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	case "/recent":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleRecent(w, r)
		return
	case "/on-this-day":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleOnThisDay(w, r)
		return
	case "/contributions":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleContributions(w, r)
		return
	case "/index":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleIndex(w, r)
		return
	case "/random":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleRandom(w, r)
		return
	case "/search":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleSearch(w, r)
		return
	case "/create":
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.handleNewPageForm(w, r)
		case http.MethodPost:
			s.handleNewPage(w, r)
		default:
			s.allow(w, r, http.MethodGet, http.MethodPost)
		}
		return
	case "/new":
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost {
			s.allow(w, r, http.MethodGet, http.MethodPost)
			return
		}
		target := "/create"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		status := http.StatusFound
		if r.Method == http.MethodPost {
			status = http.StatusTemporaryRedirect
		}
		http.Redirect(w, r, target, status)
		return
	case "/login":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleLogin(w, r, "login")
		return
	case "/register":
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleLogin(w, r, "register")
		return
	case "/logout":
		switch r.Method {
		case http.MethodGet:
			s.handleLogoutScreen(w, r)
		case http.MethodPost:
			s.handleLogout(w, r)
		default:
			s.allow(w, r, http.MethodGet, http.MethodPost)
		}
		return
	case "/manifest.webmanifest":
		s.serveEmbeddedFile(w, r, "static/manifest.webmanifest", "application/manifest+json; charset=utf-8", "public, max-age=3600")
		return
	case "/sw.js":
		s.serveEmbeddedFile(w, r, "static/sw.js", "text/javascript; charset=utf-8", "no-cache")
		return
	case "/favicon.ico":
		s.handleFavicon(w, r)
		return
	case "/mcp":
		s.mcpSvc.ServeHTTP(w, r)
		return
	}

	if p == "/og" || strings.HasPrefix(p, "/og/") {
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleOG(w, r)
		return
	}
	if strings.HasPrefix(p, "/static/") {
		s.handleStatic(w, r)
		return
	}
	if strings.HasPrefix(p, "/assets/") {
		s.handleAsset(w, r)
		return
	}
	if strings.HasPrefix(p, "/api/") {
		s.routeAPI(w, r)
		return
	}
	if strings.HasPrefix(p, "/author/") {
		rest := strings.TrimPrefix(p, "/author/")
		if strings.HasSuffix(rest, "/display-name") {
			authorID := strings.TrimSuffix(rest, "/display-name")
			if authorID != "" && !strings.Contains(authorID, "/") {
				if !s.allow(w, r, http.MethodPost) {
					return
				}
				s.handleChangeDisplayName(w, r, authorID)
				return
			}
		}
		if strings.HasSuffix(rest, "/mcp-tokens") {
			authorID := strings.TrimSuffix(rest, "/mcp-tokens")
			if authorID != "" && !strings.Contains(authorID, "/") {
				if !s.allow(w, r, http.MethodPost) {
					return
				}
				s.handleGenerateMCPTokenForm(w, r, authorID)
				return
			}
		}
		if strings.Contains(rest, "/mcp-tokens/") && strings.HasSuffix(rest, "/revoke") {
			prefixPart := strings.TrimSuffix(rest, "/revoke")
			parts := strings.Split(prefixPart, "/mcp-tokens/")
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" && !strings.Contains(parts[0], "/") && !strings.Contains(parts[1], "/") {
				if !s.allow(w, r, http.MethodPost) {
					return
				}
				s.handleRevokeMCPTokenForm(w, r, parts[0], parts[1])
				return
			}
		}
		if rest != "" && !strings.Contains(rest, "/") {
			if !s.allow(w, r, http.MethodGet) {
				return
			}
			s.handleAuthor(w, r, rest)
			return
		}
		// Multi-segment /author/... paths are not valid author profiles and are
		// not valid page paths either (author is reserved). The only supported
		// multi-segment route is POST /author/{id}/display-name above.
		s.renderError(w, r, http.StatusBadRequest, "Invalid page path", "The requested URL is not a valid page path.")
		return
	}

	s.routePage(w, r, p)
}

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/auth/register/begin":
		s.handleRegisterBegin(w, r)
	case "/api/auth/register/finish":
		s.handleRegisterFinish(w, r)
	case "/api/auth/login/begin":
		s.handleLoginBegin(w, r)
	case "/api/auth/login/finish":
		s.handleLoginFinish(w, r)
	case "/api/auth/passkeys/begin":
		s.handleAddPasskeyBegin(w, r)
	case "/api/auth/passkeys/finish":
		s.handleAddPasskeyFinish(w, r)
	case "/api/heartbeat":
		s.handleAPIHeartbeat(w, r)
	case "/api/draft":
		s.handleAPIDraft(w, r)
	case "/api/publish":
		s.handleAPIPublish(w, r)
	case "/api/assets":
		s.handleAPIUploadAsset(w, r)
	case "/api/reindex":
		s.handleAPIReindex(w, r)
	case "/api/mcp/tokens":
		switch r.Method {
		case http.MethodGet:
			s.handleAPIMCPTokensList(w, r)
		case http.MethodPost:
			s.handleAPIMCPTokenCreate(w, r)
		default:
			s.allow(w, r, http.MethodGet, http.MethodPost)
		}
	default:
		if strings.HasPrefix(r.URL.Path, "/api/assets/uploads/") {
			jobID := strings.TrimPrefix(r.URL.Path, "/api/assets/uploads/")
			if jobID != "" && !strings.Contains(jobID, "/") {
				s.handleAPIUploadStatus(w, r, jobID)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/mcp/tokens/") {
			rest := strings.TrimPrefix(r.URL.Path, "/api/mcp/tokens/")
			if strings.HasSuffix(rest, "/revoke") {
				tokenID := strings.TrimSuffix(rest, "/revoke")
				if tokenID != "" && !strings.Contains(tokenID, "/") {
					s.handleAPIMCPTokenRevoke(w, r, tokenID)
					return
				}
			}
		}
		writeJSONError(w, http.StatusNotFound, "Not found", "not_found")
	}
}

func (s *Server) routePage(w http.ResponseWriter, r *http.Request, p string) {
	// /{path}/diff/{from}/{to}
	if strings.Contains(p, "/diff/") {
		pagePath, rest, ok := splitActionPath(p, "/diff/")
		if ok && rest != "" {
			parts := strings.Split(rest, "/")
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				if !s.allow(w, r, http.MethodGet) {
					return
				}
				s.handleDiff(w, r, pagePath, parts[0], parts[1])
				return
			}
			if len(parts) > 2 {
				if !s.allow(w, r, http.MethodGet) {
					return
				}
				s.handleDiff(w, r, pagePath, "", "")
				return
			}
		}
	}
	// /{path}/revisions/{revision}
	if strings.Contains(p, "/revisions/") {
		pagePath, rawRev, ok := splitActionPath(p, "/revisions/")
		if ok && rawRev != "" && !strings.Contains(rawRev, "/") {
			if !s.allow(w, r, http.MethodGet) {
				return
			}
			s.handleRevision(w, r, pagePath, rawRev)
			return
		}
	}
	// /{path}/restore/{revision}
	if strings.Contains(p, "/restore/") {
		pagePath, rawRev, ok := splitActionPath(p, "/restore/")
		if ok && rawRev != "" && !strings.Contains(rawRev, "/") {
			if !s.allow(w, r, http.MethodPost) {
				return
			}
			s.handleRestore(w, r, pagePath, rawRev)
			return
		}
	}
	if strings.HasSuffix(p, "/edit") {
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleEdit(w, r, strings.TrimPrefix(strings.TrimSuffix(p, "/edit"), "/"))
		return
	}
	if strings.HasSuffix(p, "/history") {
		if !s.allow(w, r, http.MethodGet) {
			return
		}
		s.handleHistory(w, r, strings.TrimPrefix(strings.TrimSuffix(p, "/history"), "/"))
		return
	}
	if strings.HasSuffix(p, "/create") {
		if !s.allow(w, r, http.MethodPost) {
			return
		}
		s.handleCreate(w, r, strings.TrimPrefix(strings.TrimSuffix(p, "/create"), "/"))
		return
	}
	if !s.allow(w, r, http.MethodGet) {
		return
	}
	s.handlePage(w, r, strings.TrimPrefix(p, "/"))
}
