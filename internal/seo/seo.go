// Package seo derives deterministic SEO metadata (title, description,
// keywords, canonical URL) from Mobiki pages and configuration.
//
// All functions are pure: they never touch the filesystem, the network or
// global state. User-provided text is reduced to plain text; HTML escaping for
// <meta> attributes is still the responsibility of the html/template layer.
package seo

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	// Tagline is the default site description used when no content or manual
	// description is available.
	Tagline = "A lightweight, self-hosted wiki."

	// DefaultDescriptionRunes is the target length of generated meta
	// descriptions, including the trailing ellipsis when truncated.
	DefaultDescriptionRunes = 155

	// MaxDescriptionRunes is the upper bound for manually configured
	// descriptions (matches internal/config MaxSEODescriptionRunes).
	MaxDescriptionRunes = 160

	// DefaultKeywordLimit is the maximum number of generated keywords.
	DefaultKeywordLimit = 15

	// MaxKeywordRunes rejects absurdly long single keywords (for example a
	// paragraph accidentally pasted into a tag).
	MaxKeywordRunes = 60

	// ModeAuto extracts metadata from page content and tags.
	ModeAuto = "auto"
	// ModeManual prefers values configured in the seo config section.
	ModeManual = "manual"
)

// Settings mirrors the optional "seo" section of config.json.
type Settings struct {
	Mode        string
	Title       string
	Description string
	Keywords    []string
}

// Meta is the resolved metadata for one rendered page. The web layer maps
// these fields to pageData and layout.html; #26 can reuse Title/Description
// and CanonicalURL for Open Graph tags.
type Meta struct {
	Title        string
	Description  string
	Keywords     []string
	CanonicalURL string
	NoIndex      bool
}

var (
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlScriptRe  = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`)
	htmlStyleRe   = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>`)
	htmlTagRe     = regexp.MustCompile(`(?s)<[^>]*>`)

	mdFenceLineRe = regexp.MustCompile("(?m)^\\s*(```|~~~).*$")
	mdHeadingRe   = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)
	mdListItemRe  = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+]|[0-9]+\.)[ \t]+`)
	mdQuoteRe     = regexp.MustCompile(`(?m)^[ \t]*>[ \t]?`)
	mdLinkRe      = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdWikiLinkRe  = regexp.MustCompile(`\[\[([^\]]+)\]\]`)
	mdEmphasisRe  = regexp.MustCompile("[*_`]+")
)

// PlainText extracts clean, whitespace-normalized plain text from Mobiki
// Markdown: headings, paragraphs, lists, quotes, links (label), wiki links
// (target), code blocks and image alt text are included. Raw HTML/script
// markup is stripped; Unicode is preserved.
func PlainText(src string) string {
	doc, err := markdown.Parse(src)
	if err != nil {
		// Malformed documents still yield a safe best-effort description
		// instead of failing the page render.
		return fallbackPlainText(src)
	}
	var b strings.Builder
	for _, block := range doc.Blocks {
		switch block.Type {
		case model.BlockParagraph, model.BlockHeading, model.BlockBlockquote:
			writeInlines(&b, block.Inlines)
			b.WriteByte(' ')
		case model.BlockBulletList, model.BlockOrderedList:
			for _, item := range block.Items {
				writeInlines(&b, item)
				b.WriteByte(' ')
			}
		case model.BlockCodeBlock:
			if strings.TrimSpace(block.Code) != "" {
				b.WriteString(block.Code)
				b.WriteByte(' ')
			}
		case model.BlockImage:
			if strings.TrimSpace(block.Alt) != "" {
				b.WriteString(block.Alt)
				b.WriteByte(' ')
			}
		case model.BlockTable:
			for _, cell := range block.Header {
				writeInlines(&b, cell)
				b.WriteByte(' ')
			}
			for _, row := range block.Rows {
				for _, cell := range row {
					writeInlines(&b, cell)
					b.WriteByte(' ')
				}
			}
		case model.BlockHorizontalRule, model.BlockVideo:
			// No human-readable text.
		default:
			writeInlines(&b, block.Inlines)
			b.WriteByte(' ')
		}
	}
	return CleanText(b.String())
}

