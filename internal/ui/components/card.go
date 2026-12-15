package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/ui"
)

// resolveAccentBorderStyle resolve o estilo de borda em negrito correspondente a um
// token semântico de contexto (ctx_psi, ctx_doc, ctx_dev, ctx_tdah, ctx_files e
// respectivos códigos/nomes de módulo) ou de estado (state_ok, state_warn, state_err,
// state_ai), conforme Seção 4.2 e RF-CAL-02. Retorna false para tokens não mapeados,
// permitindo fallback para styles.BorderFocus.
func resolveAccentBorderStyle(styles *ui.Styles, accentToken string) (lipgloss.Style, bool) {
	switch strings.ToLower(strings.TrimSpace(accentToken)) {
	case "ctx_psi", "ctx.psi", "psi", "health_psi":
		return styles.CtxPsi.Bold(true), true
	case "ctx_doc", "ctx.doc", "doc", "teaching":
		return styles.CtxDoc.Bold(true), true
	case "ctx_dev", "ctx.dev", "dev", "coding":
		return styles.CtxDev.Bold(true), true
	case "ctx_tdah", "ctx.tdah", "tdah", "foco":
		return styles.CtxTDAH.Bold(true), true
	case "ctx_files", "ctx.files", "arq", "files":
		return styles.CtxFiles.Bold(true), true
	case "state_ok":
		return styles.StateOK.Bold(true), true
	case "state_warn":
		return styles.StateWarn.Bold(true), true
	case "state_err":
		return styles.StateErr.Bold(true), true
	case "state_ai":
		return styles.StateAI.Bold(true), true
	default:
		return lipgloss.Style{}, false
	}
}

// RenderCard renderiza um contêiner retangular em Box-Drawing (RNF-02, Seção 4.3)
// com exatamente width colunas visuais e height linhas, garantindo integridade de
// layout em qualquer redimensionamento (RNF-04).
//
// Cartões inativos usam borda arredondada (╭─╮╰─╯) com BorderMuted/TitleMuted;
// cartões focados usam borda dupla (╔═╗╚═╝) com BorderFocus/TitleFocused (ou a
// cor de destaque de accentToken, quando válido), reforçando o foco sem depender só
// de cor. As linhas internas aplicam respiro horizontal mínimo de 1 célula (" " à
// esquerda e à direita, Seção 4.1) e preservam reset ANSI quando truncadas.
func RenderCard(styles *ui.Styles, title string, content string, width, height int, focused bool, accentToken string) string {
	styles = ensureStyles(styles)
	if width <= 0 || height <= 0 {
		return ""
	}

	topLeft, topRight := "╭", "╮"
	botLeft, botRight := "╰", "╯"
	horiz, vert := "─", "│"
	borderStyle := styles.BorderMuted
	titleStyle := styles.TitleMuted

	if focused {
		topLeft, topRight = "╔", "╗"
		botLeft, botRight = "╚", "╝"
		horiz, vert = "═", "║"
		borderStyle = styles.BorderFocus
		if accentToken != "" {
			if st, ok := resolveAccentBorderStyle(styles, accentToken); ok {
				borderStyle = st
			}
		}
		titleStyle = styles.TitleFocused
	}

	if width == 1 {
		rows := make([]string, height)
		for i := 0; i < height; i++ {
			switch i {
			case 0:
				rows[i] = borderStyle.Render(topLeft)
			case height - 1:
				rows[i] = borderStyle.Render(botLeft)
			default:
				rows[i] = borderStyle.Render(vert)
			}
		}
		return strings.Join(rows, "\n")
	}

	topLine := renderCardTopBorder(title, width, topLeft, topRight, horiz, borderStyle, titleStyle)
	if height == 1 {
		return topLine
	}

	botLine := borderStyle.Render(botLeft + strings.Repeat(horiz, width-2) + botRight)
	if height == 2 {
		return topLine + "\n" + botLine
	}

	innerHeight := height - 2
	lines := propagateSGRLines(normalizeLines(content))

	rows := make([]string, 0, height)
	rows = append(rows, topLine)

	leftEdge := borderStyle.Render(vert)
	rightEdge := borderStyle.Render(vert)

	if width < 4 {
		// Largura estreita degenerada (< 4): preenche o interior com espaços sem estourar o padding 0 1.
		inner := strings.Repeat(" ", width-2)
		for i := 0; i < innerHeight; i++ {
			rows = append(rows, leftEdge+inner+rightEdge)
		}
		rows = append(rows, botLine)
		return strings.Join(rows, "\n")
	}

	innerWidth := width - 4 // borda esquerda (1) + padding esquerdo (1) + padding direito (1) + borda direita (1)
	emptyLine := strings.Repeat(" ", innerWidth)

	for i := 0; i < innerHeight; i++ {
		var bodyLine string
		if i < len(lines) {
			bodyLine = lines[i]
		}
		if lipgloss.Width(bodyLine) > innerWidth {
			bodyLine = Truncate(bodyLine, innerWidth)
		}
		if hasOpenSGR(bodyLine) {
			bodyLine += "\x1b[0m"
		}
		lw := lipgloss.Width(bodyLine)
		if lw < innerWidth {
			bodyLine += strings.Repeat(" ", innerWidth-lw)
		} else if lw > innerWidth {
			bodyLine = padRightCells(bodyLine, innerWidth)
		}
		if bodyLine == "" {
			bodyLine = emptyLine
		}
		rows = append(rows, leftEdge+" "+bodyLine+" "+rightEdge)
	}

	rows = append(rows, botLine)
	return strings.Join(rows, "\n")
}

