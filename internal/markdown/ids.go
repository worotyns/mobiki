package markdown

import (
	"fmt"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	extBlockIDPrefix = "block-ext-"
	extBlockIDHexLen = 12
)

// BlockIDs returns the ordered block IDs of doc. Missing IDs are returned as
// empty strings.
func BlockIDs(doc model.Document) []string {
	out := make([]string, len(doc.Blocks))
	for i, block := range doc.Blocks {
		out[i] = block.ID
	}
	return out
}

// ValidateBlockIDs validates that every ID has the canonical block format and
// that IDs are unique.
func ValidateBlockIDs(ids []string) error {
	seen := make(map[string]struct{}, len(ids))
	for i, id := range ids {
		if err := fsutil.ValidateBlockID(id); err != nil {
			return fmt.Errorf("block id %d: %w", i, err)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("duplicate block id %q", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// ApplyBlockIDs returns a copy of doc with IDs assigned explicitly by position.
// The number of IDs must match the number of top-level blocks. Existing block
// IDs are replaced; this is used for sidecar block_ids sent by the editor.
func ApplyBlockIDs(doc model.Document, ids []string) (model.Document, error) {
	if len(ids) != len(doc.Blocks) {
		return model.Document{}, fmt.Errorf("expected %d block ids, got %d", len(doc.Blocks), len(ids))
	}
	if err := ValidateBlockIDs(ids); err != nil {
		return model.Document{}, err
	}
	out := model.Document{Blocks: make([]model.Block, len(doc.Blocks))}
	copy(out.Blocks, doc.Blocks)
	for i := range out.Blocks {
		out.Blocks[i].ID = ids[i]
	}
	return out, nil
}

// HydrateBlockIDs returns a copy of doc with IDs present on every top-level
// block. IDs already present in the document (for example from legacy
// <!-- block:... --> markers) are preserved. Blocks without an ID are matched
// in order against metas by type; unmatched blocks receive deterministic
// block-ext-<hash> IDs. metas is never modified and page.json is not rewritten.
func HydrateBlockIDs(doc model.Document, metas []model.BlockMeta) model.Document {
	out := model.Document{Blocks: make([]model.Block, len(doc.Blocks))}
	copy(out.Blocks, doc.Blocks)
	if len(out.Blocks) == 0 {
		return out
	}

	used := make(map[string]struct{}, len(metas)+len(out.Blocks))
	for _, block := range out.Blocks {
		if block.ID != "" {
			used[block.ID] = struct{}{}
		}
	}

	type metaCandidate struct {
		id  string
		typ string
	}
	candidates := make([]metaCandidate, 0, len(metas))
	seenMeta := make(map[string]struct{}, len(metas))
	for _, meta := range metas {
		if meta.ID == "" || meta.Type == "" {
			continue
		}
		if err := fsutil.ValidateBlockID(meta.ID); err != nil {
			continue
		}
		if _, dup := seenMeta[meta.ID]; dup {
			continue
		}
		seenMeta[meta.ID] = struct{}{}
		if _, alreadyUsed := used[meta.ID]; alreadyUsed {
			continue
		}
		candidates = append(candidates, metaCandidate{id: meta.ID, typ: meta.Type})
	}

	extCounts := make(map[string]int)
	// When the block and metadata lists have the same shape, match by position
	// and type only. This is conservative: a type change at one position must
	// not steal the ID of a later block. When manual edits changed the block
	// count, align remaining blocks and metadata by type in order.
	positional := len(candidates) == len(out.Blocks)
	nextMeta := 0
	for i := range out.Blocks {
		if out.Blocks[i].ID != "" {
			continue
		}
		match := -1
		if positional {
			if i < len(candidates) && candidates[i].typ == out.Blocks[i].Type {
				match = i
			}
		} else {
			for j := nextMeta; j < len(candidates); j++ {
				if candidates[j].typ == out.Blocks[i].Type {
					match = j
					break
				}
			}
		}
		if match >= 0 {
			id := candidates[match].id
			out.Blocks[i].ID = id
			used[id] = struct{}{}
			nextMeta = match + 1
			continue
		}
		id := externalBlockID(out.Blocks[i], used, extCounts)
		out.Blocks[i].ID = id
		used[id] = struct{}{}
	}
	return out
}

func externalBlockID(block model.Block, used map[string]struct{}, counts map[string]int) string {
	hash := BlockHash(block)
	base := extBlockIDPrefix + hash[:extBlockIDHexLen]
	if counts == nil {
		counts = make(map[string]int)
	}
	n := counts[base]
	for {
		n++
		candidate := base
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", base, n)
		}
		if _, exists := used[candidate]; exists {
			continue
		}
		counts[base] = n
		return candidate
	}
}