func writeInlines(b *strings.Builder, inlines []model.Inline) {
	for _, in := range inlines {
		var text string
		switch in.Kind {
		case model.InlineText, "":
			text = in.Text
		case model.InlineLink:
			text = in.Text
		case model.InlineWikiLink:
			text = in.Target
		default:
			text = in.Text
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		b.WriteString(text)
	}
}

func fallbackPlainText(src string) string {
	s := mdFenceLineRe.ReplaceAllString(src, " ")
	s = mdHeadingRe.ReplaceAllString(s, "")
	s = mdListItemRe.ReplaceAllString(s, "")
	s = mdQuoteRe.ReplaceAllString(s, "")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdWikiLinkRe.ReplaceAllString(s, "$1")
	s = mdEmphasisRe.ReplaceAllString(s, "")
	return CleanText(s)
}

func stripHTML(s string) string {
	s = htmlCommentRe.ReplaceAllString(s, " ")
	s = htmlScriptRe.ReplaceAllString(s, " ")
	s = htmlStyleRe.ReplaceAllString(s, " ")
	s = htmlTagRe.ReplaceAllString(s, " ")
	return s
}

// CleanText removes raw HTML/script markup and control characters and
// collapses all whitespace to single spaces.
func CleanText(s string) string {
	s = stripHTML(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// Description extracts a plain-text description from Markdown content,
// truncated at a word boundary with an ellipsis. If content yields no text,
// fallback is cleaned and truncated instead. maxRunes includes the ellipsis.
func Description(content, fallback string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = DefaultDescriptionRunes
	}
	text := PlainText(content)
	if text == "" {
		text = CleanText(fallback)
	}
	return Truncate(text, maxRunes)
}

// Truncate shortens already-plain text to at most maxRunes Unicode runes,
// preferring a word boundary and appending "…" when truncated.
func Truncate(text string, maxRunes int) string {
	text = CleanText(text)
	if maxRunes <= 0 {
		maxRunes = DefaultDescriptionRunes
	}
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)
	if maxRunes == 1 {
		return "…"
	}
	budget := maxRunes - 1
	cut := budget
	for i := budget; i > 0; i-- {
		if unicode.IsSpace(runes[i-1]) {
			cut = i - 1
			break
		}
	}
	prefix := strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace)
	if prefix == "" {
		prefix = string(runes[:budget])
	}
	return prefix + "…"
}

// Keywords collects lowercase, unique keywords from page tags, title words and
// the beginning of the Markdown content. Simple Polish and English stopwords
// are filtered from title/content tokens (curated tags are kept as-is). If
// nothing is derived, fallback keywords are normalized and used instead.
func Keywords(title string, tags []string, content string, fallback []string, max int) []string {
	if max <= 0 {
		max = DefaultKeywordLimit
	}
	out := make([]string, 0, max)
	seen := make(map[string]struct{}, max)
	add := func(raw string, filterStopwords bool) {
		if len(out) >= max {
			return
		}
		kw := strings.ToLower(CleanText(raw))
		if kw == "" || utf8.RuneCountInString(kw) > MaxKeywordRunes {
			return
		}
		if filterStopwords && isStopword(kw) {
			return
		}
		if _, ok := seen[kw]; ok {
			return
		}
		seen[kw] = struct{}{}
		out = append(out, kw)
	}

	// Curated page tags come first and are not filtered by stopwords.
	for _, tag := range tags {
		add(tag, false)
	}
	for _, tok := range tokenize(title) {
		if len([]rune(tok)) < 2 {
			continue
		}
		add(tok, true)
	}
	contentText := PlainText(content)
	if runes := []rune(contentText); len(runes) > 2000 {
		contentText = string(runes[:2000])
	}
	tokens := tokenize(contentText)
	if len(tokens) > 200 {
		tokens = tokens[:200]
	}
	for _, tok := range tokens {
		if len([]rune(tok)) < 2 {
			continue
		}
		add(tok, true)
	}
	if len(out) > 0 {
		return out
	}
	return normalizeKeywordsLimit(fallback, max)
}

// NormalizeKeywords lowercases, trims, deduplicates and limits manual keywords
// without removing stopwords (manual values are explicit user intent).
func NormalizeKeywords(keywords []string) []string {
	return normalizeKeywordsLimit(keywords, DefaultKeywordLimit)
}

