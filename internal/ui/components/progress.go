package components

import (
	"math"
	"strings"

	"tui-workspace/internal/ui"
)

// RenderProgress renderiza uma barra de progresso com elementos de bloco Unicode
// compatíveis com RNF-02: █ (preenchido, estilizado com StateOK) e ░ (vazio, com
// TextMuted), conforme Seção 4.3 da especificação. O valor de percent é limitado ao
// intervalo [0, 100] (tratando NaN e infinitos com segurança, RNF-06) e pode ser
// seguido por um rótulo opcional (usado no timer Pomodoro em RF-TDAH-04 e em barras
// de disco/fila de operações em RF-ARQ-03 e RF-ARQ-05).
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
