// Package og renders deterministic 1200x630 Open Graph card SVGs for Mobiki
// pages without external fonts, images, scripts or HTML. Every user-provided
// value is XML-escaped before it is written into the SVG.
package og

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Width and Height are the SVG card dimensions (standard 1.91:1 OG ratio).
	Width  = 1200
	Height = 630

	// BrandColor matches the layout theme-color meta tag.
	BrandColor = "#1f4b8f"

	backgroundDark = "#173a73"
	backgroundSoft = "#2f62ad"
	accentColor    = "#f2b632"
	textPrimary    = "#ffffff"
	textSecondary  = "#dbe6fa"
	textMuted      = "#c9d8f2"

	titleFontSize = 76
	titleLineH    = 88
	titleMaxLines = 3
	titleMaxUnits = 26
	fontFamily    = "system-ui, -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"
)

// Card is the input for one Open Graph SVG image.
type Card struct {
	Title    string
	SiteName string
	Path     string
	Tagline  string
	Tags     []string
}

// Render returns a deterministic SVG card for a content page. The same input
// always produces the same bytes.
func Render(pageTitle, siteName, path string, tags []string) []byte {
	return RenderCard(Card{
		Title:    pageTitle,
		SiteName: siteName,
		Path:     path,
		Tags:     tags,
	})
}

// RenderHome returns the card used for the wiki home/landing page.
func RenderHome(siteName, tagline string) []byte {
	return RenderCard(Card{
		Title:    siteName,
		SiteName: siteName,
		Tagline:  tagline,
	})
}

// RenderCard returns a deterministic SVG card for c.
func RenderCard(c Card) []byte {
	siteName := cleanText(c.SiteName)
	if siteName == "" {
		siteName = "Wiki"
	}
	title := cleanText(c.Title)
	if title == "" {
		title = siteName
	}
	tagline := cleanText(c.Tagline)
	path := cleanText(c.Path)
	pathDisplay := ""
	if path != "" {
		pathDisplay = "/" + strings.TrimPrefix(path, "/")
	}
	tags := normalizeTags(c.Tags)

	var b bytes.Buffer
	b.Grow(4096)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630" viewBox="0 0 1200 630" role="img">`)
	b.WriteString("\n  <rect width=\"1200\" height=\"630\" fill=\"" + BrandColor + "\"/>")
	b.WriteString("\n  <circle cx=\"1080\" cy=\"70\" r=\"260\" fill=\"" + backgroundSoft + "\" fill-opacity=\"0.55\"/>")
	b.WriteString("\n  <rect x=\"0\" y=\"0\" width=\"16\" height=\"630\" fill=\"" + accentColor + "\"/>")
	b.WriteString("\n  <rect x=\"0\" y=\"510\" width=\"1200\" height=\"120\" fill=\"" + backgroundDark + "\" fill-opacity=\"0.55\"/>")
	b.WriteString("\n  <rect x=\"72\" y=\"56\" width=\"50\" height=\"50\" rx=\"12\" fill=\"" + accentColor + "\"/>")

	initial := "M"
	if r, _ := utf8.DecodeRuneInString(siteName); r != utf8.RuneError {
		initial = string(unicode.ToUpper(r))
	}
	fmt.Fprintf(&b,
		"\n  <text x=\"97\" y=\"92\" text-anchor=\"middle\" font-family=\"%s\" font-size=\"28\" font-weight=\"700\" fill=\"%s\">%s</text>",
		escAttr(fontFamily), backgroundDark, esc(initial),
	)
	fmt.Fprintf(&b,
		"\n  <text x=\"138\" y=\"92\" font-family=\"%s\" font-size=\"30\" font-weight=\"600\" fill=\"%s\">%s</text>",
		escAttr(fontFamily), textSecondary, esc(truncateRunes(siteName, 44)),
	)
	if pathDisplay != "" {
		fmt.Fprintf(&b,
			"\n  <text x=\"1128\" y=\"92\" text-anchor=\"end\" font-family=\"%s\" font-size=\"22\" fill=\"%s\">%s</text>",
			escAttr(fontFamily), textMuted, esc(truncateRunes(pathDisplay, 56)),
		)
	}

	lines := wrapText(title, titleMaxUnits, titleMaxLines)
	for i, line := range lines {
		y := 216 + i*titleLineH
		fmt.Fprintf(&b,
			"\n  <text x=\"72\" y=\"%d\" font-family=\"%s\" font-size=\"%d\" font-weight=\"700\" fill=\"%s\">%s</text>",
			y, escAttr(fontFamily), titleFontSize, textPrimary, esc(line),
		)
	}

	if tagline != "" {
		fmt.Fprintf(&b,
			"\n  <text x=\"72\" y=\"458\" font-family=\"%s\" font-size=\"28\" fill=\"%s\">%s</text>",
			escAttr(fontFamily), textSecondary, esc(truncateRunes(tagline, 78)),
		)
	}

	renderTags(&b, tags)

	b.WriteString("\n</svg>\n")
	return b.Bytes()
}

