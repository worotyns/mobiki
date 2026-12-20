package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/i18n"
	"github.com/worotyns/mobiki/internal/mcp"
	"github.com/worotyns/mobiki/internal/wiki"
)

const (
	ceremonyCookieName = "mobiki_ceremony"
	ceremonyCookiePath = "/api/auth"
	ceremonyTTLSeconds = 300
	defaultMaxBody     = 2 << 20 // 2 MiB for JSON and form submissions
	assetBodySpare     = 1 << 20 // multipart overhead allowance
)

// Content-Security-Policy keeps scripts and styles self-hosted only. Alpine.js
// is the official CSP build, so no 'unsafe-eval' is required. Mermaid renders
// SVG with inline <style> elements and style attributes (it refuses to render
// otherwise), so style-src deliberately allows 'unsafe-inline' for styles
// only; script-src stays strictly 'self' without 'unsafe-inline'/'unsafe-eval'.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; media-src 'self'; frame-src https://www.youtube-nocookie.com https://player.vimeo.com; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

type ctxKey int

const (
	ctxSession ctxKey = iota
	ctxAuthor
)

// Options customizes the web server, primarily for tests.
type Options struct {
	Logger *slog.Logger
	Now    func() time.Time
	// RateLimiter overrides the auth API rate limiter.
	RateLimiter *auth.RateLimiter
	// WorkerLauncher starts processing of an asynchronous upload job. The
	// production binary injects a subprocess launcher (mobiki worker assets);
	// tests can inject an in-process or no-op launcher.
	WorkerLauncher func(jobID string) error
	// Bundle overrides the embedded UI translation catalogs (tests).
	Bundle *i18n.Bundle
}

// Option is a functional option for New.
type Option func(*Options)

// WithLogger sets the logger used for server-side errors.
func WithLogger(l *slog.Logger) Option {
	return func(o *Options) {
		if l != nil {
			o.Logger = l
		}
	}
}

// WithClock injects a clock used for template years and cookie expiry metadata.
func WithClock(now func() time.Time) Option {
	return func(o *Options) {
		if now != nil {
			o.Now = now
		}
	}
}

// WithAuthRateLimiter overrides the rate limiter used for /api/auth/ endpoints.
func WithAuthRateLimiter(rl *auth.RateLimiter) Option {
	return func(o *Options) {
		o.RateLimiter = rl
	}
}

// WithWorkerLauncher overrides how asynchronous upload jobs are started.
// Production uses a subprocess launcher so S3 uploads never block the server.
func WithWorkerLauncher(fn func(jobID string) error) Option {
	return func(o *Options) {
		o.WorkerLauncher = fn
	}
}

// WithI18nBundle overrides the UI translation bundle, primarily for tests.
func WithI18nBundle(b *i18n.Bundle) Option {
	return func(o *Options) {
		o.Bundle = b
	}
}

// Server serves the Mobiki web UI, auth API and content API.
type Server struct {
	cfg          config.Config
	wiki         *wiki.Service
	auth         *auth.Service
	assets       *assets.Store
	uploadJobs   *assets.JobManager
	workerLaunch func(jobID string) error
	mcpSvc       *mcp.Service
	logger       *slog.Logger
	now          func() time.Time
	authLimiter  *auth.RateLimiter
	bundle       *i18n.Bundle
	lang         string
	i18nJSON     template.JS
	templates    map[string]*template.Template
	handler      http.Handler
}

