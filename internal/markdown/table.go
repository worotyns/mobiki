package markdown

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/worotyns/mobiki/internal/model"
)

const (
	maxTableColumns = 100
	maxTableRows    = 10000
)

var tableDelimiterCellRe = regexp.MustCompile(`^:?-+:?$`)

func hasUnescapedPipe(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '|' {
			return true
		}
	}
	return false
}

func endsWithUnescapedPipe(s string) bool {
	if s == "" || s[len(s)-1] != '|' {
		return false
	}
	slashes := 0
	for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 0
}

// splitTableRow splits a GFM pipe-table row into raw cell strings. Optional
// outer pipes are removed, escaped pipes (\|) stay escaped for inline parsing,
// and empty cells are preserved.
func splitTableRow(line string) []string {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "|") {
		s = s[1:]
	}
	if endsWithUnescapedPipe(s) {
		s = s[:len(s)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			cur.WriteByte(c)
			cur.WriteByte(s[i+1])
			i++
			continue
		}
		if c == '|' {
			cells = append(cells, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	cells = append(cells, cur.String())
	return cells
}

func parseTableAlignments(delimiterLine string) ([]string, bool) {
	if !strings.Contains(delimiterLine, "-") {
		return nil, false
	}
	rawCells := splitTableRow(delimiterLine)
	aligns := make([]string, len(rawCells))
	for i, raw := range rawCells {
		cell := strings.TrimSpace(raw)
		if !tableDelimiterCellRe.MatchString(cell) {
			return nil, false
		}
		align := ""
		left := strings.HasPrefix(cell, ":")
		right := strings.HasSuffix(cell, ":")
		switch {
		case left && right:
			align = "center"
		case left:
			align = "left"
		case right:
			align = "right"
		}
		aligns[i] = align
	}
	return aligns, len(aligns) > 0
}

func parseTableCells(line string, columns int) ([][]model.Inline, error) {
	rawCells := splitTableRow(line)
	if columns > maxTableColumns {
		return nil, fmt.Errorf("table has too many columns (%d, max %d)", columns, maxTableColumns)
	}
	out := make([][]model.Inline, columns)
	for i := 0; i < columns; i++ {
		cell := ""
		if i < len(rawCells) {
			cell = strings.TrimSpace(rawCells[i])
		}
		if cell == "" {
			continue
		}
		inlines, err := parseInlines(cell)
		if err != nil {
			return nil, err
		}
		out[i] = inlines
	}
	return out, nil
}

func looksLikeTableHeader(headerLine, delimiterLine string) bool {
	if strings.TrimSpace(headerLine) == "" || strings.TrimSpace(delimiterLine) == "" {
		return false
	}
	if !hasUnescapedPipe(headerLine) {
		return false
	}
	aligns, ok := parseTableAlignments(delimiterLine)
	if !ok {
		return false
	}
	return len(splitTableRow(headerLine)) == len(aligns)
}

// parseTableAt attempts to parse a GFM pipe table beginning at lines[i].
// It returns ok=false when the lines are not a valid table, allowing the
// caller to fall back to paragraph parsing.
func parseTableAt(lines []string, i int) (model.Block, int, bool, error) {
	if i+1 >= len(lines) {
		return model.Block{}, i, false, nil
	}
	if !looksLikeTableHeader(lines[i], lines[i+1]) {
		return model.Block{}, i, false, nil
	}
	headerLine := lines[i]
	delimiterLine := lines[i+1]
	aligns, _ := parseTableAlignments(delimiterLine)
	headerRaw := splitTableRow(headerLine)
	width := len(headerRaw)
	if width > maxTableColumns {
		return model.Block{}, i, false, fmt.Errorf("table has too many columns (%d, max %d)", width, maxTableColumns)
	}
	header, err := parseTableCells(headerLine, width)
	if err != nil {
		return model.Block{}, i, false, err
	}
	next := i + 2
	var rows [][][]model.Inline
	for next < len(lines) {
		rowLine := lines[next]
		if strings.TrimSpace(rowLine) == "" || blockMarkerRe.MatchString(rowLine) {
			break
		}
		if !hasUnescapedPipe(rowLine) {
			break
		}
		if len(rows) >= maxTableRows {
			return model.Block{}, next, false, fmt.Errorf("table has too many rows (max %d)", maxTableRows)
		}
		row, err := parseTableCells(rowLine, width)
		if err != nil {
			return model.Block{}, next, false, err
		}
		rows = append(rows, row)
		next++
	}
	return model.Block{Type: model.BlockTable, Header: header, Rows: rows, Align: aligns}, next, true, nil
}

func isValidTableAlign(align string) bool {
	switch align {
	case "", "left", "center", "right":
		return true
	default:
		return false
	}
}

func validateTableCells(cells [][]model.Inline) error {
	for _, cell := range cells {
		if err := validateInlines(cell); err != nil {
			return err
		}
		for _, in := range cell {
			if strings.ContainsAny(in.Text+in.Target+in.Href, "\r\n") {
				return fmt.Errorf("table cell cannot contain a newline")
			}
		}
	}
	return nil
}

func validateTableBlock(block model.Block) error {
	if len(block.Header) == 0 {
		return fmt.Errorf("table must have at least one column")
	}
	if len(block.Header) > maxTableColumns {
		return fmt.Errorf("table has too many columns (%d, max %d)", len(block.Header), maxTableColumns)
	}
	if len(block.Rows) > maxTableRows {
		return fmt.Errorf("table has too many rows (max %d)", maxTableRows)
	}
	if len(block.Align) != 0 && len(block.Align) != len(block.Header) {
		return fmt.Errorf("table alignment count %d does not match column count %d", len(block.Align), len(block.Header))
	}
	for _, align := range block.Align {
		if !isValidTableAlign(align) {
			return fmt.Errorf("invalid table alignment %q", align)
		}
	}
	if err := validateTableCells(block.Header); err != nil {
		return err
	}
	for _, row := range block.Rows {
		if len(row) != len(block.Header) {
			return fmt.Errorf("table row has %d cells, want %d", len(row), len(block.Header))
		}
		if err := validateTableCells(row); err != nil {
			return err
		}
	}
	return nil
}

func tableCellAlign(aligns []string, col int) string {
	if col < len(aligns) && isValidTableAlign(aligns[col]) {
		return aligns[col]
	}
	return ""
}

func escapeTablePipes(s string) string {
	return escapeUnescapedPipes(s)
}

func escapeUnescapedPipes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '|' {
			slashes := 0
			for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
				slashes++
			}
			if slashes%2 == 0 {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func serializeTableCell(cell []model.Inline) (string, error) {
	body, err := serializeInlines(cell)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(body, "\n\r") {
		return "", fmt.Errorf("table cell content cannot contain a newline")
	}
	return escapeTablePipes(body), nil
}

func serializeTableRow(cells [][]model.Inline) (string, error) {
	parts := make([]string, len(cells))
	for i, cell := range cells {
		body, err := serializeTableCell(cell)
		if err != nil {
			return "", err
		}
		parts[i] = body
	}
	return "| " + strings.Join(parts, " | ") + " |", nil
}

func serializeTable(block model.Block) (string, error) {
	if err := validateTableBlock(block); err != nil {
		return "", err
	}
	width := len(block.Header)
	aligns := make([]string, width)
	copy(aligns, block.Align)
	delims := make([]string, width)
	for i, align := range aligns {
		switch align {
		case "center":
			delims[i] = ":---:"
		case "left":
			delims[i] = ":---"
		case "right":
			delims[i] = "---:"
		default:
			delims[i] = "---"
		}
	}
	lines := make([]string, 0, len(block.Rows)+2)
	header, err := serializeTableRow(block.Header)
	if err != nil {
		return "", err
	}
	lines = append(lines, header)
	lines = append(lines, "| "+strings.Join(delims, " | ")+" |")
	for _, row := range block.Rows {
		line, err := serializeTableRow(row)
		if err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

func tableCellHasText(cell []model.Inline) bool {
	for _, in := range cell {
		if strings.TrimSpace(in.Text) != "" || strings.TrimSpace(in.Target) != "" || strings.TrimSpace(in.Href) != "" {
			return true
		}
	}
	return false
}

func tableIsSubstantive(block model.Block) bool {
	for _, cell := range block.Header {
		if tableCellHasText(cell) {
			return true
		}
	}
	for _, row := range block.Rows {
		for _, cell := range row {
			if tableCellHasText(cell) {
				return true
			}
		}
	}
	return false
}

func scanTableInlines(block model.Block, scan func([]model.Inline)) {
	for _, cell := range block.Header {
		scan(cell)
	}
	for _, row := range block.Rows {
		for _, cell := range row {
			scan(cell)
		}
	}
}
