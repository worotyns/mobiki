package index

import (
	"sort"
	"strings"
	"unicode"

	"github.com/worotyns/mobiki/internal/model"
)

const (
	maxExcerptRunes = 180

	titleWeight   = 12
	tagWeight     = 6
	contentWeight = 1

	titleCap   = 3
	tagCap     = 2
	contentCap = 5
)

// countTokens splits s into lowercase Unicode letter/digit tokens.
func countTokens(s string) map[string]int {
	counts := make(map[string]int)
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		counts[b.String()]++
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
	return counts
}

func uniqueQueryTokens(s string) []string {
	var tokens []string
	seen := make(map[string]struct{})
	var b strings.Builder
	flush := func() {
		if b.Len() == 0 {
			return
		}
		tok := b.String()
		b.Reset()
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func cappedContribution(count, cap, weight int) int {
	if count > cap {
		count = cap
	}
	return count * weight
}

func buildSearchTerms(title string, tags []string, content string) map[string]int {
	terms := make(map[string]int)
	add := func(counts map[string]int, cap, weight int) {
		for token, count := range counts {
			terms[token] += cappedContribution(count, cap, weight)
		}
	}
	add(countTokens(title), titleCap, titleWeight)
	for _, tag := range tags {
		add(countTokens(tag), tagCap, tagWeight)
	}
	add(countTokens(content), contentCap, contentWeight)
	return terms
}

func appendInlineText(b *strings.Builder, inlines []model.Inline) {
	for _, in := range inlines {
		switch in.Kind {
		case model.InlineText, "":
			b.WriteString(in.Text)
		case model.InlineLink:
			b.WriteString(in.Text)
		case model.InlineWikiLink:
			b.WriteString(in.Target)
		default:
			b.WriteString(in.Text)
		}
		b.WriteByte(' ')
	}
}

func documentPlainText(doc model.Document) string {
	var b strings.Builder
	for _, block := range doc.Blocks {
		switch block.Type {
		case model.BlockParagraph, model.BlockHeading, model.BlockBlockquote:
			appendInlineText(&b, block.Inlines)
		case model.BlockBulletList, model.BlockOrderedList:
			for _, item := range block.Items {
				appendInlineText(&b, item)
			}
		case model.BlockCodeBlock:
			b.WriteString(block.Code)
			b.WriteByte(' ')
		case model.BlockImage:
			b.WriteString(block.Alt)
			b.WriteByte(' ')
		case model.BlockTable:
			for _, cell := range block.Header {
				appendInlineText(&b, cell)
			}
			for _, row := range block.Rows {
				for _, cell := range row {
					appendInlineText(&b, cell)
				}
			}
		}
		b.WriteByte(' ')
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func makeExcerpt(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" || maxRunes <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

// Search returns pages matching all query tokens (AND semantics), ranked by
// score descending with ties broken by path ascending. Matching is
// case-insensitive and Unicode-aware. Title matches rank above tag matches,
// which rank above content matches; term frequency is capped to limit keyword
// stuffing. An empty (or token-less) query returns no results. A non-positive
// limit returns all matching results.
func (idx *Index) Search(query string, limit int) []SearchResult {
	tokens := uniqueQueryTokens(query)
	if len(tokens) == 0 {
		return nil
	}

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	first := idx.searchPostings[tokens[0]]
	if len(first) == 0 {
		return nil
	}
	candidates := make([]string, 0, len(first))
	for pageID := range first {
		matches := true
		for _, token := range tokens[1:] {
			if _, ok := idx.searchPostings[token][pageID]; !ok {
				matches = false
				break
			}
		}
		if matches {
			candidates = append(candidates, pageID)
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	results := make([]SearchResult, 0, len(candidates))
	for _, pageID := range candidates {
		entry := idx.pages[pageID]
		if entry == nil {
			continue
		}
		score := 0
		for _, token := range tokens {
			score += idx.searchPostings[token][pageID]
		}
		results = append(results, SearchResult{
			PageID:  pageID,
			Path:    entry.record.Path,
			Title:   entry.record.Title,
			Excerpt: entry.record.Excerpt,
			Score:   score,
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		if results[i].Path != results[j].Path {
			return results[i].Path < results[j].Path
		}
		return results[i].PageID < results[j].PageID
	})
	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results
}