// New constructs the HTTP layer over already-initialized wiki, auth and asset
// services. The supplied config should already be validated (config.Load/Validate).
func New(cfg config.Config, wikiSvc *wiki.Service, authSvc *auth.Service, assetStore *assets.Store, opts ...Option) (*Server, error) {
	if wikiSvc == nil {
		return nil, errors.New("web: wiki service is required")
	}
	if authSvc == nil {
		return nil, errors.New("web: auth service is required")
	}
	if assetStore == nil {
		return nil, errors.New("web: asset store is required")
	}
	if strings.TrimSpace(cfg.SiteName) == "" {
		cfg.SiteName = config.DefaultSiteName
	}
	if cfg.MaxAssetBytes <= 0 {
		cfg.MaxAssetBytes = config.DefaultMaxAssetBytes
	}
	if cfg.MaxVideoBytes <= 0 {
		cfg.MaxVideoBytes = config.DefaultMaxVideoBytes
	}
	if cfg.UploadAsyncThresholdBytes <= 0 {
		cfg.UploadAsyncThresholdBytes = config.DefaultUploadAsyncThresholdBytes
	}
	if cfg.DataDir == "" {
		cfg.DataDir = config.DefaultDataDir
	}
	options := Options{}
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.RateLimiter == nil {
		options.RateLimiter = authSvc.RateLimiter()
	}
	cfg.Lang = cfg.EffectiveLang()
	bundle := options.Bundle
	var err error
	if bundle == nil {
		bundle, err = i18n.New()
		if err != nil {
			return nil, err
		}
	}
	templates, err := loadTemplatesFor(bundle, cfg.Lang)
	if err != nil {
		return nil, err
	}
	i18nJSON, err := encodeHTMLJSON(bundle.Dict(cfg.Lang, "js."))
	if err != nil {
		return nil, fmt.Errorf("web: encode i18n labels: %w", err)
	}
	mcpSvc, err := mcp.New(wikiSvc, authSvc, cfg.BaseURL, mcp.WithClock(options.Now), mcp.WithLogger(options.Logger))
	if err != nil {
		return nil, err
	}
	jobManager, err := assets.NewJobManager(cfg.DataDir, assetStore)
	if err != nil {
		return nil, fmt.Errorf("web: initialize upload jobs: %w", err)
	}
	workerLaunch := options.WorkerLauncher
	if workerLaunch == nil {
		workerLaunch = func(jobID string) error {
			go func() {
				if err := jobManager.ProcessJob(context.Background(), jobID); err != nil {
					options.Logger.Error("web: in-process upload worker failed", "job_id", jobID, "error", err)
				}
			}()
			return nil
		}
	}
	s := &Server{
		cfg:          cfg,
		wiki:         wikiSvc,
		auth:         authSvc,
		assets:       assetStore,
		uploadJobs:   jobManager,
		workerLaunch: workerLaunch,
		mcpSvc:       mcpSvc,
		logger:       options.Logger,
		now:          options.Now,
		authLimiter:  options.RateLimiter,
		bundle:       bundle,
		lang:         cfg.Lang,
		i18nJSON:     i18nJSON,
		templates:    templates,
	}
	router := http.HandlerFunc(s.route)
	handler := s.securityHeaders(s.withRecover(s.withBodyLimit(s.withSession(s.withRateLimit(s.withCSRF(router))))))
	s.handler = handler
	return s, nil
}

// Handler returns the fully wrapped HTTP handler.
func (s *Server) Handler() http.Handler { return s.handler }

// translate resolves a UI message key in the configured server language.
func (s *Server) translate(key string, args ...any) string {
	return s.bundle.T(s.lang, key, args...)
}

// plural returns a localized count label using the configured language.
func (s *Server) plural(base string, n int) string {
	return s.bundle.Plural(s.lang, base, n)
}

// UploadJobs returns the durable upload job manager used by this server.
func (s *Server) UploadJobs() *assets.JobManager { return s.uploadJobs }

