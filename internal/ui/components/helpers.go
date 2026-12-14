package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/ui"
)

var spinnerFrames = []string{"|", "/", "-", "\\"}

// SpinnerFrame returns an RNF-02 compliant ASCII spinner frame for the given tick.
func SpinnerFrame(tick int) string {
	idx := tick % len(spinnerFrames)
	if idx < 0 {
		idx += len(spinnerFrames)
	}
	return spinnerFrames[idx]
}

// Truncate truncates s to at most maxWidth visual cells, preserving ANSI escape codes
// and appending "..." when maxWidth > 3 and truncation occurs.
func Truncate(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxWidth {
		return s
	}

	var out string
	if maxWidth <= 3 {
		out = ansi.Truncate(s, maxWidth, "")
	} else {
		out = ansi.Truncate(s, maxWidth, "...")
	}

	if strings.Contains(out, "\x1b") && !strings.HasSuffix(out, "\x1b[0m") {
		out += "\x1b[0m"
	}
	return out
}

func ensureStyles(styles *ui.Styles) *ui.Styles {
	if styles == nil {
		return ui.NewStyles(nil)
	}
	return styles
}

func padRightCells(s string, targetWidth int) string {
	if targetWidth <= 0 {
		return ""
	}
	w := lipgloss.Width(s)
	if w > targetWidth {
		s = ansi.Truncate(s, targetWidth, "")
		if strings.Contains(s, "\x1b") && !strings.HasSuffix(s, "\x1b[0m") {
			s += "\x1b[0m"
		}
		w = lipgloss.Width(s)
	}
	if w < targetWidth {
		return s + strings.Repeat(" ", targetWidth-w)
	}
	return s
}

func normalizeLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", "    ")
	return strings.Split(s, "\n")
}
