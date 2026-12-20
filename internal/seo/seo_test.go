package seo

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainTextExtractsCleanMarkdownText(t *testing.T) {
	src := `# Heading One

Paragraph with **bold**, *italic*, a [link label](https://example.com/x) and [[wiki-target]].
<script>alert(1)</script><img src=x onerror=alert(2)>

- bullet one
- bullet **two**

1. first
2. second

> quoted line

` + "```go" + `
fmt.Println("kod")
` + "```" + `

![Alt text](/assets/asset-abcdef123456)
`
	got := PlainText(src)
	for _, want := range []string{
		"Heading One", "Paragraph with bold, italic, a link label and wiki-target.",
		"bullet one", "bullet two", "first", "second", "quoted line",
		`fmt.Println("kod")`, "Alt text",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("PlainText missing %q in %q", want, got)
		}
	}
	for _, bad := range []string{"<", ">", "script", "alert", "**", "##", "[[", "](", "```"} {
		if strings.Contains(got, bad) {
			t.Errorf("PlainText leaked %q in %q", bad, got)
		}
	}
}

func TestPlainTextUnicodeAndMalformedFallback(t *testing.T) {
	got := PlainText("Zażółć gęślą jaźń — 日本語 **テスト**")
	for _, want := range []string{"Zażółć gęślą jaźń", "日本語", "テスト"} {
		if !strings.Contains(got, want) {
			t.Errorf("PlainText unicode missing %q in %q", want, got)
		}
	}
	// Malformed Markdown (unterminated fence) still yields safe text.
	got = PlainText("# Heading\n\nParagraph with [link](https://example.com) and <b>tag</b>\n```go\nfunc main() {}")
	if !strings.Contains(got, "Heading") || !strings.Contains(got, "Paragraph with link and tag") || !strings.Contains(got, "func main()") {
		t.Errorf("fallback PlainText = %q", got)
	}
	if strings.Contains(got, "<") || strings.Contains(got, "```") {
		t.Errorf("fallback PlainText leaked markup: %q", got)
	}
}

func TestDescriptionWordBoundaryUnicodeAndFallback(t *testing.T) {
	got := Description("alpha beta gamma delta epsilon zeta eta theta", "", 20)
	if got != "alpha beta gamma…" {
		t.Errorf("Description = %q, want %q", got, "alpha beta gamma…")
	}
	got = Description(strings.Repeat("zażółć ", 50), "", 30)
	if utf8.RuneCountInString(got) > 30 || !strings.HasSuffix(got, "…") {
		t.Errorf("Description unicode = %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	if !utf8.ValidString(got) {
		t.Errorf("Description returned invalid UTF-8: %q", got)
	}
	if strings.Contains(got, "zażół") && strings.Contains(got, "zażółć…") {
		t.Logf("unexpected partial word: %q", got)
	}
	// Single long word is hard-cut within the rune budget.
	got = Description("supercalifragilisticexpialidocious", "", 10)
	if utf8.RuneCountInString(got) != 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("hard cut = %q (%d runes)", got, utf8.RuneCountInString(got))
	}
	// Whitespace normalization and fallback.
	got = Description("  \n\t  ", "  Fallback   <b>text</b>  ", 100)
	if got != "Fallback text" {
		t.Errorf("fallback Description = %q", got)
	}
	if Description("", "", 100) != "" {
		t.Errorf("empty Description should be empty")
	}
}

func TestKeywordsTagsTitleContentStopwordsDedupe(t *testing.T) {
	got := Keywords(
		"The Guide to Polish Wiki",
		[]string{"Getting-Started", "getting-started", "Self Hosted"},
		"To jest **prosty** przewodnik po wiki. The wiki is self-hosted and easy.",
		nil,
		10,
	)
	if len(got) == 0 {
		t.Fatal("expected keywords")
	}
	joined := " " + strings.Join(got, " ") + " "
	for _, want := range []string{"getting-started", "self hosted", "guide", "polish", "wiki", "prosty", "przewodnik"} {
		if !strings.Contains(joined, " "+want+" ") {
			t.Errorf("keywords missing %q: %v", want, got)
		}
	}
	for _, bad := range []string{"the", "to", "and", "is", "po", "jest", "self-hosted"} {
		if strings.Contains(joined, " "+bad+" ") {
			t.Errorf("keywords should not contain %q: %v", bad, got)
		}
	}
	seen := map[string]bool{}
	for _, kw := range got {
		if kw != strings.ToLower(kw) {
			t.Errorf("keyword not lowercase: %q", kw)
		}
		if seen[kw] {
			t.Errorf("duplicate keyword %q", kw)
		}
		seen[kw] = true
	}
	if strings.Contains(strings.ToLower(strings.Join(got, " ")), "getting-started getting-started") {
		t.Errorf("duplicate tag not removed: %v", got)
	}
}

func TestKeywordsPolishStopwordsAndLimit(t *testing.T) {
	got := Keywords("Jak to działa w praktyce", []string{"Start"}, "To jest bardzo prosty poradnik dla każdego.", nil, 5)
	if len(got) != 5 {
		t.Fatalf("limit not applied: %v", got)
	}
	for _, bad := range []string{"to", "w", "jest", "bardzo", "dla", "jak"} {
		for _, kw := range got {
			if kw == bad {
				t.Errorf("stopword %q leaked into %v", bad, got)
			}
		}
	}
	// Deterministic order and fallback when no derived keywords exist.
	fallback := Keywords("", nil, "", []string{"Alpha", "beta", "ALPHA"}, 10)
	if len(fallback) != 2 || fallback[0] != "alpha" || fallback[1] != "beta" {
		t.Errorf("fallback keywords = %v", fallback)
	}
}