// ServeHTTP serves requests through the configured middleware chain.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if s.cfg.IsHTTPS() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("web: handler panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeJSONError(w, http.StatusInternalServerError, s.translate("errors.api_internal_error"), "internal_error")
					return
				}
				if r.URL.Path == "/mcp" {
					writeJSON(w, http.StatusInternalServerError, map[string]any{
						"jsonrpc": "2.0",
						"id":      nil,
						"error":   map[string]any{"code": -32603, "message": "Internal error"},
					})
					return
				}
				s.renderError(w, r, http.StatusInternalServerError, s.translate("errors.server_error_heading"), s.translate("errors.server_error_message"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			limit := int64(defaultMaxBody)
			if r.URL.Path == "/api/assets" {
				maxBytes := s.cfg.MaxAssetBytes
				if s.cfg.MaxVideoBytes > maxBytes {
					maxBytes = s.cfg.MaxVideoBytes
				}
				limit = maxBytes + assetBodySpare
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sess *auth.Session
		var author *auth.Author
		if token, ok := auth.SessionCookie(r); ok {
			if validated, ok := s.auth.ValidateSession(token); ok {
				sess = validated
				a, err := s.auth.GetAuthor(validated.AuthorID)
				if err == nil {
					author = a
				} else {
					if !errors.Is(err, auth.ErrNotFound) {
						s.logger.Error("web: failed to load session author", "author_id", validated.AuthorID, "error", err)
					}
					s.auth.DestroySession(token)
					sess = nil
				}
			}
		}
		ctx := r.Context()
		if sess != nil {
			ctx = context.WithValue(ctx, ctxSession, sess)
		}
		if author != nil {
			ctx = context.WithValue(ctx, ctxAuthor, author)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.authLimiter != nil && strings.HasPrefix(r.URL.Path, "/api/auth/") {
			// ClientIP intentionally ignores X-Forwarded-For / Forwarded so a
			// client cannot evade the limiter by spoofing headers.
			ip := auth.ClientIP(r)
			if ip == "" {
				ip = "unknown"
			}
			allowed, retry := s.authLimiter.AllowWithRetry(ip)
			if !allowed {
				s.logger.Warn("web: auth rate limit exceeded", "path", r.URL.Path)
				secs := int((retry + time.Second - 1) / time.Second)
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				writeJSONError(w, http.StatusTooManyRequests, s.translate("errors.api_rate_limited"), "rate_limited")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// VerifyCSRF may call ParseMultipartForm for the csrf_token form-field
		// fallback, which spills larger parts to temporary files. Clean them up
		// after the handler finishes whether verification succeeds or fails.
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		// /mcp is a token-authenticated JSON-RPC API (Bearer header, no
		// cookies) and /healthz is public; neither uses CSRF tokens.
		if r.Method == http.MethodPost && r.URL.Path != "/healthz" && r.URL.Path != "/mcp" {
			sess := s.currentSession(r)
			// /api/assets allows a large streaming body. Anonymous requests
			// cannot use the multipart form-field CSRF fallback, so reject them
			// before the body is parsed (prevents unauthenticated memory/disk
			// exhaustion via ParseMultipartForm/ParseForm on a huge body).
			if r.URL.Path == "/api/assets" && sess == nil && r.Header.Get("X-CSRF-Token") == "" {
				writeJSONError(w, http.StatusForbidden, s.translate("errors.api_csrf_invalid"), "invalid_csrf")
				return
			}
			if !s.auth.VerifyCSRF(r, sess) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					writeJSONError(w, http.StatusForbidden, s.translate("errors.api_csrf_invalid"), "invalid_csrf")
					return
				}
				s.renderError(w, r, http.StatusForbidden, s.translate("errors.csrf_heading"), s.translate("errors.csrf_message"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sessionFromContext(r *http.Request) *auth.Session {
	if r == nil {
		return nil
	}
	sess, _ := r.Context().Value(ctxSession).(*auth.Session)
	return sess
}

func (s *Server) currentSession(r *http.Request) *auth.Session {
	return sessionFromContext(r)
}

func (s *Server) currentAuthor(r *http.Request) *auth.Author {
	if r == nil {
		return nil
	}
	author, _ := r.Context().Value(ctxAuthor).(*auth.Author)
	return author
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type jsonErrorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeJSONError(w http.ResponseWriter, status int, message, code string) {
	writeJSON(w, status, jsonErrorBody{Error: message, Code: code})
}

func (s *Server) allow(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	for _, m := range methods {
		if r.Method == m {
			return true
		}
	}
	// HEAD is implicitly supported wherever GET is supported.
	if r.Method == http.MethodHead {
		for _, m := range methods {
			if m == http.MethodGet {
				return true
			}
		}
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSONError(w, http.StatusMethodNotAllowed, s.translate("errors.method_not_allowed"), "method_not_allowed")
		return false
	}
	s.renderError(w, r, http.StatusMethodNotAllowed, s.translate("errors.method_not_allowed"), s.translate("errors.method_not_allowed_message"))
	return false
}

func (s *Server) describeWikiError(err error) (int, string, string, bool) {
	// Returns status, code, safe message, logIt.
	var locked *wiki.LockedError
	switch {
	case errors.As(err, &locked) || errors.Is(err, wiki.ErrLocked):
		return http.StatusLocked, "locked", s.translate("errors.api_locked"), false
	case errors.Is(err, wiki.ErrLockExpired):
		return http.StatusGone, "lock_expired", s.translate("errors.api_lock_expired"), false
	case errors.Is(err, wiki.ErrInvalidToken):
		return http.StatusForbidden, "invalid_token", s.translate("errors.api_invalid_token"), false
	case errors.Is(err, wiki.ErrForbidden):
		return http.StatusForbidden, "forbidden", s.translate("errors.api_forbidden"), false
	case errors.Is(err, wiki.ErrDraftConflict):
		return http.StatusConflict, "draft_conflict", s.translate("errors.api_draft_conflict"), false
	case errors.Is(err, wiki.ErrRevisionConflict):
		return http.StatusConflict, "revision_conflict", s.translate("errors.api_revision_conflict"), false
	case errors.Is(err, wiki.ErrDraftMismatch):
		return http.StatusConflict, "draft_mismatch", s.translate("errors.api_draft_mismatch"), false
	case errors.Is(err, wiki.ErrPageExists):
		return http.StatusConflict, "page_exists", s.translate("errors.api_page_exists"), false
	case errors.Is(err, wiki.ErrPathConflict):
		return http.StatusConflict, "path_conflict", s.translate("errors.api_path_conflict"), false
	case errors.Is(err, wiki.ErrConflict):
		return http.StatusConflict, "conflict", s.translate("errors.api_conflict"), false
	case errors.Is(err, wiki.ErrRevisionNotFound):
		return http.StatusNotFound, "revision_not_found", s.translate("errors.api_revision_not_found"), false
	case errors.Is(err, wiki.ErrNotFound):
		return http.StatusNotFound, "not_found", s.translate("errors.api_not_found"), false
	case errors.Is(err, wiki.ErrInvalidDocument):
		return http.StatusUnprocessableEntity, "invalid_document", s.translate("errors.api_invalid_document"), false
	case errors.Is(err, wiki.ErrInvalidPath):
		return http.StatusBadRequest, "invalid_path", s.translate("errors.api_invalid_path"), false
	case errors.Is(err, wiki.ErrInvalidInput):
		return http.StatusBadRequest, "invalid_input", s.translate("errors.api_invalid_input"), false
	case errors.Is(err, wiki.ErrCorrupt):
		return http.StatusInternalServerError, "internal_error", s.translate("errors.api_internal_error"), true
	default:
		return http.StatusInternalServerError, "internal_error", s.translate("errors.api_internal_error"), true
	}
}

func (s *Server) writeWikiError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, msg, logIt := s.describeWikiError(err)
	if logIt {
		s.logger.Error("web: wiki operation failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}
	writeJSONError(w, status, msg, code)
}

func (s *Server) authorName(id string) string {
	if strings.TrimSpace(id) == "" {
		return s.translate("common.unknown")
	}
	author, err := s.auth.GetAuthor(id)
	if err == nil && author != nil {
		return auth.VisibleDisplayName(author, s.now())
	}
	return id
}

func (s *Server) setCeremonyCookie(w http.ResponseWriter, ceremonyID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     ceremonyCookieName,
		Value:    ceremonyID,
		Path:     ceremonyCookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.auth.CookieSecure(),
		MaxAge:   ceremonyTTLSeconds,
		Expires:  s.now().Add(ceremonyTTLSeconds * time.Second),
	})
}

func (s *Server) clearCeremonyCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     ceremonyCookieName,
		Value:    "",
		Path:     ceremonyCookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.auth.CookieSecure(),
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

func (s *Server) ceremonyIDFromRequest(r *http.Request) string {
	c, err := r.Cookie(ceremonyCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func safeNext(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/"
	}
	if strings.HasPrefix(raw, "//") || !strings.HasPrefix(raw, "/") {
		return "/"
	}
	if strings.ContainsAny(raw, "\\\r\n\t\x00 ") {
		return "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	// Decode percent-encoding once as well: encoded slashes, backslashes or
	// controls must not turn a local path into a protocol-relative target in
	// browsers or intermediate proxies.
	decoded, err := url.PathUnescape(raw)
	if err != nil || strings.HasPrefix(decoded, "//") || strings.ContainsAny(decoded, "\\\r\n\t\x00") {
		return "/"
	}
	du, err := url.Parse(decoded)
	if err != nil || du.Scheme != "" || du.Host != "" || !strings.HasPrefix(du.Path, "/") || strings.HasPrefix(du.Path, "//") {
		return "/"
	}
	return raw
}

func encodeHTMLJSON(v any) (template.JS, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return template.JS(buf.String()), nil
}
