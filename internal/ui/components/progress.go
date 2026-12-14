package components

import (
	"math"
	"strings"

	"tui-workspace/internal/ui"
)

// RenderProgress renders a block-element progress bar using █ (filled) and ░ (empty),
// treating percent in the [0, 100] range, followed by an optional label.
func RenderProgress(styles *ui.Styles, percent float64, barWidth int, label string) string {
	styles = ensureStyles(styles)

	if math.IsNaN(percent) || math.IsInf(percent, -1) || percent < 0 {
		percent = 0
	} else if math.IsInf(percent, 1) || percent > 100 {
		percent = 100
	}

	if barWidth <= 0 {
		if label == "" {
			return ""
		}
		if strings.Contains(label, "\x1b") {
			return label
		}
		return styles.TextSecondary.Render(label)
	}

	filled := int(math.Round((percent / 100.0) * float64(barWidth)))
	if filled < 0 {
		filled = 0
	}
	if filled > barWidth {
		filled = barWidth
	}
	empty := barWidth - filled

	var b strings.Builder
	if filled > 0 {
		b.WriteString(styles.StateOK.Render(strings.Repeat("█", filled)))
	}
	if empty > 0 {
		b.WriteString(styles.TextMuted.Render(strings.Repeat("░", empty)))
	}

	if label != "" {
		b.WriteByte(' ')
		if strings.Contains(label, "\x1b") {
			b.WriteString(label)
		} else {
			b.WriteString(styles.TextSecondary.Render(label))
		}
	}

	return b.String()
}
