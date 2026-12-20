package wiki

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	maxTitleRunes = 200
	maxTags       = 20
	maxTagRunes   = 50
)

// normalizeTitle trims a title and enforces the length limit. An empty title is
// allowed for drafts unless required is true.
func normalizeTitle(raw string, required bool) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		if required {
			return "", fmt.Errorf("%w: title is required", ErrInvalidInput)
		}
		return "", nil
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return "", fmt.Errorf("%w: title exceeds %d characters", ErrInvalidInput, maxTitleRunes)
	}
	return title, nil
}

// normalizeTags trims tags, removes empty and duplicate values, preserves the
// first-seen order and enforces the count/length limits.
func normalizeTags(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, rawTag := range raw {
		tag := strings.TrimSpace(rawTag)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > maxTagRunes {
			return nil, fmt.Errorf("%w: tag %q exceeds %d characters", ErrInvalidInput, tag, maxTagRunes)
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	if len(out) > maxTags {
		return nil, fmt.Errorf("%w: too many tags (max %d)", ErrInvalidInput, maxTags)
	}
	return out, nil
}

// normalizeContent parses, validates (unique block IDs, safe links/assets) and
// canonically serializes a document.
func normalizeContent(raw string) (model.Document, string, error) {
	doc, err := markdown.Parse(raw)
	if err != nil {
		return model.Document{}, "", fmt.Errorf("%w: parse markdown: %w", ErrInvalidDocument, err)
	}
	if err := markdown.ValidateForPublish(doc); err != nil {
		return model.Document{}, "", fmt.Errorf("%w: validate document: %w", ErrInvalidDocument, err)
	}
	canonical, err := markdown.Serialize(doc)
	if err != nil {
		return model.Document{}, "", fmt.Errorf("%w: serialize document: %w", ErrInvalidDocument, err)
	}
	return doc, canonical, nil
}

func normalizeTagsLenient(raw []string) []string {
	out, err := normalizeTags(raw)
	if err != nil {
		return raw
	}
	return out
}

func normalizeTitleLenient(raw string) string {
	title, err := normalizeTitle(raw, false)
	if err != nil {
		return strings.TrimSpace(raw)
	}
	return title
}

func canonicalContentLenient(raw string) string {
	doc, err := markdown.Parse(raw)
	if err != nil {
		return raw
	}
	canonical, err := markdown.Serialize(doc)
	if err != nil {
		return raw
	}
	return canonical
}

// draftNormalizedFields returns the draft's title/tags/content in normalized
// form for equality checks against incoming saves and publish requests.
func draftNormalizedFields(draft *model.Draft) (string, []string, string) {
	return normalizeTitleLenient(draft.Title),
		normalizeTagsLenient(draft.Tags),
		canonicalContentLenient(draft.Content)
}

// draftMatches reports whether a publish request matches the saved draft after
// canonicalizing both sides. Any semantic difference is rejected.
func draftMatches(title string, tags []string, canonicalContent string, draft *model.Draft) bool {
	draftTitle, draftTags, draftContent := draftNormalizedFields(draft)
	if draftTitle != title {
		return false
	}
	if !slicesEqualStrings(draftTags, tags) {
		return false
	}
	return draftContent == canonicalContent
}

func slicesEqualStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
