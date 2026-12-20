// Package model contains the shared filesystem-first data model for Mobiki.
package model

import "time"

const SchemaVersion = 1

const (
	BlockParagraph      = "paragraph"
	BlockHeading        = "heading"
	BlockBulletList     = "bulletList"
	BlockOrderedList    = "orderedList"
	BlockBlockquote     = "blockquote"
	BlockCodeBlock      = "codeBlock"
	BlockHorizontalRule = "horizontalRule"
	BlockImage          = "image"
	BlockVideo          = "video"
	BlockTable          = "table"
)

const (
	InlineText     = "text"
	InlineLink     = "link"
	InlineWikiLink = "wikilink"
)

// BlockMeta describes authorship metadata for a block present in a page revision.
type BlockMeta struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedBy string    `json:"updated_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PageMeta is stored in page.json inside every immutable revision snapshot.
type PageMeta struct {
	SchemaVersion     int         `json:"schema_version"`
	PageID            string      `json:"page_id"`
	Path              string      `json:"path"`
	Title             string      `json:"title"`
	CreatedAt         time.Time   `json:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
	CreatedBy         string      `json:"created_by"`
	UpdatedBy         string      `json:"updated_by"`
	PublishedRevision int         `json:"published_revision"`
	Tags              []string    `json:"tags"`
	Blocks            []BlockMeta `json:"blocks"`
	Assets            []string    `json:"assets"`
}

// CurrentManifest is stored in pages/<path>/current.json and points at the active snapshot.
type CurrentManifest struct {
	SchemaVersion   int    `json:"schema_version"`
	PageID          string `json:"page_id"`
	CurrentRevision int    `json:"current_revision"`
}

// Draft is an unpublished working copy stored in drafts/<page_id>.json.
type Draft struct {
	SchemaVersion int       `json:"schema_version"`
	PageID        string    `json:"page_id"`
	Path          string    `json:"path"`
	Title         string    `json:"title"`
	Tags          []string  `json:"tags"`
	BaseRevision  int       `json:"base_revision"`
	DraftVersion  int       `json:"draft_version"`
	Content       string    `json:"content"`
	UpdatedAt     time.Time `json:"updated_at"`
	UpdatedBy     string    `json:"updated_by"`
	IsNew         bool      `json:"is_new"`
	// BlockIDs holds the ordered top-level block IDs for Content. Legacy drafts
	// written before sidecar block IDs were introduced omit this field (nil).
	BlockIDs []string `json:"block_ids"`
}

// Inline is a run of inline content. Text runs carry Text; links carry Text and Href;
// wiki links carry Target. Bold/Italic may apply to any inline kind.
type Inline struct {
	Kind   string `json:"kind"`
	Text   string `json:"text,omitempty"`
	Href   string `json:"href,omitempty"`
	Target string `json:"target,omitempty"`
	Bold   bool   `json:"bold,omitempty"`
	Italic bool   `json:"italic,omitempty"`
}

// Block is a top-level node of a page document.
type Block struct {
	ID       string     `json:"id,omitempty"`
	Type     string     `json:"type"`
	Level    int        `json:"level,omitempty"`
	Language string     `json:"language,omitempty"`
	Inlines  []Inline   `json:"inlines,omitempty"`
	Items    [][]Inline `json:"items,omitempty"`
	Code     string     `json:"code,omitempty"`
	Src      string     `json:"src,omitempty"`
	Alt      string     `json:"alt,omitempty"`
	// Table fields: Header holds one cell per column (each cell is inline
	// content); Rows holds body rows of cells; Align holds one optional
	// alignment ("left", "center", "right", or "") per header column.
	Header [][]Inline   `json:"header,omitempty"`
	Rows   [][][]Inline `json:"rows,omitempty"`
	Align  []string     `json:"align,omitempty"`
}

// Document is the parsed representation of a page's Markdown content.
type Document struct {
	Blocks []Block `json:"blocks"`
}