func TestContentMetaAuto(t *testing.T) {
	settings := Settings{Mode: ModeAuto}
	meta := ContentMeta(settings, "My Wiki", "https://example.com/wiki/", "docs/getting-started", "Getting Started",
		[]string{"Go"}, "# Intro\n\nHello **world** from the wiki.")
	if meta.Title != "Getting Started · My Wiki" {
		t.Errorf("Title = %q", meta.Title)
	}
	if meta.Description != "Intro Hello world from the wiki." {
		t.Errorf("Description = %q", meta.Description)
	}
	if got := strings.Join(meta.Keywords, ","); !strings.Contains(got, "go") || !strings.Contains(got, "getting") || !strings.Contains(got, "world") {
		t.Errorf("Keywords = %v", meta.Keywords)
	}
	if meta.CanonicalURL != "https://example.com/wiki/docs/getting-started" {
		t.Errorf("CanonicalURL = %q", meta.CanonicalURL)
	}
	if meta.NoIndex {
		t.Error("content meta must not be noindex")
	}

	// Empty page title falls back to the site name.
	meta = ContentMeta(settings, "My Wiki", "https://example.com", "docs/untitled", "", nil, "")
	if meta.Title != "My Wiki" {
		t.Errorf("empty title = %q", meta.Title)
	}
	if meta.Description != Tagline {
		t.Errorf("empty content description = %q, want tagline", meta.Description)
	}
	// seo.description is a fallback when content has no text.
	meta = ContentMeta(Settings{Mode: ModeAuto, Description: "Configured fallback"}, "My Wiki", "https://example.com", "p", "P", nil, "")
	if meta.Description != "Configured fallback" {
		t.Errorf("configured description fallback = %q", meta.Description)
	}
}

func TestContentMetaHomeAndManual(t *testing.T) {
	auto := Settings{Mode: ModeAuto}
	home := ContentMeta(auto, "My Wiki", "https://example.com/wiki", "home", "Welcome", []string{"start"}, "Welcome to the wiki")
	if home.Title != "My Wiki" {
		t.Errorf("home Title = %q", home.Title)
	}
	if home.CanonicalURL != "https://example.com/wiki/" {
		t.Errorf("home CanonicalURL = %q", home.CanonicalURL)
	}

	manual := Settings{Mode: ModeManual, Title: "Manual SEO Title", Description: "Manual description", Keywords: []string{"Alpha", "beta", "ALPHA"}}
	meta := ContentMeta(manual, "My Wiki", "https://example.com", "page", "Page Title", []string{"tag"}, "Body text with content.")
	if meta.Title != "Manual SEO Title" {
		t.Errorf("manual Title = %q", meta.Title)
	}
	if meta.Description != "Manual description" {
		t.Errorf("manual Description = %q", meta.Description)
	}
	if strings.Join(meta.Keywords, ",") != "alpha,beta" {
		t.Errorf("manual Keywords = %v", meta.Keywords)
	}
	// Manual mode with empty fields falls back to auto behavior.
	emptyManual := Settings{Mode: ModeManual}
	meta = ContentMeta(emptyManual, "My Wiki", "https://example.com", "page", "Page Title", []string{"tag"}, "Body text with content.")
	if meta.Title != "Page Title · My Wiki" {
		t.Errorf("manual empty title fallback = %q", meta.Title)
	}
	if meta.Description != "Body text with content." {
		t.Errorf("manual empty description fallback = %q", meta.Description)
	}
	if len(meta.Keywords) == 0 {
		t.Error("manual empty keywords fallback should derive keywords")
	}
}

func TestLandingAndSystemMeta(t *testing.T) {
	landing := LandingMeta(Settings{Mode: ModeAuto}, "My Wiki", "https://example.com", []string{"Welcome Home"}, []string{"start"})
	if landing.Title != "My Wiki" || landing.Description != Tagline {
		t.Errorf("landing meta = %+v", landing)
	}
	if landing.CanonicalURL != "https://example.com/" {
		t.Errorf("landing canonical = %q", landing.CanonicalURL)
	}
	if strings.Join(landing.Keywords, ",") == "" || !strings.Contains(strings.Join(landing.Keywords, ","), "start") {
		t.Errorf("landing keywords = %v", landing.Keywords)
	}

	manualLanding := LandingMeta(Settings{Mode: ModeManual, Title: "Configured", Description: "Desc", Keywords: []string{"K1"}}, "My Wiki", "https://example.com", nil, nil)
	if manualLanding.Title != "Configured" || manualLanding.Description != "Desc" || strings.Join(manualLanding.Keywords, ",") != "k1" {
		t.Errorf("manual landing = %+v", manualLanding)
	}

	sys := SystemMeta(Settings{Mode: ModeAuto}, "My Wiki", "Sign in", "Sign in with a passkey.", true)
	if sys.Title != "Sign in · My Wiki" || sys.Description != "Sign in with a passkey." || !sys.NoIndex {
		t.Errorf("system meta = %+v", sys)
	}
	if sys.CanonicalURL != "" {
		t.Errorf("system canonical should be empty: %q", sys.CanonicalURL)
	}
	manualSys := SystemMeta(Settings{Mode: ModeManual, Title: "Global", Description: "Global desc", Keywords: []string{"Site"}}, "My Wiki", "Search", "Search pages.", false)
	if manualSys.Title != "Global" || manualSys.Description != "Global desc" || strings.Join(manualSys.Keywords, ",") != "site" {
		t.Errorf("manual system meta = %+v", manualSys)
	}
}
