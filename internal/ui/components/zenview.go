package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/ui"
)

// defaultReadingWidth é a largura editorial máxima padrão (78 colunas) adotada
// no Modo Zen para leitura confortável de textos longos (Seção 4.1 da especificação).
const defaultReadingWidth = 78

// RenderZen renderiza content centralizado em uma coluna de leitura limitada a
// maxReadingWidth colunas (usando Theme.Meta.MaxReadingWidth ou defaultReadingWidth = 78
// quando não informado, conforme Seção 4.1), com quebra automática de palavras
// via ansi.Wrap, recorte vertical a partir de scrollOffset e preenchimento exato
// de width x height células para suportar redimensionamento (RNF-04) e textos
// extensos como evoluções clínicas (RF-PSI-04), planos de aula (RF-DOC-02) e
// manuais técnicos (RF-DEV-03).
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
