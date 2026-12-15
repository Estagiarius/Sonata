package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tui-workspace/internal/ui"
)

// OverlayModal esmaece (Dimmed) o background ao longo de termWidth x termHeight
// e sobrepõe uma caixa modal centralizada com borda dupla (╔═╗╚═╝, via RenderCard)
// de largura modalWidth, preservando o alinhamento exato de colunas e linhas
// (Seção 4.3, RNF-02, RNF-04). Utilizado pelos fluxos globais Paleta de Comandos
// Ctrl+K (RF-CORE-02), Captura Rápida TDAH Ctrl+Space (RF-TDAH-01) e ajuda (?).
func OverlayModal(styles *ui.Styles, background string, title string, body string, termWidth, termHeight, modalWidth int) string {
	styles = ensureStyles(styles)
	if termWidth <= 0 || termHeight <= 0 {
		return ""
	}

	if modalWidth <= 0 {
		modalWidth = termWidth - 4
		if modalWidth > 60 {
			modalWidth = 60
		}
	}
	if modalWidth > termWidth {
		modalWidth = termWidth
	}
	if modalWidth < 4 {
		modalWidth = min(4, termWidth)
	}

	// Prepara as linhas de fundo sem escapes ANSI antigos, com largura exata termWidth e altura termHeight.
	rawBg := normalizeLines(background)
	bgPlain := make([]string, termHeight)
	for y := 0; y < termHeight; y++ {
		var plain string
		if y < len(rawBg) {
			plain = ui.StripANSI(rawBg[y])
		}
		bgPlain[y] = padRightCells(plain, termWidth)
	}

	// Quebra o corpo do modal respeitando a largura interna (1 borda + 1 padding de cada lado = 4 células).
	innerModalWidth := modalWidth - 4
	if innerModalWidth < 1 {
		innerModalWidth = 1
	}

	normalizedBody := strings.ReplaceAll(body, "\r\n", "\n")
	normalizedBody = strings.ReplaceAll(normalizedBody, "\r", "")
	normalizedBody = strings.ReplaceAll(normalizedBody, "\t", "    ")
	wrappedBody := ansi.Wrap(normalizedBody, innerModalWidth, "")
	bodyLines := propagateSGRLines(strings.Split(wrappedBody, "\n"))

	modalHeight := len(bodyLines) + 2
	if modalHeight < 4 && termHeight >= 4 {
		modalHeight = 4
	}
	if termHeight >= 6 && modalHeight > termHeight-2 {
		modalHeight = termHeight - 2
	} else if modalHeight > termHeight {
		modalHeight = termHeight
	}
	if modalHeight < 2 {
		modalHeight = min(2, termHeight)
	}

	maxVisibleBody := modalHeight - 2
	if maxVisibleBody < 0 {
		maxVisibleBody = 0
	}
	if len(bodyLines) > maxVisibleBody {
		bodyLines = bodyLines[:maxVisibleBody]
	}

	modalBox := RenderCard(styles, title, strings.Join(bodyLines, "\n"), modalWidth, modalHeight, true, "")
	modalLines := strings.Split(modalBox, "\n")

	startX := (termWidth - modalWidth) / 2
	if startX < 0 {
		startX = 0
	}
	endX := startX + modalWidth
	if endX > termWidth {
		endX = termWidth
	}

	startY := (termHeight - modalHeight) / 2
	if startY < 0 {
		startY = 0
	}
	endY := startY + modalHeight
	if endY > termHeight {
		endY = termHeight
	}

	out := make([]string, termHeight)
	for y := 0; y < termHeight; y++ {
		if y < startY || y >= endY {
			out[y] = styles.Dimmed.Render(bgPlain[y])
			continue
		}

		modalRow := modalLines[y-startY]
		var row strings.Builder

		if startX > 0 {
			left := ansi.Cut(bgPlain[y], 0, startX)
			if lw := lipgloss.Width(left); lw < startX {
				left += strings.Repeat(" ", startX-lw)
			}
			row.WriteString(styles.Dimmed.Render(left))
		}

		row.WriteString(modalRow)

		rightWidth := termWidth - endX
		if rightWidth > 0 {
			right := ansi.Cut(bgPlain[y], endX, termWidth)
			if rw := lipgloss.Width(right); rw < rightWidth {
				right = strings.Repeat(" ", rightWidth-rw) + right
			}
			row.WriteString(styles.Dimmed.Render(right))
		}

		out[y] = row.String()
	}

	return strings.Join(out, "\n")
}
