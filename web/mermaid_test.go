package web

import (
	"strings"
	"testing"
)

func TestMermaidPageRenderFallbackEscapeAndCSP(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	content := "```mermaid\ngraph TD\n  A[Start] --> B{Decide}\n  B -->|Yes| C[OK]\n```\n\n" +
		"```MERMAID\nsequenceDiagram\n  Alice->>Bob: Hello\n```\n\n" +
		"```mermaid\n" +
		"graph TD\n" +
		"  A[\"<script>window.__xss=1</script>\"] --> B[\"<img src=x onerror=alert(2)>\"]\n" +
		"  click A \"javascript:alert(3)\"\n" +
		"```\n\n" +
		"```go\nfmt.Println(\"hi\")\n```\n"
	env.publishPage("mermaid-demo", "author-aaaaaa", "Mermaid Demo", []string{"diagram"}, content)

	rec := env.get("/mermaid-demo")
	if rec.Code != 200 {
		t.Fatalf("GET /mermaid-demo = %d body=%s", rec.Code, rec.Body.String())
	}
	assertSecurityHeaders(t, rec)
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	body := rec.Body.String()

	for _, want := range []string{
		`class="mermaid-block" data-block-id="`,
		`<pre class="mermaid-source"><code class="language-mermaid">graph TD`,
		`A[Start] --&gt; B{Decide}`,
		`sequenceDiagram`,
		`<div class="mermaid-output" hidden></div>`,
		`<pre data-block-id="`,
		`<code class="language-go">fmt.Println(&#34;hi&#34;)</code></pre>`,
		`&lt;script&gt;window.__xss=1&lt;/script&gt;`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page HTML missing %q", want)
		}
	}
	if strings.Count(body, `class="mermaid-block"`) != 3 {
		t.Errorf("expected 3 mermaid containers, got %d", strings.Count(body, `class="mermaid-block"`))
	}
	if strings.Count(body, `class="mermaid-source"`) != 3 {
		t.Errorf("expected 3 fallback source blocks")
	}
	if strings.Count(body, `class="mermaid-output" hidden`) != 3 {
		t.Errorf("expected 3 hidden output containers")
	}
	for _, bad := range []string{
		"<script>window.__xss",
		"<img",
		`onerror="`,
		`href="javascript:`,
		"onclick=",
		`/static/js/mermaid.bundle.js"`,
	} {
		if strings.Contains(body, bad) {
			t.Errorf("page HTML contains forbidden %q", bad)
		}
	}
	if strings.Contains(body, "window.__xss=1</script>") {
		t.Errorf("raw user script tag leaked into page HTML")
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("CSP missing strict script-src: %q", csp)
	}
	if strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP must not allow unsafe-eval: %q", csp)
	}
	if !strings.Contains(csp, "style-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP missing narrow Mermaid style allowance: %q", csp)
	}
	if !strings.Contains(csp, "frame-src https://www.youtube-nocookie.com https://player.vimeo.com") {
		t.Errorf("CSP frame-src allowlist changed: %q", csp)
	}
	for _, directive := range strings.Split(csp, ";") {
		directive = strings.TrimSpace(directive)
		if strings.Contains(directive, "unsafe-inline") && !strings.HasPrefix(directive, "style-src ") {
			t.Errorf("CSP directive may not allow unsafe-inline: %q", directive)
		}
	}

	// Editor reopens the same canonical Mermaid Markdown and block IDs.
	_, cookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/mermaid-demo/edit", cookie)
	if rec.Code != 200 {
		t.Fatalf("GET /mermaid-demo/edit = %d body=%s", rec.Code, rec.Body.String())
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	if cfg["content"] != content {
		t.Errorf("editor content = %q, want %q", cfg["content"], content)
	}
	ids, _ := cfg["blockIds"].([]any)
	if len(ids) != 4 {
		t.Fatalf("editor blockIds = %v, want 4 ids", cfg["blockIds"])
	}
}

func TestMermaidBundleStaticServedAndNotPrecached(t *testing.T) {
	env := newTestEnv(t)

	rec := env.get("/static/js/mermaid.bundle.js")
	if rec.Code != 200 {
		t.Fatalf("GET mermaid bundle = %d", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("mermaid bundle Content-Type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") == "" {
		t.Error("mermaid bundle missing Cache-Control")
	}
	if rec.Body.Len() < 1000 {
		t.Errorf("mermaid bundle suspiciously small: %d bytes", rec.Body.Len())
	}
	if !strings.Contains(rec.Body.String(), "MobikiMermaid") {
		t.Error("mermaid bundle does not expose MobikiMermaid global")
	}

	rec = env.get("/sw.js")
	if rec.Code != 200 {
		t.Fatalf("GET /sw.js = %d", rec.Code)
	}
	sw := rec.Body.String()
	if strings.Contains(sw, "'/static/js/mermaid.bundle.js'") {
		t.Error("service worker must not precache mermaid.bundle.js")
	}
	if !strings.Contains(sw, "pathname.startsWith('/static/')") {
		t.Error("service worker must keep runtime /static/ cache")
	}
	if !strings.Contains(sw, "/static/js/app.js") {
		t.Error("service worker lost precache entries")
	}
}
