package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const selectionHighlightStart = "\x1b[1;38;5;16;48;5;178m"
const selectionHighlightEnd = "\x1b[22;39;49m"

type textSelection struct {
	anchorRow  int
	anchorCol  int
	currentRow int
	currentCol int
	dragging   bool
}

func (s textSelection) normalized() (startRow, startCol, endRow, endCol int) {
	if s.anchorRow < s.currentRow || (s.anchorRow == s.currentRow && s.anchorCol <= s.currentCol) {
		return s.anchorRow, s.anchorCol, s.currentRow, s.currentCol
	}
	return s.currentRow, s.currentCol, s.anchorRow, s.anchorCol
}

func (s textSelection) hasRange() bool {
	return s.anchorRow != s.currentRow || s.anchorCol != s.currentCol
}

func (s textSelection) extractText(fullContent string) string {
	if !s.hasRange() {
		return ""
	}
	lines := strings.Split(fullContent, "\n")
	startRow, startCol, endRow, endCol := s.normalized()

	var result []string
	for row := startRow; row <= endRow && row < len(lines); row++ {
		if row < 0 {
			continue
		}
		plain := ansi.Strip(lines[row])
		lineWidth := ansi.StringWidth(plain)

		colStart := 0
		colEnd := lineWidth
		if row == startRow {
			colStart = startCol
		}
		if row == endRow {
			colEnd = min(endCol, lineWidth)
		}
		if colStart >= lineWidth {
			result = append(result, "")
			continue
		}
		result = append(result, ansi.Cut(plain, colStart, colEnd))
	}
	return strings.Join(result, "\n")
}

func cleanCopiedText(text string) string {
	lines := strings.Split(text, "\n")

	joined := make([]string, 0, len(lines))
	var buf strings.Builder
	for _, line := range lines {
		if line == "" {
			if buf.Len() > 0 {
				joined = append(joined, buf.String())
				buf.Reset()
			}
			joined = append(joined, "")
			continue
		}
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(line)
		if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") {
			joined = append(joined, buf.String())
			buf.Reset()
		}
	}
	if buf.Len() > 0 {
		joined = append(joined, buf.String())
	}

	for i, line := range joined {
		joined[i] = strings.TrimRight(line, " \t")
	}

	return strings.Join(joined, "\n")
}

func overlaySelectionHighlight(viewportOutput string, sel textSelection, yOffset int) string {
	if !sel.hasRange() {
		return viewportOutput
	}
	startRow, startCol, endRow, endCol := sel.normalized()
	lines := strings.Split(viewportOutput, "\n")

	for i, line := range lines {
		contentRow := yOffset + i
		if contentRow < startRow || contentRow > endRow {
			continue
		}
		lineWidth := ansi.StringWidth(line)
		if lineWidth == 0 {
			continue
		}

		lStart := 0
		lEnd := lineWidth
		if contentRow == startRow {
			lStart = startCol
		}
		if contentRow == endRow {
			lEnd = min(endCol, lineWidth)
		}
		if lStart >= lineWidth || lEnd <= lStart {
			continue
		}

		before := ansi.Cut(line, 0, lStart)
		selected := ansi.Strip(ansi.Cut(line, lStart, lEnd))
		after := ansi.Cut(line, lEnd, lineWidth)
		lines[i] = before + selectionHighlightStart + selected + selectionHighlightEnd + after
	}
	return strings.Join(lines, "\n")
}