func normalizeKeywordsLimit(keywords []string, max int) []string {
	if max <= 0 {
		max = DefaultKeywordLimit
	}
	out := make([]string, 0, len(keywords))
	seen := make(map[string]struct{}, len(keywords))
	for _, raw := range keywords {
		kw := strings.ToLower(CleanText(raw))
		if kw == "" || utf8.RuneCountInString(kw) > MaxKeywordRunes {
			continue
		}
		if _, ok := seen[kw]; ok {
			continue
		}
		seen[kw] = struct{}{}
		out = append(out, kw)
		if len(out) >= max {
			break
		}
	}
	return out
}

func tokenize(s string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		out = append(out, b.String())
		b.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

// stopwords is a deliberately short list of high-frequency Polish and English
// function words that make poor meta keywords.
var stopwords = map[string]struct{}{
	// English
	"a": {}, "an": {}, "the": {}, "and": {}, "or": {}, "but": {}, "if": {}, "then": {},
	"of": {}, "to": {}, "in": {}, "on": {}, "at": {}, "by": {}, "for": {}, "with": {},
	"from": {}, "as": {}, "is": {}, "are": {}, "was": {}, "were": {}, "be": {}, "been": {},
	"being": {}, "it": {}, "its": {}, "this": {}, "that": {}, "these": {}, "those": {},
	"i": {}, "you": {}, "he": {}, "she": {}, "we": {}, "they": {}, "their": {}, "our": {},
	"your": {}, "my": {}, "me": {}, "him": {}, "her": {}, "us": {}, "them": {}, "not": {},
	"no": {}, "so": {}, "do": {}, "does": {}, "did": {}, "have": {}, "has": {}, "had": {},
	"will": {}, "would": {}, "can": {}, "could": {}, "should": {}, "may": {}, "might": {},
	"about": {}, "into": {}, "over": {}, "under": {}, "than": {}, "too": {}, "very": {},
	"also": {}, "there": {}, "here": {}, "when": {}, "where": {}, "what": {}, "which": {},
	"who": {}, "how": {}, "all": {}, "any": {}, "more": {}, "most": {}, "some": {}, "such": {},
	// Polish
	"w": {}, "na": {}, "z": {}, "ze": {}, "od": {}, "po": {}, "pod": {}, "nad": {},
	"dla": {}, "bez": {}, "przez": {}, "przy": {}, "o": {}, "ale": {}, "lub": {}, "albo": {},
	"czy": {}, "że": {}, "się": {}, "sie": {}, "nie": {}, "tak": {}, "ten": {}, "ta": {},
	"te": {}, "ci": {}, "ona": {}, "ono": {}, "jego": {}, "jej": {}, "ich": {},
	"jest": {}, "są": {}, "sa": {}, "był": {}, "byla": {}, "była": {}, "było": {}, "byc": {},
	"być": {}, "jako": {}, "który": {}, "ktory": {}, "która": {}, "ktora": {}, "które": {},
	"ktore": {}, "jak": {}, "gdzie": {}, "kiedy": {}, "co": {}, "kto": {}, "oraz": {},
	"już": {}, "juz": {}, "tylko": {}, "jeszcze": {}, "bardzo": {}, "można": {}, "mozna": {},
	"też": {}, "tez": {}, "gdy": {}, "aby": {}, "żeby": {}, "zeby": {}, "nim": {}, "nią": {},
}

func isStopword(s string) bool {
	_, ok := stopwords[s]
	return ok
}

func normalizeMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), ModeManual) {
		return ModeManual
	}
	return ModeAuto
}