// renderCardTopBorder monta a linha superior do cartão com título embutido no formato
// "<topLeft><horiz> [ <título> ] <preenchimento><topRight>" (Seção 4.3).
// Remove ANSI, quebras de linha (\r\n, \r, \n) e tabulações do título, trunca quando
// necessário para respeitar width (RNF-04) e retorna borda lisa quando title é vazio ou width < 10.
func renderCardTopBorder(title string, width int, topLeft, topRight, horiz string, borderStyle, titleStyle lipgloss.Style) string {
	cleanTitle := ui.StripANSI(title)
	cleanTitle = strings.ReplaceAll(cleanTitle, "\r\n", " ")
	cleanTitle = strings.ReplaceAll(cleanTitle, "\r", "")
	cleanTitle = strings.ReplaceAll(cleanTitle, "\n", " ")
	cleanTitle = strings.ReplaceAll(cleanTitle, "\t", " ")
	cleanTitle = strings.TrimSpace(cleanTitle)
	if cleanTitle == "" || width < 10 {
		return borderStyle.Render(topLeft + strings.Repeat(horiz, width-2) + topRight)
	}

	// Leiaute: <topLeft><horiz> [ <title> ] <preenchimento...><topRight>
	// Sobrecarga fixa: topLeft(1) + horiz(1) + " "(1) + "[ "(2) + " ]"(2) + preenchimentoMin(1) + topRight(1) = 9
	// Quando o espaço restante >= 2, insere um espaço antes do preenchimento horizontal: " ───...╮".
	maxTitleWidth := width - 9
	if width >= 10 && lipgloss.Width(cleanTitle) > maxTitleWidth {
		cleanTitle = Truncate(cleanTitle, maxTitleWidth)
	}
	if lipgloss.Width(cleanTitle) > maxTitleWidth {
		cleanTitle = padRightCells(cleanTitle, maxTitleWidth)
	}

	titleLabel := "[ " + cleanTitle + " ]"
	leftPrefix := topLeft + horiz + " "
	used := lipgloss.Width(leftPrefix) + lipgloss.Width(titleLabel) + 1 // +1 do canto topRight
	rem := width - used

	var rightFill string
	if rem >= 2 {
		rightFill = " " + strings.Repeat(horiz, rem-1) + topRight
	} else if rem == 1 {
		rightFill = horiz + topRight
	} else {
		// Fallback de segurança caso rem <= 0
		return borderStyle.Render(topLeft + strings.Repeat(horiz, width-2) + topRight)
	}

	return borderStyle.Render(leftPrefix) + titleStyle.Render(titleLabel) + borderStyle.Render(rightFill)
}
