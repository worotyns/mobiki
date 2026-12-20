package og

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

func decodeSVG(t *testing.T, data []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := dec.Token(); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			t.Fatalf("SVG is not valid XML: %v\n%s", err, data)
		}
	}
}

func TestRenderValidDeterministicSVG(t *testing.T) {
	first := Render("Getting Started", "Test Wiki", "docs/getting-started", []string{"Go", "Wiki"})
	second := Render("Getting Started", "Test Wiki", "docs/getting-started", []string{"Go", "Wiki"})
	if !bytes.Equal(first, second) {
		t.Fatal("Render is not deterministic")
	}
	decodeSVG(t, first)
	out := string(first)
	for _, want := range []string{
		`width="1200"`, `height="630"`, `viewBox="0 0 1200 630"`,
		`xmlns="http://www.w3.org/2000/svg"`, "Getting Started", "Test Wiki",
		"/docs/getting-started", "#Go", "#Wiki", BrandColor,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("SVG missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"<foreignObject", "<script", "<image", "<iframe", "href=", "@import", "https://"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(bad)) {
			t.Errorf("SVG must not contain %q:\n%s", bad, out)
		}
	}
	// The XML namespace is the only http:// token allowed in the card.
	if strings.Count(strings.ToLower(out), "http://") != 1 {
		t.Errorf("unexpected URL token in SVG:\n%s", out)
	}
}

func TestRenderEscapesXSS(t *testing.T) {
	title := `</svg><script>alert(1)</script> & "quoted" 'single' <img src=x onerror=alert(2)>`
	site := `</text><script>alert(3)</script> & "site"`
	tag := `"><script>alert(4)</script>`
	path := `x&y<z>`
	data := Render(title, site, path, []string{tag})
	decodeSVG(t, data)
	out := string(data)
	for _, raw := range []string{
		"<script", "</script", "<img", "<svg><", "<foreignObject",
		`onerror=`, `"><script`,
	} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(raw)) {
			t.Errorf("raw/unescaped %q leaked into SVG:\n%s", raw, out)
		}
	}
	if !strings.Contains(out, "&lt;/svg&gt;&lt;script&gt;") {
		t.Errorf("title was not XML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&amp;") || !strings.Contains(out, "&#34;") {
		t.Errorf("ampersand/quotes were not XML-escaped:\n%s", out)
	}
}

func TestRenderUnicodeAndLongTitle(t *testing.T) {
	long := strings.Repeat("Zażółć gęślą jaźń 日本語のタイトル ", 8)
	data := Render(long, "Wiki 日本語", "strona/zażółć", []string{"zażółć", "日本語"})
	decodeSVG(t, data)
	out := string(data)
	if !strings.Contains(out, "Zażółć") || !strings.Contains(out, "日本語") {
		t.Errorf("Unicode text missing from SVG:\n%s", out)
	}
	if !strings.Contains(out, "…") {
		t.Errorf("expected long title to be truncated with ellipsis:\n%s", out)
	}
	lines := wrapText(long, titleMaxUnits, titleMaxLines)
	if len(lines) > titleMaxLines {
		t.Fatalf("wrapped lines = %d, want <= %d", len(lines), titleMaxLines)
	}
	for _, line := range lines {
		if textUnits(line) > titleMaxUnits {
			t.Errorf("line %q exceeds max units: %d", line, textUnits(line))
		}
	}
	if lines[len(lines)-1] == "" || !strings.HasSuffix(lines[len(lines)-1], "…") {
		t.Errorf("last wrapped line should end with ellipsis: %q", lines[len(lines)-1])
	}
}

func TestRenderDashWordAndEmptyInputs(t *testing.T) {
	longWord := strings.Repeat("a", titleMaxUnits*5)
	lines := wrapText(longWord, titleMaxUnits, titleMaxLines)
	if len(lines) != titleMaxLines {
		t.Fatalf("lines = %d, want %d", len(lines), titleMaxLines)
	}
	data := Render("", "", "", nil)
	decodeSVG(t, data)
	out := string(data)
	if !strings.Contains(out, "Wiki") {
		t.Errorf("empty card missing fallback site name:\n%s", out)
	}
}

func TestRenderHomeCard(t *testing.T) {
	data := RenderHome("Test Wiki", "A lightweight, self-hosted wiki.")
	decodeSVG(t, data)
	out := string(data)
	for _, want := range []string{"Test Wiki", "A lightweight, self-hosted wiki.", `width="1200"`} {
		if !strings.Contains(out, want) {
			t.Errorf("home card missing %q:\n%s", want, out)
		}
	}
	if bytes.Equal(data, Render("Other", "Test Wiki", "other", nil)) {
		t.Fatal("home card should differ from content card")
	}
}