func titleWithSite(pageTitle, siteName string) string {
	pageTitle = CleanText(pageTitle)
	siteName = CleanText(siteName)
	switch {
	case pageTitle == "":
		return siteName
	case siteName == "":
		return pageTitle
	default:
		return pageTitle + " · " + siteName
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func joinBase(baseURL, pagePath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	pagePath = strings.Trim(strings.TrimSpace(pagePath), "/")
	if pagePath == "" {
		return base + "/"
	}
	return base + "/" + pagePath
}

// ContentMeta resolves metadata for a content page (including the explicit
// "home" page, which uses the site title and root canonical URL).
func ContentMeta(settings Settings, siteName, baseURL, path, pageTitle string, tags []string, content string) Meta {
	mode := normalizeMode(settings.Mode)
	siteName = CleanText(siteName)
	pageTitle = CleanText(pageTitle)
	manualTitle := CleanText(settings.Title)
	manualDescription := CleanText(settings.Description)
	path = strings.Trim(path, "/")
	isHome := path == "" || path == "home"

	var title string
	switch {
	case mode == ModeManual && manualTitle != "":
		title = manualTitle
	case isHome:
		if manualTitle != "" {
			title = manualTitle
		} else {
			title = siteName
		}
	default:
		title = titleWithSite(pageTitle, siteName)
	}

	var description string
	if mode == ModeManual && manualDescription != "" {
		description = Truncate(manualDescription, MaxDescriptionRunes)
	} else {
		fallback := firstNonEmpty(manualDescription, Tagline, siteName)
		description = Description(content, fallback, DefaultDescriptionRunes)
	}

	var keywords []string
	if mode == ModeManual && len(settings.Keywords) > 0 {
		keywords = normalizeKeywordsLimit(settings.Keywords, DefaultKeywordLimit)
	}
	if len(keywords) == 0 {
		keywords = Keywords(pageTitle, tags, content, settings.Keywords, DefaultKeywordLimit)
	}

	canonical := ""
	if isHome {
		canonical = joinBase(baseURL, "")
	} else if path != "" {
		canonical = joinBase(baseURL, path)
	}
	return Meta{
		Title:        title,
		Description:  description,
		Keywords:     keywords,
		CanonicalURL: canonical,
	}
}

// LandingMeta resolves metadata for the landing page rendered when no "home"
// page exists. recentTitles/recentTags come from the landing page's recent
// page list and feed auto keywords.
func LandingMeta(settings Settings, siteName, baseURL string, recentTitles, recentTags []string) Meta {
	mode := normalizeMode(settings.Mode)
	siteName = CleanText(siteName)
	manualTitle := CleanText(settings.Title)
	manualDescription := CleanText(settings.Description)

	title := siteName
	if manualTitle != "" {
		title = manualTitle
	}
	description := manualDescription
	if description != "" {
		description = Truncate(description, MaxDescriptionRunes)
	} else {
		description = Truncate(firstNonEmpty(Tagline, siteName), DefaultDescriptionRunes)
	}

	var keywords []string
	if mode == ModeManual && len(settings.Keywords) > 0 {
		keywords = normalizeKeywordsLimit(settings.Keywords, DefaultKeywordLimit)
	}
	if len(keywords) == 0 {
		content := strings.Join(recentTitles, " ")
		keywords = Keywords(siteName, recentTags, content, settings.Keywords, DefaultKeywordLimit)
	}
	return Meta{
		Title:        title,
		Description:  description,
		Keywords:     keywords,
		CanonicalURL: joinBase(baseURL, ""),
	}
}

// SystemMeta resolves metadata for non-content screens (search, history,
// editor, login, errors, ...). Manual title/description/keywords apply
// globally in manual mode; otherwise sensible system titles are combined with
// the site name.
func SystemMeta(settings Settings, siteName, title, description string, noIndex bool) Meta {
	mode := normalizeMode(settings.Mode)
	siteName = CleanText(siteName)
	pageTitle := CleanText(title)
	manualTitle := CleanText(settings.Title)
	manualDescription := CleanText(settings.Description)

	metaTitle := ""
	if mode == ModeManual && manualTitle != "" {
		metaTitle = manualTitle
	} else {
		metaTitle = titleWithSite(pageTitle, siteName)
	}

	var metaDescription string
	if mode == ModeManual && manualDescription != "" {
		metaDescription = Truncate(manualDescription, MaxDescriptionRunes)
	} else {
		metaDescription = Description("", firstNonEmpty(description, Tagline, siteName), DefaultDescriptionRunes)
	}

	var keywords []string
	if mode == ModeManual && len(settings.Keywords) > 0 {
		keywords = normalizeKeywordsLimit(settings.Keywords, DefaultKeywordLimit)
	}
	if len(keywords) == 0 {
		keywords = Keywords(pageTitle, nil, description, settings.Keywords, DefaultKeywordLimit)
	}
	return Meta{
		Title:       metaTitle,
		Description: metaDescription,
		Keywords:    keywords,
		NoIndex:     noIndex,
	}
}