func renderTags(b *bytes.Buffer, tags []string) {
	if len(tags) == 0 {
		return
	}
	const (
		x0      = 72
		maxX    = 1128
		fontSz  = 22
		pillH   = 44
		pillY   = 542
		gap     = 14
		padX    = 18
		maxTags = 6
	)
	x := x0
	for i, tag := range tags {
		if i >= maxTags {
			break
		}
		display := "#" + tag
		unitW := textUnits(display)
		width := padX*2 + int(float64(unitW)*float64(fontSz)*0.58)
		if x+width > maxX {
			break
		}
		b.WriteString("\n  <g>")
		fmt.Fprintf(b,
			`<rect x="%d" y="%d" width="%d" height="%d" rx="22" fill="#ffffff" fill-opacity="0.14" stroke="#ffffff" stroke-opacity="0.32"/>`,
			x, pillY, width, pillH,
		)
		fmt.Fprintf(b,
			`<text x="%d" y="%d" font-family="%s" font-size="%d" fill="%s">%s</text></g>`,
			x+padX, pillY+30, escAttr(fontFamily), fontSz, textPrimary, esc(display),
		)
		x += width + gap
	}
}

func normalizeTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, tag := range raw {
		tag = cleanText(tag)
		if tag == "" {
			continue
		}
		tag = truncateRunes(tag, 24)
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}

func cleanText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return strings.TrimRight(string(runes[:max-1]), " ") + "…"
}

func wrapText(s string, maxUnits, maxLines int) []string {
	s = cleanText(s)
	if s == "" || maxLines <= 0 {
		return nil
	}
	if maxUnits < 1 {
		maxUnits = 1
	}
	var pieces []string
	for _, word := range strings.Fields(s) {
		if textUnits(word) <= maxUnits {
			pieces = append(pieces, word)
			continue
		}
		pieces = append(pieces, splitUnits(word, maxUnits)...)
	}
	var lines []string
	cur := ""
	curUnits := 0
	truncated := false
	for _, piece := range pieces {
		if len(lines) >= maxLines {
			truncated = true
			break
		}
		pu := textUnits(piece)
		if cur != "" {
			if curUnits+1+pu <= maxUnits {
				cur += " " + piece
				curUnits += 1 + pu
				continue
			}
			lines = append(lines, cur)
			cur = ""
			curUnits = 0
			if len(lines) >= maxLines {
				truncated = true
				break
			}
		}
		cur = piece
		curUnits = pu
	}
	if !truncated && cur != "" {
		if len(lines) < maxLines {
			lines = append(lines, cur)
		} else {
			truncated = true
		}
	}
	if len(lines) == 0 {
		return nil
	}
	if truncated {
		last := []rune(lines[len(lines)-1])
		for len(last) > 0 && textUnits(string(last))+1 > maxUnits {
			last = last[:len(last)-1]
		}
		lines[len(lines)-1] = strings.TrimRight(string(last), " ") + "…"
	}
	return lines
}

func splitUnits(word string, maxUnits int) []string {
	var out []string
	var chunk []rune
	units := 0
	for _, r := range word {
		u := runeUnits(r)
		if len(chunk) > 0 && units+u > maxUnits {
			out = append(out, string(chunk))
			chunk = chunk[:0]
			units = 0
		}
		chunk = append(chunk, r)
		units += u
	}
	if len(chunk) > 0 {
		out = append(out, string(chunk))
	}
	return out
}

func textUnits(s string) int {
	total := 0
	for _, r := range s {
		total += runeUnits(r)
	}
	return total
}

func runeUnits(r rune) int {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r >= 0x1100 && (r <= 0x115f || // Hangul Jamo
		r == 0x2329 || r == 0x232a ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || // CJK
		(r >= 0xac00 && r <= 0xd7a3) || // Hangul syllables
		(r >= 0xf900 && r <= 0xfaff) || // CJK compatibility
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) || // emoji
		(r >= 0x20000 && r <= 0x3fffd)) {
		return 2
	}
	return 1
}

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func escAttr(s string) string {
	return esc(s)
}
