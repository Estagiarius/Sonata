package components

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"tui-workspace/internal/ui"
)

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

// RenderCard renders a Box-Drawing container with exact width columns and height lines.
// Inactive cards use rounded borders (╭─╮╰─╯); focused cards use double borders (╔═╗╚═╝).
// Interior lines use horizontal padding of 1 cell (" " on left and right).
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
	lines := normalizeLines(content)

	rows := make([]string, 0, height)
	rows = append(rows, topLine)

	leftEdge := borderStyle.Render(vert)
	rightEdge := borderStyle.Render(vert)

	if width < 4 {
		// Degenerate narrow width (< 4): fill interior with spaces without 0 1 padding overflow.
		inner := strings.Repeat(" ", width-2)
		for i := 0; i < innerHeight; i++ {
			rows = append(rows, leftEdge+inner+rightEdge)
		}
		rows = append(rows, botLine)
		return strings.Join(rows, "\n")
	}

	innerWidth := width - 4 // left border (1) + left pad (1) + right pad (1) + right border (1)
	emptyLine := strings.Repeat(" ", innerWidth)

	for i := 0; i < innerHeight; i++ {
		var bodyLine string
		if i < len(lines) {
			bodyLine = lines[i]
		}
		if lipgloss.Width(bodyLine) > innerWidth {
			bodyLine = Truncate(bodyLine, innerWidth)
		}
		lw := lipgloss.Width(bodyLine)
		if lw < innerWidth {
			bodyLine += strings.Repeat(" ", innerWidth-lw)
		} else if lw > innerWidth {
			bodyLine = padRightCells(bodyLine, innerWidth)
		}
		if strings.Contains(bodyLine, "\x1b") && !strings.HasSuffix(bodyLine, "\x1b[0m") {
			bodyLine += "\x1b[0m"
		}
		if bodyLine == "" {
			bodyLine = emptyLine
		}
		rows = append(rows, leftEdge+" "+bodyLine+" "+rightEdge)
	}

	rows = append(rows, botLine)
	return strings.Join(rows, "\n")
}

func renderCardTopBorder(title string, width int, topLeft, topRight, horiz string, borderStyle, titleStyle lipgloss.Style) string {
	cleanTitle := strings.TrimSpace(ui.StripANSI(strings.ReplaceAll(strings.ReplaceAll(title, "\n", " "), "\t", " ")))
	if cleanTitle == "" || width < 10 {
		return borderStyle.Render(topLeft + strings.Repeat(horiz, width-2) + topRight)
	}

	// Layout: <topLeft><horiz> [ <title> ] <fill...><topRight>
	// Overhead: topLeft(1) + horiz(1) + " "(1) + "[ "(2) + " ]"(2) + minFill(1) + topRight(1) = 9
	// When remaining >= 2, we insert a leading space before horiz fill: " ───...╮".
	maxTitleWidth := width - 9
	if width >= 10 && lipgloss.Width(cleanTitle) > maxTitleWidth {
		cleanTitle = Truncate(cleanTitle, maxTitleWidth)
	}
	if lipgloss.Width(cleanTitle) > maxTitleWidth {
		cleanTitle = padRightCells(cleanTitle, maxTitleWidth)
	}

	titleLabel := "[ " + cleanTitle + " ]"
	leftPrefix := topLeft + horiz + " "
	used := lipgloss.Width(leftPrefix) + lipgloss.Width(titleLabel) + 1 // +1 for topRight
	rem := width - used

	var rightFill string
	if rem >= 2 {
		rightFill = " " + strings.Repeat(horiz, rem-1) + topRight
	} else if rem == 1 {
		rightFill = horiz + topRight
	} else {
		// Safety fallback if rem <= 0
		return borderStyle.Render(topLeft + strings.Repeat(horiz, width-2) + topRight)
	}

	return borderStyle.Render(leftPrefix) + titleStyle.Render(titleLabel) + borderStyle.Render(rightFill)
}
