package web

import (
	"strings"
	"testing"
)

func TestCSPFrameSrcAllowlist(t *testing.T) {
	env := newTestEnv(t)
	rec := env.get("/")
	if rec.Code != 200 {
		t.Fatalf("GET / = %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	wantDirective := "frame-src https://www.youtube-nocookie.com https://player.vimeo.com"
	var frameSrc string
	for _, part := range strings.Split(csp, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "frame-src") {
			if frameSrc != "" {
				t.Errorf("duplicate frame-src directive: %q", csp)
			}
			frameSrc = part
		}
	}
	if frameSrc != wantDirective {
		t.Errorf("frame-src = %q, want %q (full CSP: %q)", frameSrc, wantDirective, csp)
	}
	for _, token := range strings.Fields(strings.TrimPrefix(frameSrc, "frame-src")) {
		switch token {
		case "*", "https:", "http:", "data:", "'self'":
			t.Errorf("frame-src contains forbidden source %q: %q", token, frameSrc)
		}
	}
	if strings.Contains(frameSrc, "unsafe-inline") || strings.Contains(frameSrc, "unsafe-eval") {
		t.Errorf("frame-src must not contain unsafe keywords: %q", frameSrc)
	}
	if !strings.Contains(csp, "script-src 'self'") ||
		!strings.Contains(csp, "style-src 'self' 'unsafe-inline'") {
		t.Errorf("script/style CSP weakened: %q", csp)
	}
	if strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP must not contain unsafe-eval: %q", csp)
	}
	for _, directive := range strings.Split(csp, ";") {
		directive = strings.TrimSpace(directive)
		if strings.Contains(directive, "unsafe-inline") && !strings.HasPrefix(directive, "style-src ") {
			t.Errorf("CSP directive may not allow unsafe-inline: %q", directive)
		}
	}
}

func TestVideoEmbedPageRenderAndCSP(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	content := ":::video\nhttps://www.youtube-nocookie.com/embed/dQw4w9WgXcQ\n:::\n\n" +
		":::video\nhttps://player.vimeo.com/video/76979871\n:::\n\n" +
		":::video\n/assets/asset-video123456\n:::\n"
	env.publishPage("video-demo", "author-aaaaaa", "Video Demo", nil, content)

	rec := env.get("/video-demo")
	if rec.Code != 200 {
		t.Fatalf("GET /video-demo = %d body=%s", rec.Code, rec.Body.String())
	}
	assertSecurityHeaders(t, rec)
	assertNoInlineHandlers(t, rec.Body.Bytes())
	body := rec.Body.String()
	for _, want := range []string{
		`class="wiki-video wiki-video-embed"`,
		`data-provider="youtube"`,
		`src="https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"`,
		`title="YouTube video"`,
		`data-provider="vimeo"`,
		`src="https://player.vimeo.com/video/76979871"`,
		`title="Vimeo video"`,
		`loading="lazy"`,
		`referrerpolicy="strict-origin-when-cross-origin"`,
		`sandbox="allow-scripts allow-same-origin allow-presentation allow-popups"`,
		`allowfullscreen`,
		`<video controls preload="metadata" src="/assets/asset-video123456"></video>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page HTML missing %q", want)
		}
	}
	for _, bad := range []string{"allow-top-navigation", "srcdoc=", "javascript:"} {
		if strings.Contains(body, bad) {
			t.Errorf("page HTML contains forbidden %q", bad)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-src https://www.youtube-nocookie.com https://player.vimeo.com") {
		t.Errorf("CSP missing narrow frame-src: %q", csp)
	}

	// Reopening the editor sees the canonical :::video blocks and stable IDs.
	_, cookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/video-demo/edit", cookie)
	if rec.Code != 200 {
		t.Fatalf("GET /video-demo/edit = %d body=%s", rec.Code, rec.Body.String())
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	if cfg["content"] != content {
		t.Errorf("editor content = %q, want %q", cfg["content"], content)
	}
	ids, _ := cfg["blockIds"].([]any)
	if len(ids) != 3 {
		t.Fatalf("editor blockIds = %v, want 3 ids", cfg["blockIds"])
	}
}
