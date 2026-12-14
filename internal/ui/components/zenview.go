package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/ui"
)

const defaultReadingWidth = 78

// RenderZen renders content centered inside a reading column capped at maxReadingWidth
// (default 78), with word-wrapping, vertical scrollOffset slicing, and exact width x height output.
func RenderZen(styles *ui.Styles, content string, width, height, maxReadingWidth int, scrollOffset int) string {
	styles = ensureStyles(styles)
	if width <= 0 || height <= 0 {
		return ""
	}

	if maxReadingWidth <= 0 {
		if styles.Theme != nil && styles.Theme.Meta.MaxReadingWidth > 0 {
			maxReadingWidth = styles.Theme.Meta.MaxReadingWidth
		} else {
			maxReadingWidth = defaultReadingWidth
		}
	}

	colWidth := maxReadingWidth
	if colWidth > width {
		colWidth = width
	}
	if colWidth < 1 {
		colWidth = 1
	}

	leftPad := (width - colWidth) / 2
	if leftPad < 0 {
		leftPad = 0
	}
	rightPad := width - leftPad - colWidth
	if rightPad < 0 {
		rightPad = 0
	}

	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "")
	normalized = strings.ReplaceAll(normalized, "\t", "    ")

	wrapped := ansi.Wrap(normalized, colWidth, "")
	lines := strings.Split(wrapped, "\n")

	if scrollOffset < 0 {
		scrollOffset = 0
	}
	if len(lines) == 0 {
		scrollOffset = 0
	} else if scrollOffset >= len(lines) {
		scrollOffset = len(lines) - 1
	}

	visible := lines[scrollOffset:]
	if len(visible) > height {
		visible = visible[:height]
	}

	leftSpaces := strings.Repeat(" ", leftPad)
	out := make([]string, height)

	for i := 0; i < height; i++ {
		var line string
		if i < len(visible) {
			line = visible[i]
		}
		if lipgloss.Width(line) > colWidth {
			line = ansi.Truncate(line, colWidth, "")
			if strings.Contains(line, "\x1b") && !strings.HasSuffix(line, "\x1b[0m") {
				line += "\x1b[0m"
			}
		}

		lw := lipgloss.Width(line)
		var rendered string
		if line != "" {
			if strings.Contains(line, "\x1b") {
				rendered = line
				if !strings.HasSuffix(rendered, "\x1b[0m") {
					rendered += "\x1b[0m"
				}
			} else {
				rendered = styles.TextPrimary.Render(line)
			}
		}

		tailSpaces := strings.Repeat(" ", (colWidth-lw)+rightPad)
		out[i] = leftSpaces + rendered + tailSpaces
	}

	return strings.Join(out, "\n")
}
